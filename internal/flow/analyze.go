package flow

import (
	"context"
	"fmt"
	"strings"

	"github.com/lbcosta/tuskfish/internal/agent"
)

type analysis struct {
	Blockers []analysisGap `json:"blockers"`
	Notes    []note        `json:"notes"`
}

type analysisGap struct {
	Where      string `json:"where" enum:"plan,tests,spec" doc:"The document that must change."`
	Criterion  string `json:"criterion" doc:"ID, such as AC-01"`
	Problem    string `json:"problem"`
	Suggestion string `json:"suggestion"`
}

func (g analysisGap) String() string {
	return fmt.Sprintf("[%s] %s: %s Suggestion: %s", g.Where, g.Criterion, g.Problem, g.Suggestion)
}

func (f *Flow) redoAnalysis() { f.Feature.Analysis, f.Feature.AnalysisOK = nil, false }

// analyze asks a reader that saw none of the work whether the documents agree
// and whether each test proves its criterion.
func (f *Flow) analyze(ctx context.Context) error {
	if f.Feature.AnalysisOK {
		return nil
	}
	if f.Feature.Analysis != nil {
		return f.analysisStop()
	}
	dir, remove, err := f.copy(ctx, f.goldfishSees("spec.md", "diagrams.md", "plan.md", "tasks.md", "data-model.md", "contracts", "red"))
	if err != nil {
		return err
	}
	defer remove()
	f.say("The Plan Reviewer is checking the spec, the plan, the tasks and the tests...")
	request := fmt.Sprintf("Analyze feature %s, in %s. Its acceptance tests are the functions whose names start with TestF%s. How each one fails today is in %s/red/.\n\nThe Tester had these rules.\n%s\n\n%s",
		f.Feature.ID, f.Feature.Folder(), f.Feature.ID, f.Feature.Folder(), prompt("tests.md"), prompt("blocking.md")+"\n\n"+prompt("notes.md")+"\n\nA criterion marked kept in the spec is behavior the application already has: its test passes from the start, has no log in red/, and that is right.")
	got, _, err := agent.Ask[analysis](ctx, f.Agents, f.session("plan-reviewer", "plan-reviewer", dir, request))
	if err != nil {
		return err
	}
	return f.analyzed(ctx, dir, got)
}

func (f *Flow) analyzed(ctx context.Context, dir string, got analysis) error {
	r := sorted(dir, got.Notes)
	r.Hash = f.Feature.Red
	byPlace := map[string][]string{}
	for _, b := range got.Blockers {
		r.Blockers = append(r.Blockers, b.String())
		byPlace[b.Where] = append(byPlace[b.Where], b.String())
	}
	f.Feature.AnalysisRounds++
	if err := f.Feature.Record("analysis", r); err != nil {
		return err
	}
	f.Feature.Analysis, f.Feature.AnalysisOK = &r, len(r.Blockers) == 0
	if f.Feature.AnalysisOK {
		if err := f.Feature.Save(); err != nil {
			return err
		}
		return f.pause(ctx, "The Plan Reviewer found nothing that blocks the work. Its notes:\n"+bullets(r.Notes()), f.next(""))
	}
	if len(byPlace["spec"]) > 0 || f.Feature.AnalysisRounds >= f.Config.Goldfish.MaxRounds {
		if err := f.Feature.Save(); err != nil {
			return err
		}
		return f.analysisStop()
	}
	f.say("The Plan Reviewer found %d problem(s). Back to whoever wrote it:\n%s", len(r.Blockers), bullets(r.Blockers))
	if err := f.sendBack(byPlace["plan"], byPlace["tests"]); err != nil {
		return err
	}
	return or(f.pause(ctx, "The work goes back because of the list above.", f.next("")), errAgain)
}

// sendBack hands the problems to the agents that wrote each document. A new
// plan also brings new tests.
func (f *Flow) sendBack(plan, tests []string) error {
	if len(tests) > 0 {
		f.Feature.TestFeedback, f.Feature.Red = bullets(tests), ""
	}
	if len(plan) > 0 {
		f.Feature.PlanFeedback, f.Feature.PlanSpec = bullets(plan), ""
	}
	f.redoAnalysis()
	return f.Feature.Save()
}

func (f *Flow) analysisStop() error {
	return f.stop("approve", "The Plan Reviewer still sees problems:\n- %s\nIf the spec is wrong, change it with: tuskfish chat %s", strings.Join(f.Feature.Analysis.Blockers, "\n- "), f.Feature.ID)
}

// approveAnalysis lets the maintainer overrule the reader or side with it.
func (f *Flow) approveAnalysis() error {
	r := f.Feature.Analysis
	f.say("What the Plan Reviewer still reports on feature %s:\n%s", f.Feature.ID, bullets(r.Blockers))
	yes, err := f.Ask.Sure("Go on to the code anyway?")
	if err != nil {
		return err
	}
	if err := f.Feature.Record("approval", map[string]any{"what": "analysis", "accepted": yes, "blockers": len(r.Blockers)}); err != nil {
		return err
	}
	if yes {
		f.Feature.AnalysisOK = true
		return f.Feature.Save()
	}
	why, err := f.Ask.Paragraph("What needs to change?")
	if err != nil {
		return err
	}
	f.Feature.AnalysisRounds = 0
	var plan, tests []string
	for _, b := range r.Blockers {
		if strings.HasPrefix(b, "[plan]") {
			plan = append(plan, b)
		} else {
			tests = append(tests, b)
		}
	}
	note := "The maintainer says: " + why
	if len(plan) > 0 {
		plan = append(plan, note)
	}
	if len(tests) > 0 {
		tests = append(tests, note)
	}
	return f.sendBack(plan, tests)
}
