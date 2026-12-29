package flow

import (
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/plan"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

func (b *bench) pull() string {
	b.t.Helper()
	must(b.t, b.Run(b.t.Context()))
	return b.sent("POST /repos/someone/app/pulls")
}

func TestReadersOnlyInformAboutStyleAndExtras(t *testing.T) {
	b := approved(t)
	rules, err := workspace.Read(b.Feature.Tree, "constitution.md")
	must(t, err)
	rule := strings.TrimPrefix(strings.TrimSpace(strings.Split(rules, "\n")[0]), "# ")
	line := "x, err := strconv.Atoi(a)"
	builds := 0
	good := b.cast["builder"]
	b.cast["builder"] = func(dir, request string) any { builds++; return good(dir, request) }
	b.cast["goldfish-converge"] = func(string, string) any {
		return divergence{[]codeGap{}, []unasked{
			{File: "app.go", Behavior: "it also subtracts", SpecLine: "Subtracting."},
			{File: "app.go", Behavior: "it also logs", SpecLine: "invented words"},
		}, []note{}}
	}
	b.cast["goldfish-standards"] = func(dir, request string) any {
		diff, err := workspace.Read(dir, b.Feature.Folder()+"/change.diff")
		if err != nil || !strings.Contains(diff, "+	"+line) || strings.Contains(diff, "spec.md") || !strings.Contains(request, "- app.go\n") {
			t.Error(err, diff, request)
		}
		sign := point{Rule: "Mysterious Name", File: "app.go", Code: line, Problem: "x says nothing.", Suggestion: "Name it."}
		with := func(change func(*point)) point { p := sign; change(&p); return p }
		return standards{[]point{
			with(func(p *point) { p.Code, p.Problem = "y := 7", "invented code" }),
			with(func(p *point) { p.File, p.Code, p.Problem = "constitution.md", rule, "not in the change" }),
			with(func(p *point) {
				p.Rule, p.SourceFile, p.SourceLine, p.Problem = projectRule, "constitution.md", "never said", "invented rule"
			}),
			with(func(p *point) {
				p.Rule, p.SourceFile, p.SourceLine, p.Problem = projectRule, "app.go", line, "not a rule"
			}),
			with(func(p *point) {
				p.Rule, p.SourceFile, p.SourceLine, p.Problem = projectRule, "constitution.md", rule, "real rule."
			}),
			sign, sign, sign, sign, with(func(p *point) { p.Problem = "one too many" }),
		}}
	}
	pr := b.pull()
	if builds != 1 {
		t.Error("observations must not send work back:", builds)
	}
	for _, want := range []string{
		"Nobody asked for this, in `app.go`: it also subtracts (the spec says \"Subtracting.\")",
		"it also logs (the spec does not mention it)",
		"real rule. Suggestion: Name it. (constitution.md says \"" + rule + "\")",
		"- `app.go`: x says nothing. Suggestion: Name it. (possible Mysterious Name)",
		"| standards | passed | listed above |", "dropped 4 other point(s)",
	} {
		if !strings.Contains(pr, want) {
			t.Errorf("the pull request lacks %q:\n%s", want, pr)
		}
	}
	for _, no := range []string{"invented", "not in the change", "not a rule", "one too many", "hard to undo"} {
		if strings.Contains(pr, no) {
			t.Errorf("the pull request must not say %q:\n%s", no, pr)
		}
	}
}

func TestStandardsReaderThatFailsDoesNotStop(t *testing.T) {
	b := approved(t)
	b.cast["goldfish-standards"] = func(string, string) any { return "no answer" }
	if pr := b.pull(); !strings.Contains(pr, "This reading did not run: the answer of the Standards Reviewer is not valid") {
		t.Error(pr)
	}
	if got := b.Feature.Stages[6]; got.Result != feature.Skipped {
		t.Error(got)
	}
}

func TestWarningWhenTheMergeIsHardToUndo(t *testing.T) {
	b := approved(t)
	b.Config.Sensitive.Paths = append(b.Config.Sensitive.Paths, "app.go")
	b.cast["planner"] = func(string, string) any {
		p := goodPlan()
		p.HardToUndo = []string{"numbers are stored as text"}
		p.DataModel, p.OldVersionReads = "A table.", "not sure"
		return p
	}
	b.wantStop(b.Run(t.Context()), "hard to undo", "approve")
	b.answers("", "Keep the data.")
	_ = b.Approve(t.Context())
	if b.Feature.ApprovedPlan != "" {
		t.Error("Enter approved a plan that is hard to undo")
	}
	b.wantStop(b.Run(t.Context()), "hard to undo", "approve")
	b.answers("yes")
	must(t, b.Approve(t.Context()))
	pr := b.pull()
	want := "> [!WARNING]\n> **This merge is hard to undo.** Look at these points before you merge. The feature:\n>\n" +
		"> - changes the stored data\n> - makes a decision that is hard to undo: numbers are stored as text\n> - changes a sensitive file: `app.go`\n\nadd numbers."
	if _, body, _ := strings.Cut(pr, "\nAdd\n"); !strings.HasPrefix(body, want) {
		t.Error("the warning must open the pull request:", body)
	}
}

func TestDataThatTheOldVersionOpensHasNoWarning(t *testing.T) {
	b := approved(t)
	b.cast["planner"] = func(string, string) any {
		p := goodPlan()
		p.DataModel, p.OldVersionReads = "A table.", "yes"
		return p
	}
	b.wantStop(b.Run(t.Context()), "changes the stored data", "approve")
	b.answers("yes")
	must(t, b.Approve(t.Context()))
	pr := b.pull()
	if strings.Contains(pr, "[!WARNING]") {
		t.Error("warned about data that the previous version opens:", pr)
	}
	if !strings.Contains(pr, "**For the user:** adding now works.\n\nChanges the stored data. The previous version still opens it.\n") {
		t.Error(pr)
	}
}

func TestOnlyWhatStaysAfterARevertIsHardToUndo(t *testing.T) {
	p := goodPlan()
	p.MCPs, p.Packages = []string{"x"}, []plan.Package{{Path: "a.example/b", Version: "v1.0.0"}}
	if got := strings.Join(p.HardToRevert(), "\n"); got != "brings a new package: a.example/b" {
		t.Error(got)
	}
}
