package plan

import (
	"slices"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/spec"
)

func theSpec() spec.Spec {
	return spec.Parse("- US-01: x\n- AC-01 (US-01, functional): a\n- AC-02 (US-01, functional): b\n- AC-03 (US-01, functional): c\n- AC-04 (US-01, functional): d\n- AC-05 (US-01, non-functional: security): e\n")
}

func thePlan() Plan {
	return Plan{
		Approach: "Do it.", Summary: "Does it.",
		Seams: []Seam{{"SEAM-01", "func A()", []string{"a.go"}}, {"SEAM-02", "GET /b", []string{"b.go"}}},
		Criteria: []Row{
			{"AC-01", "SEAM-01", nil}, {"AC-02", "SEAM-01", nil},
			{"AC-03", "SEAM-02", []string{"AC-01"}}, {"AC-04", "SEAM-01", nil},
		},
	}
}

func TestProblems(t *testing.T) {
	if p := thePlan().Problems(theSpec()); len(p) > 0 {
		t.Fatal(p)
	}
	for want, change := range map[string]func(*Plan){
		"AC-04 has no row":     func(p *Plan) { p.Criteria = p.Criteria[:3] },
		"not in the spec":      func(p *Plan) { p.Criteria[0].Criterion = "AC-99" },
		"more than one row":    func(p *Plan) { p.Criteria[1].Criterion = "AC-01" },
		"not a seam":           func(p *Plan) { p.Criteria[0].Seam = "SEAM-09" },
		"repeated":             func(p *Plan) { p.Seams[1].ID = "SEAM-01" },
		"depends on itself":    func(p *Plan) { p.Criteria[0].DependsOn = []string{"AC-03"} },
		"plain file name":      func(p *Plan) { p.Contracts = []File{{"../../x", "y"}} },
		"summary is empty":     func(p *Plan) { p.Summary = " " },
		`the chore "x" points`: func(p *Plan) { p.Upkeep = []Upkeep{{"chore", "x", ""}} },
	} {
		p := thePlan()
		change(&p)
		if got := strings.Join(p.Problems(theSpec()), "\n"); !strings.Contains(got, want) {
			t.Errorf("want %q, got %q", want, got)
		}
	}
}

func TestTasksRespectSeamDependencyAndLimit(t *testing.T) {
	p := thePlan()
	p.Upkeep = []Upkeep{{"refactor", "split A", "SEAM-01"}}
	got := p.Tasks(2)
	want := [][]string{nil, {"AC-01", "AC-02"}, {"AC-03"}, {"AC-04"}}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		if !slices.Equal(got[i].Covers, want[i]) || got[i].ID != TaskID(i+1) {
			t.Errorf("task %d: %+v", i, got[i])
		}
	}
	if !slices.Equal(got[2].DependsOn, []string{"T-02"}) || got[0].Type != "refactor" {
		t.Errorf("%+v", got)
	}
}

func TestNeedsApproval(t *testing.T) {
	if r := thePlan().NeedsApproval(nil); len(r) > 0 {
		t.Error("a plain plan must go on by itself:", r)
	}
	for name, change := range map[string]func(*Plan){
		"data": func(p *Plan) { p.DataModel = "x" }, "api": func(p *Plan) { p.Contracts = []File{{"a.yaml", "x"}} },
		"adr": func(p *Plan) { p.ADRs = []ADR{{"T", "x"}} }, "package": func(p *Plan) { p.Packages = []Package{{"a.b/c", "v1", "x"}} },
		"mcp": func(p *Plan) { p.MCPs = []string{"db"} },
	} {
		p := thePlan()
		change(&p)
		if len(p.NeedsApproval([]string{"other"})) != 1 {
			t.Error(name, "did not ask for approval")
		}
	}
}

func TestFiles(t *testing.T) {
	p := thePlan()
	p.ADRs = []ADR{{"Use SQLite, not files!", "Because."}}
	f := p.Files("001", "specs/001-x", 7)
	if len(f) != 2 || !strings.Contains(f["docs/adr/0007-use-sqlite-not-files.md"], "# 7. Use SQLite") || !strings.Contains(f["specs/001-x/plan.md"], "| AC-03 | SEAM-02 | AC-01 |") {
		t.Error(f)
	}
}
