package github

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/gitx"
)

func fake(t *testing.T, answers map[string]string) (Client, *[]string) {
	t.Helper()
	var calls []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token" {
			t.Error("no token")
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		call := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/repos/o/n")
		calls = append(calls, call+" "+body["title"]+body["description"])
		a, ok := answers[call]
		if !ok {
			http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(a))
	}))
	t.Cleanup(s.Close)
	return Client{Token: "token", Owner: "o", Name: "n", API: s.URL}, &calls
}

func TestPutPull(t *testing.T) {
	c, calls := fake(t, map[string]string{"GET /pulls": `[]`, "POST /pulls": `{"number":7,"html_url":"u"}`})
	if p, err := c.PutPull(t.Context(), "b", "T", "x"); err != nil || p.Number != 7 {
		t.Error(p, err, *calls)
	}
	c, calls = fake(t, map[string]string{"GET /pulls": `[{"number":7}]`, "PATCH /pulls/7": `{"number":7}`})
	if p, err := c.PutPull(t.Context(), "b", "T", "x"); err != nil || p.Number != 7 {
		t.Error(p, err, *calls)
	}
}

func TestApprovals(t *testing.T) {
	for answer, want := range map[string]int{
		`{"data":{"repository":{"ref":{"refUpdateRule":{"requiredApprovingReviewCount":1}}}}}`:    1,
		`{"data":{"repository":{"ref":{"refUpdateRule":{"requiredApprovingReviewCount":null}}}}}`: 0,
		`{"data":{"repository":{"ref":{"refUpdateRule":null}}}}`:                                  0,
	} {
		c, _ := fake(t, map[string]string{"POST /graphql": answer})
		if got, err := c.Approvals(t.Context()); err != nil || got != want {
			t.Error(answer, got, err)
		}
	}
	c, _ := fake(t, map[string]string{"POST /graphql": `{"errors":[{"message":"no access"}]}`})
	if _, err := c.Approvals(t.Context()); err == nil || !strings.Contains(err.Error(), "no access") {
		t.Error("not knowing must not pass:", err)
	}
}

func TestRefusalShowsTheReason(t *testing.T) {
	c, _ := fake(t, nil)
	var e Error
	if _, err := c.Account(t.Context()); !errors.As(err, &e) || e.Code != 404 || e.Message != "Not Found" {
		t.Error(e)
	}
}

func TestMaintainersKeyIsRefused(t *testing.T) {
	answers := map[string]string{"GET /user": `{"login":"Bot"}`, "GET ": `{"permissions":{"push":true}}`}
	c, _ := fake(t, answers)
	if account, err := c.Agent(t.Context(), "someone"); err != nil || account != "Bot" {
		t.Error(account, err)
	}
	if _, err := c.Agent(t.Context(), "bot"); err == nil {
		t.Error("the maintainer's own key was accepted")
	}
	answers["GET "] = `{"permissions":{"push":false}}`
	if _, err := c.Agent(t.Context(), "someone"); err == nil {
		t.Error("an account that cannot write was accepted")
	}
}

func TestSealFitsTheLimit(t *testing.T) {
	c, calls := fake(t, map[string]string{"POST /statuses/abc": `{}`})
	if err := c.PutSeal(t.Context(), "abc", strings.Repeat("é", 200)); err != nil || len([]rune((*calls)[0])) != len("POST /statuses/abc ")+140 {
		t.Error(err, *calls)
	}
}

func TestCI(t *testing.T) {
	for want, answers := range map[CI]map[string]string{
		Pending:    {"GET /commits/abc/check-runs": `{"check_runs":[{"name":"other","status":"completed","conclusion":"failure"},{"name":"ci","status":"in_progress"}]}`},
		Green:      {"GET /commits/abc/check-runs": `{"check_runs":[{"name":"ci","status":"completed","conclusion":"success"}]}`},
		Red:        {"GET /commits/abc/check-runs": `{"check_runs":[{"id":3,"name":"ci","status":"completed","conclusion":"failure"}]}`, "GET /check-runs/3/annotations": `[{"message":"exit code 1"}]`},
		NotStarted: {"GET /commits/abc/check-runs": `{"check_runs":[{"id":3,"name":"ci","status":"completed","conclusion":"failure"}]}`, "GET /check-runs/3/annotations": `[{"message":"The job was not started because recent account payments have failed"}]`},
	} {
		c, _ := fake(t, answers)
		if got, _, err := c.CI(t.Context(), "abc", "ci"); err != nil || got != want {
			t.Error(want, got, err)
		}
	}
}

func TestPush(t *testing.T) {
	ctx, top := context.Background(), t.TempDir()
	repo := gitx.Repo{Dir: filepath.Join(top, "a")}
	remote := gitx.Repo{Dir: filepath.Join(top, "b")}
	for _, r := range []gitx.Repo{repo, remote} {
		if err := os.Mkdir(r.Dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = remote.Git(ctx, "init", "-q", "--bare")
	_, _ = repo.Git(ctx, "init", "-q")
	if err := os.WriteFile(filepath.Join(repo.Dir, "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	head, err := repo.Commit(ctx, "x", ".")
	if err != nil {
		t.Fatal(err)
	}
	if err := (Client{Token: "token", Remote: remote.Dir}).Push(ctx, repo, "feature/x"); err != nil {
		t.Fatal(err)
	}
	if got, err := remote.Git(ctx, "rev-parse", "feature/x"); err != nil || got != head {
		t.Error(got, err)
	}
}

func TestDeletingABranchThatIsGone(t *testing.T) {
	message := "Reference does not exist"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"message":"` + message + `"}`))
	}))
	defer s.Close()
	c := Client{Token: "x", Owner: "someone", Name: "app", API: s.URL}
	if err := c.DeleteBranch(t.Context(), "feature/001-x"); err != nil {
		t.Error(err)
	}
	message = "Cannot delete this branch"
	if c.DeleteBranch(t.Context(), "feature/001-x") == nil {
		t.Error("another refusal must be an error")
	}
}
