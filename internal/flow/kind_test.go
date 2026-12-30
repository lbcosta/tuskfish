package flow

import (
	"slices"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/plan"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

const request = "Add the sum of two numbers"

// unspecified turns the feature of the bench into work without a spec, with one
// task committed, and leaves only the Builder to be called.
func (b *bench) unspecified(kind string) {
	b.t.Helper()
	b.Feature.Kind, b.Feature.Request = kind, request
	// The spec that the bench wrote is not part of this work.
	must(b.t, workspace.Remove(b.Feature.Tree, b.Feature.Spec()))
	task := plan.Task{ID: plan.TaskID(1), Type: "chore", Origin: kind, Goal: request}
	must(b.t, b.addTask(b.t.Context(), task, "docs: add the request of 001", map[string]string{}))
	must(b.t, b.Feature.Save())
	for _, name := range []string{"spec-reviewer", "planner", "tester", "plan-reviewer", "code-reviewer", "standards-reviewer", ""} {
		delete(b.cast, name)
	}
}

func stageResults(stages []feature.Stage) []string {
	var out []string
	for _, s := range stages {
		out = append(out, s.Name+": "+s.Result)
	}
	return out
}

func TestWorkWithoutASpecReachesThePullRequest(t *testing.T) {
	b := newBench(t)
	b.unspecified(feature.Wide)
	must(t, b.Run(t.Context()))
	want := []string{
		"tests: passed", "static: passed", "dependencies: passed", "security: passed", "mutation: did not run",
		"convergence: did not run", "standards: did not run", "security review: did not run", "measurement: did not run",
	}
	if got := stageResults(b.Feature.Stages); !slices.Equal(got, want) {
		t.Error(got)
	}
	pr := b.sent("POST /repos/someone/app/pulls")
	for _, want := range []string{
		"\n" + request + "\n",
		`This pull request has no spec. The request was: "` + request + `"`,
		"| convergence | did not run: the change has no spec |",
		"Documents of the feature: [tasks](",
	} {
		if !strings.Contains(pr, want) {
			t.Errorf("the pull request lacks %q:\n%s", want, pr)
		}
	}
	for _, not := range []string{"## Acceptance criteria", "[spec](", "[plan]("} {
		if strings.Contains(pr, not) {
			t.Errorf("the pull request has %q:\n%s", not, pr)
		}
	}
}

func TestAFeatureStillTakesEveryStep(t *testing.T) {
	b := approved(t)
	must(t, b.Run(t.Context()))
	want := []string{
		"tests: passed", "static: passed", "dependencies: passed", "security: passed", "mutation: did not run",
		"convergence: passed", "standards: passed", "security review: did not run", "measurement: did not run",
	}
	if got := stageResults(b.Feature.Stages); !slices.Equal(got, want) {
		t.Error(got)
	}
	pr := b.sent("POST /repos/someone/app/pulls")
	for _, want := range []string{"## Acceptance criteria", "Documents of the feature: [spec](", "), [plan](", "), [tasks]("} {
		if !strings.Contains(pr, want) {
			t.Errorf("the pull request lacks %q:\n%s", want, pr)
		}
	}
	if b.Feature.Red == "" || b.Feature.Analysis == nil {
		t.Error("the Tester or the Plan Reviewer did not work")
	}
}

func TestCIAcceptsWorkWithoutASpec(t *testing.T) {
	b := newBench(t)
	b.unspecified(feature.Small)
	b.write(b.Feature.Tree, "app.go", goodCode)
	must(t, b.commit(t.Context(), "chore: change", "app.go"))
	var out strings.Builder
	ci := CI{Repo: b.Feature.Repo(), Checks: b.Checks, Out: &out}
	if err := ci.Run(t.Context()); err != nil {
		t.Error(err, out.String())
	}
}
