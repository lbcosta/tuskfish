package flow

import (
	"slices"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/plan"
)

func (b *bench) runs(want ...string) string {
	b.t.Helper()
	b.answers(slices.Repeat([]string{"yes"}, 20)...)
	b.out.Reset()
	must(b.t, b.Run(b.t.Context()))
	out := b.out.String()
	for _, text := range want {
		if !strings.Contains(out, text) {
			b.t.Errorf("missing %q in:\n%s", text, out)
		}
	}
	return out
}

func TestTaskIsNamedByItsSubject(t *testing.T) {
	b := newBench(t)
	b.writeSpec(strings.Replace(goodSpec, "functional): 1 and 2", "functional): **Add two numbers** 1 and 2", 1))
	b.approveSpec()
	builder := b.cast["builder"]
	b.cast["builder"] = func(dir, request string) any {
		if !strings.Contains(request, "AC-01: **Add two numbers** 1 and 2 give 3.") {
			t.Error(request)
		}
		return builder(dir, request)
	}
	b.Step = true
	b.runs("● T-01  Add two numbers                    AC-01, AC-02 · 1 of 1\n", "\n  Builder, session 1 of 2\n", "writes the code of T-01 (Add two numbers)")
}

func TestASpecWithoutTitlesUsesTheFirstWords(t *testing.T) {
	b := approved(t)
	out := b.runs("● T-01  1 and 2 give 3.", "\n  ✓ Ready in 0s, tests passing\n")
	if strings.Contains(out, "Go on?") {
		t.Error("without the step by step mode, nothing asks")
	}
	long := strings.Repeat("word ", 30)
	if got := firstWords(long, subjects); got != strings.TrimSpace(strings.Repeat("word ", 12))+"…" {
		t.Errorf("%q", got)
	}
}

func TestTaskOfVerifyIsNamedByItsGoal(t *testing.T) {
	b := approved(t)
	got := b.taskSubject(plan.Task{ID: "T-02", Goal: "Fix the\x1b finding " + strings.Repeat("again ", 20)})
	if !strings.HasPrefix(got, "Fix the finding again") || !strings.HasSuffix(got, "again…") || len([]rune(got)) > subjects+1 {
		t.Errorf("%q", got)
	}
}

func TestTheSummaryOfATask(t *testing.T) {
	b := approved(t)
	b.Step = true
	out := b.runs("● T-01  ", "  ✓ Ready in 0s, tests passing\n    changed  app.go", "\n\n  Next   Verify, from the cheapest", "\n  Go on? [Y/n]")
	if strings.Contains(out, "is ready.") {
		t.Error("the summary says it once:", out)
	}
}

// oneEach gives each criterion a task of its own.
func oneEach(t *testing.T) *bench {
	t.Helper()
	b := newBench(t)
	b.Config.Tasks.MaxCriteria = 1
	return b
}

const notice = "T-02 needed no work: the code of an earlier task already passes its tests.\n"

func TestReadyTaskJoinsTheNextPause(t *testing.T) {
	b := oneEach(t)
	b.writeSpec(goodSpec + "- AC-03 (US-01, functional): an empty text gives \"vazio\".\n")
	b.approveSpec()
	p := goodPlan()
	p.Criteria = append(p.Criteria, plan.Row{Criterion: "AC-03", Seam: "SEAM-01", DependsOn: []string{}})
	b.cast["planner"] = func(string, string) any { return p }
	third := "\nfunc TestF001AC03Empty(t *testing.T) {\n\tif _, err := Sum(\"\", \"2\"); err == nil || err.Error() != \"vazio\" {\n\t\tt.Error(err)\n\t}\n}\n"
	b.cast["tester"] = func(dir, _ string) any { b.write(dir, testsFile, goodTests+third); return testsAnswer{} }
	calls := 0
	b.cast["builder"] = func(dir, _ string) any {
		calls++
		code := goodCode
		if calls == 2 {
			code = strings.Replace(goodCode, "x, err", "if a == \"\" {\n\t\treturn 0, errors.New(\"vazio\")\n\t}\n\tx, err", 1)
		}
		b.write(dir, "app.go", code)
		return built{ExistingDefects: none, StillOpen: none, Subject: "add numbers", Report: "Done."}
	}
	b.Step = true
	out := b.runs(notice)
	// The pause of T-03 begins with the notice of T-02, and T-02 has no pause.
	_, third3, _ := strings.Cut(out, "● T-03")
	before, _, _ := strings.Cut(third3, "✓ Ready")
	if calls != 2 || !strings.Contains(before, notice) || strings.Count(out, "✓ Ready") != 2 || strings.Count(out, notice) != 1 {
		t.Error(calls, out)
	}
}

func TestReadyTaskAtTheEnd(t *testing.T) {
	b := oneEach(t)
	b.approveSpec()
	b.Step = true
	out := b.runs(notice)
	at, verify := strings.Index(out, notice), strings.Index(out, "=== Verify, tests")
	if at < 0 || at > verify || strings.Count(out, notice) != 1 {
		t.Error(out)
	}
}
