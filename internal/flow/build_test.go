package flow

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/checks"
	"github.com/lbcosta/tuskfish/internal/plan"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

const oldTest = "package app\n\nimport \"testing\"\n\nfunc TestOld(t *testing.T) {\n\tif v, _ := Sum(\"0\", \"0\"); v != 0 {\n\t\tt.Error(v)\n\t}\n}\n"

func approved(t *testing.T) *bench {
	t.Helper()
	b := newBench(t)
	b.approveSpec()
	return b
}

func TestFromPlanToCode(t *testing.T) {
	b := approved(t)
	must(t, b.Run(t.Context()))
	want := `chore: start
docs: add the spec of feature 001
docs: add the plan and tasks of feature 001
test: add the failing acceptance tests of feature 001
feat: add numbers (T-01)`
	if got := b.log(); got != want {
		t.Error(got)
	}
	red, err := workspace.Read(b.Feature.Tree, b.Feature.Folder()+"/red/T-01.log")
	if err != nil || !strings.Contains(red, "=== TestF001AC01Sum") {
		t.Error(red, err)
	}
	must(t, b.clean(t.Context()))
}

func TestWhatWritersSee(t *testing.T) {
	b := approved(t)
	see := func(dir string, want map[string]bool) {
		for name, there := range want {
			if _, err := workspace.Read(dir, name); (err == nil) != there {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
	builder := b.cast["builder"]
	b.cast["plan-reviewer"] = func(dir, _ string) any {
		see(dir, map[string]bool{b.Feature.Folder() + "/red/T-01.log": true, testsFile: true, b.Feature.Folder() + "/tasks.md": true, ".claude/settings.json": false})
		return analysis{[]analysisGap{}, []note{}}
	}
	b.cast["builder"] = func(dir, request string) any {
		see(dir, map[string]bool{b.Feature.Folder() + "/red/T-01.log": false, b.Feature.Folder() + "/plan.md": true, "specs/000-old/spec.md": false})
		for _, want := range []string{"Be simple.", "TestF001AC02Text", "SEAM-01", "1 and 2 give 3"} {
			if !strings.Contains(request, want) {
				t.Errorf("the request lacks %q:\n%s", want, request)
			}
		}
		b.write(dir, b.Feature.Folder()+"/spec.md", "easier") // tuskfish ignores it
		return builder(dir, request)
	}
	must(t, b.Run(t.Context()))
	if text, _ := workspace.Read(b.Feature.Tree, b.Feature.Spec()); text != goodSpec {
		t.Error("the Builder changed the spec:", text)
	}
}

func TestBadAcceptanceTestsGoBack(t *testing.T) {
	b := approved(t)
	steps := []struct{ file, text, refusal string }{
		{testsFile, strings.Replace(goodTests, "TestF001AC02Text", "TestF001AC03Text", 1), "AC-02 has no test"},
		{testsFile, strings.Replace(goodTests, "v != 3", "v != 0", 1), "already passes"},
		{testsFile, strings.Replace(goodTests, "Sum(\"1\"", "Add(\"1\"", 1), "undefined: Add"},
		{testsFile, strings.Replace(goodTests, "{\n", "{\n\tt.Skip()\n", 1), "is skipped"},
		{"app.go", goodCode, "only tests"},
		{"", "", ""},
	}
	b.Config.Builder.MaxAttempts = len(steps)
	n := 0
	b.cast["tester"] = func(dir, request string) any {
		if n > 0 && !strings.Contains(request, steps[n-1].refusal) {
			t.Errorf("round %d does not say %q:\n%s", n, steps[n-1].refusal, request)
		}
		b.write(dir, testsFile, goodTests)
		b.write(dir, "app.go", stubCode)
		if s := steps[n]; s.file != "" {
			b.write(dir, s.file, s.text)
		}
		n++
		return testsAnswer{}
	}
	must(t, b.Run(t.Context()))
	if n != len(steps) {
		t.Error(n)
	}
}

func TestSpecProblemFoundByTheTester(t *testing.T) {
	b := approved(t)
	b.cast["tester"] = func(string, string) any { return testsAnswer{SpecProblem: "AC-01 contradicts AC-02"} }
	b.wantStop(b.Run(t.Context()), "contradicts", "chat")
}

func TestProjectThatAlreadyFails(t *testing.T) {
	b := approved(t)
	b.write(b.Feature.Tree, "app_test.go", strings.Replace(oldTest, "v != 0", "v == 0", 1))
	must(t, b.commit(t.Context(), "x", "app_test.go"))
	b.wantStop(b.Run(t.Context()), "TestOld already fails", "run")
}

func gap(where string) analysis {
	return analysis{[]analysisGap{{where, "AC-01", "proves nothing", "prove it"}}, []note{}}
}

func TestAnalysisSendsTheWorkBack(t *testing.T) {
	b := approved(t)
	calls := map[string]int{}
	for _, who := range []string{"planner", "tester"} {
		act := b.cast[who]
		b.cast[who] = func(dir, request string) any {
			calls[who]++
			if calls[who] == map[string]int{"planner": 2, "tester": 3}[who] && !strings.Contains(request, "proves nothing") {
				t.Errorf("%s was not told why:\n%s", who, request)
			}
			return act(dir, request)
		}
	}
	b.cast["plan-reviewer"] = func(string, string) any {
		calls["reader"]++
		return map[int]analysis{1: gap("plan"), 2: gap("tests"), 3: {[]analysisGap{}, []note{}}}[calls["reader"]]
	}
	b.wantStop(b.Run(t.Context()), "proves nothing", "approve")
	b.answers("no", "a better test", "")
	must(t, b.Approve(t.Context()))
	must(t, b.Run(t.Context()))
	if fmt.Sprint(calls) != "map[planner:2 reader:3 tester:3]" {
		t.Error(calls)
	}
}

func TestMaintainerOverrulesTheReader(t *testing.T) {
	b := approved(t)
	b.cast["plan-reviewer"] = func(string, string) any { return gap("spec") }
	b.wantStop(b.Run(t.Context()), "proves nothing", "approve")
	b.answers("yes")
	must(t, b.Approve(t.Context()))
	must(t, b.Run(t.Context()))
}

func TestBuilderLearnsAndThenStops(t *testing.T) {
	b := approved(t)
	n, good := 0, b.cast["builder"]
	b.cast["builder"] = func(dir, request string) any {
		n++
		switch n {
		case 1:
			b.write(dir, "app.go", strings.Replace(goodCode, "x + y", "x - y", 1))
		case 2:
			if !strings.Contains(request, "TestF001AC01Sum must pass") || strings.Contains(request, "Be simple.") {
				t.Error("the conversation goes on, with only what failed:", request)
			}
			b.write(dir, "app.go", strings.Replace(goodCode, "return x + y", "if x == 0 {\n\t\treturn 9, nil\n\t}\n\treturn x + y", 1))
		case 3:
			if !strings.Contains(request, "TestOld passed before") {
				t.Error(request)
			}
		case 4:
			if !strings.Contains(request, "Attempt 3") {
				t.Error("a new session needs the notes:", request)
			}
			if text, _ := workspace.Read(dir, "app.go"); text != stubCode {
				t.Error("a new session starts from the last commit")
			}
		case 7:
			return good(dir, request)
		}
		return built{ExistingDefects: none, StillOpen: none, Subject: "x", Report: "I tried."}
	}
	b.wantStop(b.Run(t.Context()), "got stuck on T-01", "run")
	if n != 6 {
		t.Error(n)
	}
	must(t, b.Run(t.Context()))
	if notes, err := workspace.Read(b.Feature.Tree, b.Feature.Folder()+"/notes/T-01.md"); err != nil || !strings.Contains(notes, "I tried.") {
		t.Error(notes, err)
	}
}

func TestDispute(t *testing.T) {
	b := approved(t)
	good, tester, asked := b.cast["builder"], b.cast["tester"], 0
	b.cast["builder"] = func(string, string) any {
		return built{ExistingDefects: none, StillOpen: none, WrongTest: "TestF001AC01Sum wants 4"}
	}
	b.cast["tester"] = func(dir, request string) any {
		if asked++; asked == 2 && !strings.Contains(request, "wants 4") {
			t.Error(request)
		}
		return tester(dir, request)
	}
	b.wantStop(b.Run(t.Context()), "disagree", "chat")
	b.cast["builder"] = good
	must(t, b.Run(t.Context()))
	if asked != 2 {
		t.Error(asked)
	}
}

func TestSensitiveFileNeedsTheMaintainer(t *testing.T) {
	b := approved(t)
	good := b.cast["builder"]
	b.cast["builder"] = func(dir, request string) any {
		if !strings.Contains(request, "did not allow") {
			b.write(dir, "migrations/1.sql", "drop table x;\n")
		}
		return good(dir, request)
	}
	b.wantStop(b.Run(t.Context()), "migrations/1.sql", "approve")
	b.answers("no")
	must(t, b.Approve(t.Context()))
	must(t, b.Run(t.Context()))
	if _, err := workspace.Read(b.Feature.Tree, "migrations/1.sql"); err == nil {
		t.Error("the refused file was committed")
	}
}

func TestSizeWaitsForTheMaintainer(t *testing.T) {
	b := approved(t)
	b.Config.PR.MaxLines = 3
	b.wantStop(b.Run(t.Context()), "lines of code", "approve")
	b.answers("yes")
	must(t, b.Approve(t.Context()))
	must(t, b.Run(t.Context()))
}

func TestTasksOfTwoSeams(t *testing.T) {
	b := approved(t)
	b.cast["planner"] = func(string, string) any {
		p := goodPlan()
		p.Seams = append(p.Seams, plan.Seam{ID: "SEAM-02", Interface: "errors", Files: []string{"app.go"}})
		p.Criteria[1].Seam, p.Criteria[1].DependsOn = "SEAM-02", []string{"AC-01"}
		return p
	}
	n := 0
	b.cast["builder"] = func(dir, request string) any {
		n++
		text := goodCode
		if n == 1 {
			text = strings.Replace(goodCode, "número inválido", "later", 1)
			if !strings.Contains(request, "may go on failing") {
				t.Error(request)
			}
		}
		b.write(dir, "app.go", text)
		return built{ExistingDefects: none, StillOpen: none, Subject: fmt.Sprintf("step %d", n)}
	}
	must(t, b.Run(t.Context()))
	if log := b.log(); !strings.HasSuffix(log, "feat: step 1 (T-01)\nfeat: step 2 (T-02)") {
		t.Error(log)
	}
}

func TestReadyCriterionNeedsNoSession(t *testing.T) {
	b := approved(t)
	must(t, b.Run(t.Context()))
	b.cast["builder"] = nil
	b.writeSpec(strings.Replace(goodSpec, "add numbers", "add two numbers", 1))
	b.approveSpec()
	must(t, b.Run(t.Context()))
}

func TestLastTaskLeavesNothingFailing(t *testing.T) {
	b := newBench(t)
	b.Feature.Tasks = []plan.Task{{ID: "T-01", Covers: []string{"AC-01"}}, {ID: "T-02", Covers: []string{"AC-02"}}}
	later := checks.Test{Dir: ".", Name: "TestF001AC02Text"}
	if !b.mayFail(b.Feature.Tasks[0], later) {
		t.Error("the test of a later task may fail")
	}
	b.Feature.Done = []string{"T-01"}
	if b.mayFail(b.Feature.Tasks[1], later) {
		t.Error("nothing may fail after the last task")
	}
}

func TestSubject(t *testing.T) {
	task := plan.Task{ID: "T-01", Type: "fix"}
	for in, want := range map[string]string{"feat(x): do it.": "fix: do it (T-01)", "": "fix: complete the task (T-01)", "a\nb": "fix: a b (T-01)", strings.Repeat("x", 90): "fix: complete the task (T-01)"} {
		if got := subject(task, in); got != want {
			t.Error(got)
		}
	}
}

func TestAgainIsNotShown(t *testing.T) {
	if errors.As(errAgain, new(Stop)) {
		t.Error("errAgain is internal")
	}
}

func TestWhoWritesOrJudgesTestsHasTheSameRules(t *testing.T) {
	b := approved(t)
	got := map[string]bool{}
	for _, who := range []string{"tester", "builder", "plan-reviewer"} {
		play := b.cast[who]
		b.cast[who] = func(dir, request string) any {
			got[who] = strings.Contains(request, prompt("tests.md"))
			return play(dir, request)
		}
	}
	must(t, b.Run(t.Context()))
	if fmt.Sprint(got) != "map[builder:true plan-reviewer:true tester:true]" {
		t.Error(got)
	}
}
