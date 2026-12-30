package flow

import (
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/plan"
)

const keptSpec = goodSpec + "- AC-03 (US-01, functional, kept): two numbers are accepted.\n"

// keptTest passes on the code of main, whose Sum returns no error.
const keptTest = `
func TestF001AC03Accepts(t *testing.T) {
	if _, err := Sum("1", "2"); err != nil {
		t.Error(err)
	}
}
`

func withKept(t *testing.T, test string) *bench {
	t.Helper()
	b := newBench(t)
	b.writeSpec(keptSpec)
	b.approveSpec()
	b.cast["planner"] = func(string, string) any {
		p := goodPlan()
		p.Criteria = append(p.Criteria, plan.Row{Criterion: "AC-03", Seam: "SEAM-01", DependsOn: []string{}})
		return p
	}
	b.cast["tester"] = func(dir, _ string) any {
		b.write(dir, testsFile, goodTests+test)
		return testsAnswer{}
	}
	return b
}

func TestAKeptCriterionPassesBeforeTheCode(t *testing.T) {
	b := withKept(t, keptTest)
	tester := b.cast["tester"]
	b.cast["tester"] = func(dir, request string) any {
		for _, want := range []string{"AC-03 is marked kept", "must pass now"} {
			if !strings.Contains(request, want) {
				t.Errorf("the request lacks %q:\n%s", want, request)
			}
		}
		return tester(dir, request)
	}
	must(t, b.Run(t.Context()))
	if body := b.sent("POST /repos/someone/app/pulls"); !strings.Contains(body, "`TestF001AC03Accepts` | passed, kept | passed |") {
		t.Error(body)
	}
}

func TestAKeptTestThatFailsGoesBack(t *testing.T) {
	b := withKept(t, strings.Replace(keptTest, "err != nil", "err == nil", 1))
	b.Config.Builder.MaxAttempts = 1
	b.wantStop(b.Run(t.Context()), "AC-03 is marked kept", "run")
}

func TestTheApprovalCountsTheKeptCriteria(t *testing.T) {
	b := newBench(t)
	b.writeSpec(keptSpec)
	b.approveSpec()
	if !strings.Contains(b.out.String(), "with 3 criteria, 1 of them kept (behavior the application already has)") {
		t.Error(b.out)
	}
}
