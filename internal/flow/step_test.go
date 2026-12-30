package flow

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/ask"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

// pauses returns the headline of each pause so far.
func (b *bench) pauses() []string {
	var out []string
	for line := range strings.Lines(b.out.String()) {
		if title, ok := strings.CutPrefix(line, "=== "); ok && !strings.HasPrefix(title, "RUN") {
			out = append(out, strings.TrimSpace(title))
		}
		if title, ok := strings.CutPrefix(line, "✓ "); ok && strings.HasPrefix(title, "The plan") {
			out = append(out, strings.TrimSpace(title))
		}
		if task, ok := strings.CutPrefix(line, "  ✓ "); ok && b.Step { // the pause of a task
			out = append(out, strings.TrimSpace(task))
		}
	}
	return out
}

func (b *bench) wantPauses(want ...string) {
	b.t.Helper()
	got := b.pauses()
	if !slices.EqualFunc(got, want, strings.HasPrefix) {
		b.t.Fatalf("want these pauses:\n%s\n\ngot:\n%s", strings.Join(want, "\n"), strings.Join(got, "\n"))
	}
}

func TestOneStepAtATime(t *testing.T) {
	b := approved(t)
	b.Step = true
	b.answers(slices.Repeat([]string{"yes"}, 12)...)
	must(t, b.Run(t.Context()))
	b.wantPauses(
		"Feature 001, one step at a time.", "The plan is ready: 1 task. Nothing needs your approval.", "The acceptance tests are ready",
		"The Plan Reviewer found nothing that blocks", "Ready in 0s, tests passing", "Verify, tests: passed", "Verify, static: passed",
		"Verify, dependencies: passed", "Verify, security: passed", "Verify, convergence: passed", "Verify, standards: passed",
		"Verify, measurement did not run",
	)
}

func TestStopAndGoOn(t *testing.T) {
	b := approved(t)
	b.Step = true
	b.answers("yes", "yes", "no")
	err := b.Run(t.Context())
	b.wantStop(err, "You stopped here", "tuskfish run -step 001")
	if s, _ := errors.AsType[Stop](err); !s.ByHand {
		t.Error("the maintainer needs no notice of a stop of their own")
	}
	if !strings.HasSuffix(b.log(), "test: add the failing acceptance tests of feature 001") {
		t.Error("only the finished steps may be in the history:", b.log())
	}
	b.cast["planner"] = func(string, string) any { t.Error("the plan was already ready"); return goodPlan() }
	b.cast["tester"] = func(string, string) any { t.Error("the tests were already ready"); return testsAnswer{} }
	b.out.Reset()
	b.answers("yes", "no")
	b.wantStop(b.Run(t.Context()), "You stopped here", "run -step")
	b.wantPauses("Feature 001, one step at a time.", "The Plan Reviewer found nothing that blocks")
}

func TestStopBeforeSending(t *testing.T) {
	b := approved(t)
	b.Step = true
	b.answers(append(slices.Repeat([]string{"yes"}, 11), "no")...)
	b.wantStop(b.Run(t.Context()), "You stopped here", "run -step")
	if b.sent("POST") != "" {
		t.Error("nothing may reach GitHub before the last yes")
	}
	b.out.Reset()
	b.answers("") // Enter
	must(t, b.Run(t.Context()))
	b.wantPauses("Feature 001, one step at a time.")
	if b.sent("POST /repos/someone/app/pulls") == "" {
		t.Error("the pull request did not open")
	}
}

func TestStepShowsARefusal(t *testing.T) {
	b := approved(t)
	b.Step = true
	b.cast["builder"] = func(dir, _ string) any {
		b.write(dir, "app.go", stubCode+"\n// nothing\n")
		return built{ExistingDefects: none, StillOpen: none, Report: "Done."}
	}
	b.answers("yes", "yes", "yes", "yes", "no")
	b.wantStop(b.Run(t.Context()), "You stopped here", "run -step")
	if got := b.pauses(); !strings.HasPrefix(got[len(got)-1], "A script refused attempt 1 of") {
		t.Error(got)
	}
	if !strings.Contains(b.out.String(), "TestF001AC01Sum") {
		t.Error("the refusal must say why")
	}
}

func TestStepShowsAFailureOfVerify(t *testing.T) {
	b := approved(t)
	b.Step = true
	calls := 0
	b.cast["golangci-lint"] = func(dir, _ string) any {
		if text, err := workspace.Read(dir, "app.go"); err == nil && strings.Contains(text, "strconv") {
			calls++
			return `{"Issues":[{"FromLinter":"unused","Text":"y is odd","Pos":{"Filename":"app.go","Line":9}}]}`
		}
		return `{"Issues":[]}`
	}
	b.answers(append(slices.Repeat([]string{"yes"}, 6), "no")...)
	b.wantStop(b.Run(t.Context()), "You stopped here", "run -step")
	if got := b.pauses(); calls == 0 || got[len(got)-1] != "Verify, static: failed." {
		t.Error(calls, got)
	}
	if out := b.out.String(); !strings.Contains(out, "y is odd") || !strings.Contains(out, "writes the code of T-02") {
		t.Error(out)
	}
}

func TestNoPauseWithoutTheMode(t *testing.T) {
	b := approved(t)
	b.answers("no")
	must(t, b.Run(t.Context()))
	b.wantPauses()
}

func TestNoPauseBeforeAnApproval(t *testing.T) {
	b := approved(t)
	p := goodPlan()
	p.HardToUndo = []string{"Deletes a column."}
	b.cast["planner"] = func(string, string) any { return p }
	b.Step = true
	b.answers("yes")
	b.wantStop(b.Run(t.Context()), "The plan needs your approval", "tuskfish approve -step 001")
	b.out.Reset()
	b.wantStop(b.Run(t.Context()), "The plan needs your approval", "tuskfish approve -step 001")
	b.wantPauses()
}

func TestInterruptAPause(t *testing.T) {
	b := approved(t)
	b.Step = true
	never, w := io.Pipe()
	defer func() { _ = w.Close() }()
	b.Ask = ask.New(never, io.Discard)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := b.pause(ctx, "Done.", "more."); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

func TestThePlanPauseIsInBlocksAndNamesTheTasks(t *testing.T) {
	b := approved(t)
	b.Step = true
	b.cast["planner"] = func(string, string) any {
		p := goodPlan()
		p.Summary = "One function.\n- No data changes."
		return p
	}
	b.answers("yes", "no")
	b.wantStop(b.Run(t.Context()), "You stopped here", "run -step")
	want := "✓ The plan is ready: 1 task. Nothing needs your approval.\n\nWhat the plan does\n  - One function.\n  - No data changes.\n\nTasks\n  T-01  1 and 2 give 3.   AC-01, AC-02\n\nRead it\n  Plan:"
	if !strings.Contains(b.out.String(), want) || !strings.Contains(b.out.String(), "\n\nNext   the Tester") {
		t.Error(b.out)
	}
}
