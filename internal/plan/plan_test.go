package plan

import (
	"slices"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/spec"
)

func given() Given {
	return Given{Notes: []spec.Note{{ID: "NOTE-01", Text: "Keep it."}}, Sites: []string{"go.dev"}, Refused: []string{"blog.example"}, Spec: spec.Parse("- US-01: x\n- AC-01 (US-01, functional): a\n- AC-02 (US-01, functional): b\n- AC-03 (US-01, functional): c\n- AC-04 (US-01, functional): d\n- AC-05 (US-01, non-functional: security): e\n")}
}

func thePlan() Plan {
	return Plan{
		Approach: "Do it.", Summary: "Does it.", Notes: []Answer{{"NOTE-01", true, "It stays.", "Keep it."}},
		Seams: []Seam{{"SEAM-01", "func A()", []string{"a.go"}, false}, {"SEAM-02", "GET /b", []string{"b.go"}, false}},
		Criteria: []Row{
			{"AC-01", "SEAM-01", nil}, {"AC-02", "SEAM-01", nil},
			{"AC-03", "SEAM-02", []string{"AC-01"}}, {"AC-04", "SEAM-01", nil},
		},
	}
}

func TestProblems(t *testing.T) {
	if p := thePlan().Problems(given()); len(p) > 0 {
		t.Fatal(p)
	}
	for want, change := range map[string]func(*Plan){
		"AC-04 has no row":         func(p *Plan) { p.Criteria = p.Criteria[:3] },
		"not in the spec":          func(p *Plan) { p.Criteria[0].Criterion = "AC-99" },
		"more than one row":        func(p *Plan) { p.Criteria[1].Criterion = "AC-01" },
		"not a seam":               func(p *Plan) { p.Criteria[0].Seam = "SEAM-09" },
		"repeated":                 func(p *Plan) { p.Seams[1].ID = "SEAM-01" },
		"depends on itself":        func(p *Plan) { p.Criteria[0].DependsOn = []string{"AC-03"} },
		"plain file name":          func(p *Plan) { p.Contracts = []File{{"../../x", "y"}} },
		"summary is empty":         func(p *Plan) { p.Summary = " " },
		"NOTE-01 needs one answer": func(p *Plan) { p.Notes = nil },
		"NOTE-02 is not a note":    func(p *Plan) { p.Notes[0].Note = "NOTE-02" },
		"NOTE-01 has no reason":    func(p *Plan) { p.Notes[0].Reason = "" },
		"SEAM-02 is new":           func(p *Plan) { p.Seams[1].New = true },
		"lacks one of the two":     func(p *Plan) { p.Designs = []Design{{"SEAM-02", "a", "", "a"}} },
		"no address":               func(p *Plan) { p.Research = "I remember it." },
		"cites x.example":          func(p *Plan) { p.Research = "a https://go.dev/doc b https://x.example/y" },
		"one exact host":           func(p *Plan) { p.Lookups = lookup("*.example") },
		"was refused":              func(p *Plan) { p.Lookups = lookup("blog.example") },
		"already allowed":          func(p *Plan) { p.Lookups = lookup("go.dev") },
		`the chore "x" points`:     func(p *Plan) { p.Upkeep = []Upkeep{{"chore", "x", ""}} },
	} {
		p := thePlan()
		change(&p)
		if got := strings.Join(p.Problems(given()), "\n"); !strings.Contains(got, want) {
			t.Errorf("want %q, got %q", want, got)
		}
	}
}

func lookup(host string) []Lookup { return []Lookup{{"How?", []Site{{host, "x"}}}} }

func TestAskingForSitesIsNotAPlanYet(t *testing.T) {
	if p := (Plan{Lookups: lookup("docs.example")}).Problems(given()); len(p) > 0 {
		t.Error(p)
	}
}

func TestWhatIsNewIsCompared(t *testing.T) {
	p := thePlan()
	p.Seams[1].New = true
	p.Designs = []Design{{"SEAM-02", "a", "b", "a, because"}}
	p.Research = "It does (https://go.dev/ref/spec)."
	if got := p.Problems(given()); len(got) > 0 {
		t.Error(got)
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
		"undo": func(p *Plan) { p.HardToUndo = []string{"x"} },
		"mcp":  func(p *Plan) { p.MCPs = []string{"db"} },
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

func TestRefusedNotesShowTheMaintainersWords(t *testing.T) {
	p := thePlan()
	p.Notes[0] = Answer{"NOTE-01", false, "It breaks AC-01.", "something else"}
	p.Quote(given().Notes)
	want := "Keep it. Reason: It breaks AC-01."
	if got := p.RefusedNotes(); len(got) != 1 || !strings.Contains(got[0], want) {
		t.Error(got)
	}
	if text := p.Files("x", "d", 1)["d/plan.md"]; !strings.Contains(text, "NOTE-01 (refused): Keep it. Answer: It breaks AC-01.") {
		t.Error(text)
	}
}
