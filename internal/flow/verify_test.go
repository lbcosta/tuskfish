package flow

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/github"
	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

// hub plays GitHub: a bare repository for pushes and an API that accepts everything.
func (b *bench) hub(dir string) {
	b.t.Helper()
	must(b.t, os.Mkdir(dir, 0o700))
	b.pushes, b.calls = gitx.Repo{Dir: dir}, &[]string{}
	_, err := b.pushes.Git(b.t.Context(), "init", "-q", "--bare")
	must(b.t, err)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var fields map[string]string
		_ = json.Unmarshal(body, &fields)
		*b.calls = append(*b.calls, r.Method+" "+r.URL.Path+"\n"+fields["title"]+"\n"+fields["body"]+fields["description"])
		opened := r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/pulls") || b.sent("POST /repos/someone/app/pulls") != ""
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/pulls") && !opened {
			_, _ = w.Write([]byte("[]"))
			return
		}
		one := `{"number":5,"html_url":"https://hub/5","state":"open"}`
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/pulls") {
			one = "[" + one + "]"
		}
		_, _ = w.Write([]byte(one))
	}))
	b.t.Cleanup(s.Close)
	b.GitHub = github.Client{Token: "x", Owner: "someone", Name: "app", API: s.URL, Remote: dir}
}

func (b *bench) sent(prefix string) string {
	for _, c := range *b.calls {
		if strings.HasPrefix(c, prefix) {
			return c
		}
	}
	return ""
}

func TestUntilThePullRequest(t *testing.T) {
	b := approved(t)
	b.cast["code-reviewer"] = func(dir, _ string) any {
		if _, err := workspace.Read(dir, b.Feature.Folder()+"/red/T-01.log"); err == nil {
			t.Error("the last reader must not see the logs of the work")
		}
		return divergence{[]codeGap{}, []unasked{}, []note{{Text: "Sum | large was not tested.", Level: "recommended", IfLeftAsIs: "Nothing."}}}
	}
	must(t, b.Run(t.Context()))
	pushed, err := b.pushes.Git(t.Context(), "rev-parse", "feature/001-sum")
	if err != nil || pushed != b.Feature.Head {
		t.Error(pushed, err)
	}
	pr := b.sent("POST /repos/someone/app/pulls")
	for _, want := range []string{
		"\nAdd\n", "**For the user:** adding now works.", "| AC-01: 1 and 2 give 3. | `TestF001AC01Sum` | failed | passed |",
		"| convergence | passed | Recommended: Sum \\| large", "| mutation | did not run: comes in the 2nd delivery", "14 lines", "/blob/" + b.Feature.Head + "/specs/001-sum/plan.md",
	} {
		if !strings.Contains(pr, want) {
			t.Errorf("the pull request lacks %q:\n%s", want, pr)
		}
	}
	if seal := b.sent("POST /repos/someone/app/statuses/" + b.Feature.Head); !strings.Contains(seal, "Passed: tests, static") {
		t.Error(seal)
	}
	if note := b.sent("POST /repos/someone/app/issues/5/comments"); !strings.Contains(note, "@someone feature 001: the PR is ready") {
		t.Error(note)
	}
	n := len(*b.calls)
	must(t, b.Run(t.Context()))
	if again := strings.Join((*b.calls)[n:], "\n"); strings.Contains(again, "POST") {
		t.Error("nothing changed, so nothing must be sent:", again)
	}
}

func TestToolFailureBecomesATask(t *testing.T) {
	b := approved(t)
	b.cast["golangci-lint"] = func(dir, _ string) any {
		text, _ := workspace.Read(dir, "app.go")
		if strings.Contains(text, "x + y") {
			return `{"Issues":[{"FromLinter":"cyclop","Text":"calculated cyclomatic complexity for function Sum is 11, max is 10","Pos":{"Filename":"app.go","Line":8}}]}`
		}
		return `{"Issues":[]}`
	}
	good, n := b.cast["builder"], 0
	b.cast["builder"] = func(dir, request string) any {
		if n++; n == 1 {
			return good(dir, request)
		}
		if !strings.Contains(request, "app.go:8: cyclomatic complexity of function Sum") {
			t.Error(request)
		}
		b.write(dir, "app.go", strings.Replace(goodCode, "x + y", "y + x", 1))
		return built{ExistingDefects: none, StillOpen: none, Subject: "simplify the sum"}
	}
	must(t, b.Run(t.Context()))
	if log := b.log(); !strings.HasSuffix(log, "docs: add task T-02 from Verify\nfix: simplify the sum (T-02)") {
		t.Error(log)
	}
	if text, _ := workspace.Read(b.Feature.Tree, b.Feature.Folder()+"/tasks.md"); !strings.Contains(text, "T-02 · fix\n\n- Origin: verify/static") {
		t.Error(text)
	}
}

func TestVerifyGivesUp(t *testing.T) {
	b := approved(t)
	n := 0
	b.cast["semgrep"] = func(dir, _ string) any {
		if text, _ := workspace.Read(dir, "app.go"); text == stubCode {
			return `{"results":[]}`
		}
		return `{"results":[{"check_id":"rules.x","path":"app.go","extra":{"severity":"ERROR","message":"unsafe","metadata":{"confidence":"HIGH"}}}]}`
	}
	b.cast["builder"] = func(dir, _ string) any {
		n++
		b.write(dir, "app.go", goodCode+strings.Repeat("\n", n))
		return built{ExistingDefects: none, StillOpen: none, Subject: "x"}
	}
	b.wantStop(b.Run(t.Context()), "after 2 fixes", "run")
	if n != 3 || b.sent("POST") != "" {
		t.Error(n, *b.calls)
	}
}

func gapTest(name, body string) string {
	return "package app\nimport \"testing\"\nfunc " + name + "(t *testing.T) { " + body + " }\n"
}

func TestGapNeedsAFailingTest(t *testing.T) {
	b := approved(t)
	calls := 0
	b.cast["code-reviewer"] = func(string, string) any {
		if calls++; calls > 1 {
			return divergence{[]codeGap{}, []unasked{}, []note{}}
		}
		fails := `if v, _ := Sum("", "2"); v != 2 { t.Error(v) }`
		return divergence{[]codeGap{
			{Criterion: "AC-01", Kind: "half done", SpecLine: "1 and 2 give 3.", Problem: "empty counts as zero", Folder: ".", Test: gapTest("TestF001AC01GapEmpty", fails)},
			{Criterion: "AC-01", Kind: "half done", SpecLine: "1 and 2 give 3.", Problem: "already works", Folder: ".", Test: gapTest("TestF001AC01GapFine", "")},
			{Criterion: "AC-02", Kind: "wrong", SpecLine: "1 and 2 give 3.", Problem: "broken", Folder: ".", Test: "package app\nfunc {"},
			{Criterion: "AC-02", Kind: "wrong", SpecLine: "1 and 2 give 3.", Problem: "wrong name", Folder: ".", Test: gapTest("TestOther", "t.Fail()")},
			{Criterion: "AC-02", Kind: "wrong", SpecLine: "1 and 2 give 3.", Problem: "outside", Folder: "../x", Test: gapTest("TestF001AC02Gap", "t.Fail()")},
			{Criterion: "AC-09", Kind: "missing", SpecLine: "1 and 2 give 3.", Problem: "does not exist", Folder: ".", Test: gapTest("TestF001AC09Gap", "t.Fail()")},
			{Criterion: "AC-01", Kind: "missing", SpecLine: "3 numbers", Problem: "invented", Folder: ".", Test: gapTest("TestF001AC01GapInvented", "t.Fail()")},
		}, []unasked{}, []note{}}
	}
	good := b.cast["builder"]
	b.cast["builder"] = func(dir, request string) any {
		if !strings.Contains(request, "TestF001AC01GapEmpty") {
			return good(dir, request)
		}
		b.write(dir, "app.go", strings.Replace(goodCode, "x, err := strconv", "if a == \"\" {\n\t\ta = \"0\"\n\t}\n\tx, err := strconv", 1))
		return built{ExistingDefects: none, StillOpen: none, Subject: "count empty as zero"}
	}
	must(t, b.Run(t.Context()))
	if pr := b.sent("POST /repos/someone/app/pulls"); !strings.Contains(pr, "`TestF001AC01GapEmpty` | failed | passed |") {
		t.Error("the gap's test must show before and after:", pr)
	}
	if log := b.log(); !strings.HasSuffix(log, "test: show the gap that T-02 must close\nfix: count empty as zero (T-02)") {
		t.Error(log)
	}
	if _, err := workspace.Read(b.Feature.Tree, "acceptance_001_gap1_test.go"); err != nil {
		t.Error("the test must stay in the project:", err)
	}
	ledger, err := workspace.Read(b.Feature.Dir, "ledger.jsonl")
	must(t, err)
	for _, want := range []string{"its test passed", "the test does not compile", "agreed name", "invalid folder", "not a functional criterion", "it quotes are not in the spec"} {
		if !strings.Contains(ledger, want) {
			t.Error("the ledger lacks:", want)
		}
	}
}

func TestMainMovedOn(t *testing.T) {
	b := approved(t)
	must(t, b.Run(t.Context()))
	change := func(name, text string) {
		must(t, workspace.Write(b.origin.Dir, name, text))
		_, err := b.origin.Commit(t.Context(), "feat: other", ".")
		must(t, err)
	}
	change("other.go", "package app\n")
	must(t, b.Run(t.Context()))
	if _, err := workspace.Read(b.Feature.Tree, "other.go"); err != nil || b.Feature.Verified != b.Feature.Head {
		t.Error("main was not brought in and verified:", err)
	}

	change("app.go", strings.Replace(stubCode, "return 0, nil", "return 1, nil", 1))
	b.wantStop(b.Run(t.Context()), "Merge them by hand", "run")
	must(t, b.clean(t.Context()))

	// The maintainer resolves the conflict.
	r := b.Feature.Repo().WithEnv("GIT_AUTHOR_NAME=x", "GIT_AUTHOR_EMAIL=x@localhost", "GIT_COMMITTER_NAME=x", "GIT_COMMITTER_EMAIL=x@localhost")
	_, _ = r.Git(t.Context(), "merge", "origin/main")
	must(t, workspace.Write(b.Feature.Tree, "app.go", goodCode))
	_, err := r.Git(t.Context(), "commit", "-qam", "merge")
	must(t, err)
	must(t, b.Run(t.Context()))
	if b.Feature.Shipped != b.Feature.Head {
		t.Error("not shipped")
	}
}

func TestCI(t *testing.T) {
	b := approved(t)
	must(t, b.Run(t.Context()))
	ci := CI{Repo: b.Feature.Repo(), Checks: b.Checks, Out: io.Discard}
	must(t, ci.Run(t.Context()))

	// A pull request that drops a proof and loosens a limit.
	must(t, workspace.Write(b.Feature.Tree, testsFile, strings.Replace(goodTests, "AC02Text", "Text", 1)))
	must(t, workspace.Write(b.Feature.Tree, "workflow.yaml", "broken"))
	must(t, b.commit(t.Context(), "x", "."))
	var out strings.Builder
	ci.Out = &out
	if ci.Run(t.Context()) == nil || !strings.Contains(out.String(), "AC-02 has no acceptance test") {
		t.Error(out.String())
	}
}

func TestReportSaysNoDetails(t *testing.T) {
	b := approved(t)
	must(t, b.Report(t.Context(), Stop{Reason: "internal secret", Next: "tuskfish approve 001"}))
	note := b.sent("POST /repos/someone/app/issues/5/comments")
	if strings.Contains(note, "internal secret") || !strings.Contains(note, "tuskfish approve 001") {
		t.Error(note)
	}
}
