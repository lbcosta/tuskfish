package flow

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/github"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

// merged is a shipped feature and a GitHub that knows its pull request.
type merged struct {
	*bench
	state, head, remote string // of the pull request and of its branch
	isMerged            bool
	fail                string // method and path that GitHub refuses
	did                 []string
}

func newMerged(t *testing.T) *merged {
	t.Helper()
	b := newBench(t)
	b.write(b.Feature.Tree, "sum.go", "package app\n")
	sha, err := b.Feature.Repo().Commit(t.Context(), "feat: add", ".")
	must(t, err)
	b.Feature.Head, b.Feature.Shipped, b.Feature.PR, b.Feature.Issue = sha, sha, 5, 9
	must(t, b.Feature.Save())
	must(t, b.Feature.Record("pull-request", nil))
	m := &merged{bench: b, state: "closed", isMerged: true, head: sha, remote: sha}
	s := httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(s.Close)
	b.GitHub = github.Client{Token: "x", Owner: "someone", Name: "app", API: s.URL}
	b.Main, b.MeterDir = b.store.Repo, filepath.Join(t.TempDir(), "meter")
	return m
}

func (m *merged) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	call := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/repos/someone/app")
	if r.Method != http.MethodGet {
		m.did = append(m.did, call+" "+string(body))
	}
	switch {
	case m.fail == call:
		w.WriteHeader(http.StatusInternalServerError)
	case call == "GET /pulls/5":
		merged := "false"
		if m.isMerged {
			merged = "true"
		}
		_, _ = w.Write([]byte(`{"number":5,"state":"` + m.state + `","merged":` + merged + `,"head":{"sha":"` + m.head + `"}}`))
	case strings.HasPrefix(call, "GET /git/ref/") && m.remote == "":
		w.WriteHeader(http.StatusNotFound)
	case strings.HasPrefix(call, "GET /git/ref/"):
		_, _ = w.Write([]byte(`{"object":{"sha":"` + m.remote + `"}}`))
	default:
		_, _ = w.Write([]byte(`{}`))
	}
}

func (m *merged) called(prefix string) bool {
	for _, c := range m.did {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

func (m *merged) branchExists() bool {
	_, err := m.Main.Git(m.t.Context(), "rev-parse", "--verify", "--quiet", "refs/heads/feature/001-sum")
	return err == nil
}

// untouched says that the cleanup left everything, and told why.
func (m *merged) untouched(why string) {
	m.t.Helper()
	_, err := os.Stat(m.Feature.Tree)
	if err != nil || !m.branchExists() || len(m.did) > 0 || m.Feature.Cleaned {
		m.t.Error("something was removed:", err, m.did, m.Feature.Cleaned)
	}
	want := ""
	if why != "" {
		want = "Feature 001 was merged, but its folder stays: " + why
	}
	if got := strings.Join(strings.Fields(m.out.String()), " "); !strings.Contains(got, want) || why == "" && got != "" {
		m.t.Errorf("want %q, got %q", want, got)
	}
}

func (m *merged) said(want string) {
	m.t.Helper()
	if got := strings.Join(strings.Fields(m.out.String()), " "); !strings.Contains(got, want) {
		m.t.Errorf("want %q, got %q", want, got)
	}
}

func (m *merged) gone() {
	m.t.Helper()
	if _, err := os.Stat(m.Feature.Tree); !os.IsNotExist(err) || m.branchExists() {
		m.t.Error("the folder or the branch is still there", err)
	}
}

func TestCleansAfterTheMerge(t *testing.T) {
	m := newMerged(t)
	must(t, m.Cleanup(t.Context()))
	m.gone()
	for _, call := range []string{"DELETE /git/refs/heads/feature/001-sum", `PATCH /issues/9 {"state":"closed"}`, "POST /issues/9/comments"} {
		if !m.called(call) {
			t.Error("missing", call, m.did)
		}
	}
	m.said("Feature 001 was merged. Removed its folder, its branches and its notice issue. The records stay in " + m.Feature.Dir + ".")
	for _, name := range []string{"state.json", "ledger.jsonl"} {
		if _, err := os.Stat(filepath.Join(m.Feature.Dir, name)); err != nil {
			t.Error("a record is gone:", err)
		}
	}
	saved, err := m.store.Open("001")
	must(t, err)
	if !saved.Cleaned {
		t.Error("state.json does not say cleaned")
	}
	m.did = nil
	m.out.Reset()
	must(t, m.Cleanup(t.Context()))
	if len(m.did) > 0 || m.out.Len() > 0 {
		t.Error("a cleaned feature was cleaned again:", m.did, m.out)
	}
}

func TestKeepsWhatIsNotMerged(t *testing.T) {
	for _, state := range []string{"open", "closed"} {
		t.Run(state, func(t *testing.T) {
			m := newMerged(t)
			m.state, m.isMerged = state, false
			must(t, m.Cleanup(t.Context()))
			m.untouched("")
		})
	}
}

func TestKeepsUncommittedWork(t *testing.T) {
	for _, name := range []string{"notes/new.txt", "sum.go"} {
		t.Run(name, func(t *testing.T) {
			m := newMerged(t)
			m.write(m.Feature.Tree, name, "mine\n")
			must(t, m.Cleanup(t.Context()))
			m.untouched("it has changes that are not committed")
		})
	}
}

func TestKeepsForeignCommits(t *testing.T) {
	m := newMerged(t)
	m.byHand("commit", "-q", "--allow-empty", "-m", "mine")
	must(t, m.Cleanup(t.Context()))
	m.untouched("its branch has a commit that is not in the pull request")

	// The commit stays on the branch while the folder looks elsewhere.
	m.byHand("checkout", "-q", "--detach", m.Feature.Shipped)
	m.out.Reset()
	must(t, m.Cleanup(t.Context()))
	m.untouched("its branch has a commit that is not in the pull request")
}

func TestKeepsAPullRequestWithAnotherCommit(t *testing.T) {
	m := newMerged(t)
	m.head = m.Feature.Base
	must(t, m.Cleanup(t.Context()))
	m.untouched("the pull request has a commit that is not here")
}

func TestKeepsTheRemoteBranchThatMoved(t *testing.T) {
	m := newMerged(t)
	m.remote = m.Feature.Base
	must(t, m.Cleanup(t.Context()))
	m.gone()
	if m.called("DELETE") || !m.called("PATCH /issues/9") {
		t.Error(m.did)
	}
	m.said("Its branch on GitHub stays: it has a commit that tuskfish did not send.")
}

func TestKeepsAMeasuredFeatureUntilTheMeterHasIt(t *testing.T) {
	m := newMerged(t)
	m.Feature.Meter = "07"
	must(t, m.Cleanup(t.Context()))
	m.untouched("the meter did not keep its records yet. Run: meter finish 07 tuskfish -repo " + m.Main.Dir)
	must(t, os.MkdirAll(m.MeterDir, 0o700))
	must(t, workspace.Write(m.MeterDir, "records/07-tuskfish/feature.bundle", "x"))
	must(t, m.Cleanup(t.Context()))
	m.gone()
}

func TestAFailedCleanupBreaksNothing(t *testing.T) {
	for _, fail := range []string{"GET /git/ref/heads/feature/001-sum", "DELETE /git/refs/heads/feature/001-sum", "PATCH /issues/9", "POST /issues/9/comments"} {
		t.Run(fail, func(t *testing.T) {
			m := newMerged(t)
			m.fail = fail
			if m.Cleanup(t.Context()) == nil || m.Feature.Cleaned {
				t.Fatal("the failure was not reported", m.Feature.Cleaned)
			}
			m.said("Feature 001 was merged, but the cleanup did not finish: ")
			m.said("It is tried again on the next tuskfish status 001.")
			m.fail = ""
			m.out.Reset()
			must(t, m.Cleanup(t.Context()))
			m.gone()
			if !m.Feature.Cleaned || !m.called("PATCH /issues/9") || !m.called("POST /issues/9/comments") {
				t.Error("the next try did not finish:", m.did)
			}
		})
	}
}

func TestStatusOfACleanedFeature(t *testing.T) {
	m := newMerged(t)
	must(t, m.Cleanup(t.Context()))
	m.out.Reset()
	must(t, m.Status(t.Context()))
	want := "Feature 001 is finished: the pull request was merged.\n\nPR: https://github.com/someone/app/pull/5\n"
	if got := m.out.String(); got != want {
		t.Errorf("want %q, got %q", want, got)
	}
}
