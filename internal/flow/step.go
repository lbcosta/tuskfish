package flow

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/lbcosta/tuskfish/internal/ask"
	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/screen"
)

// pause is the step by step mode: it shows what was just done and what comes
// next, and waits for the maintainer. Without the mode it does nothing. files
// are where the result can be read.
func (f *Flow) pause(ctx context.Context, done, next string, files ...string) error {
	if !f.Step {
		return nil
	}
	f.tellReady()
	f.show("\n=== %s", strings.TrimSpace(done))
	for _, name := range files {
		f.say("%s", f.path(name)) // alone in its line: a link cut in two does not open
	}
	f.show("\nNext: %s", next)
	return f.wait(ctx, "")
}

// tellReady shows the tasks that needed no work since the last pause.
func (f *Flow) tellReady() {
	for _, line := range f.ready {
		f.say("\n%s", line)
	}
	f.ready = nil
}

// wait asks whether to go on, after a screen of the step by step mode.
func (f *Flow) wait(ctx context.Context, indent string) error {
	yes, err := f.goOn(ctx, indent+f.style().Yellow("Go on?"))
	if err != nil && !errors.Is(err, ask.ErrClosed) {
		return err
	}
	if yes {
		return nil
	}
	return Stop{Reason: "You stopped here. What is finished stays finished.", Next: f.command("run"), ByHand: true}
}

// goOn asks, but does not hold a run that was interrupted.
func (f *Flow) goOn(ctx context.Context, question string) (bool, error) {
	type answer struct {
		yes bool
		err error
	}
	got := make(chan answer, 1)
	go func() {
		yes, err := f.Ask.Yes(question)
		got <- answer{yes, err}
	}()
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case a := <-got:
		return a.yes, a.err
	}
}

// command is how the maintainer goes on, in the mode they are in.
func (f *Flow) command(name string) string {
	if f.Step && (name == "run" || name == "approve") {
		name += " -step"
	}
	return "tuskfish " + name + " " + f.Feature.ID
}

// next says what a run does from here.
func (f *Flow) next(seam string) string {
	s := f.Feature.State
	task := f.nextTask(seam)
	switch {
	case s.PlanSpec != s.ApprovedSpec:
		return "the Planner reads the spec and the code and writes the plan. A script cuts it into tasks."
	case s.Red == "":
		return "the Tester writes the acceptance tests. They must fail now, because the code does not exist yet."
	case !s.AnalysisOK:
		return "the Plan Reviewer, which saw none of the work, checks whether the spec, the plan, the tasks and the tests agree."
	case task != nil:
		return "the Builder writes the code of " + task.ID + " (" + f.taskSubject(*task) + "). Scripts run the tests after each attempt."
	case s.Verified != s.Head:
		return "Verify, from the cheapest check to the most expensive. First, " + f.stages()[0].what
	}
	return "the branch goes to GitHub with the agents' account, and the pull request opens."
}

// pauseStart comes before anything runs, unless there is nothing to run or the
// feature waits for an approval.
func (f *Flow) pauseStart(ctx context.Context) error {
	s := f.Feature.State
	planned := s.PlanSpec == s.ApprovedSpec
	switch {
	case s.Shipped != "" && s.Shipped == s.Head,
		s.Analysis != nil && !s.AnalysisOK,
		planned && f.waitPlan(ctx) != nil,
		!planned && f.waitSites() != nil:
		return nil
	}
	return f.pause(ctx, "Feature "+f.Feature.ID+", one step at a time.", f.next(""))
}

// pausePlan leaves a plan that needs approval to the stop that asks for it.
func (f *Flow) pausePlan(ctx context.Context) error {
	if !f.Step || f.waitPlan(ctx) != nil {
		return nil
	}
	f.tellReady()
	f.showPlan()
	return f.wait(ctx, "")
}

// showPlan is the screen of the step by step mode for a plan: the result, what
// the plan does, its tasks, where to read it and what comes next.
func (f *Flow) showPlan() {
	style, folder := f.style(), f.Feature.Folder()
	f.say("\n%s", style.Green(fmt.Sprintf("✓ The plan is ready: %s. Nothing needs your approval.", count(len(f.Feature.Tasks), "task", "tasks"))))
	f.say("\n%s", style.Bold("What the plan does"))
	for line := range strings.SplitSeq(f.Feature.Plan.Summary, "\n") {
		if line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- ")); line != "" {
			f.say("%s", screen.Wrap("  - "+line, "    ", style.Width))
		}
	}
	f.say("\n%s", style.Bold("Tasks"))
	for _, t := range f.Feature.Tasks {
		line := "  " + t.ID + "  " + f.taskSubject(t)
		if len(t.Covers) > 0 {
			line += "   " + strings.Join(t.Covers, ", ")
		}
		f.say("%s", screen.Wrap(line, "        ", style.Width))
	}
	f.say("\n%s", style.Bold("Read it"))
	f.say("%s", screen.Beside("  Plan:   ", f.path(folder+"/plan.md"), style.Width))
	f.say("%s", screen.Beside("  Tasks:  ", f.path(folder+"/tasks.md"), style.Width))
	f.say("\n%s", screen.Wrap(style.Bold("Next")+"   "+f.next(""), "       ", style.Width))
}

// pauseRefused shows why the scripts refused the work of an agent.
func (f *Flow) pauseRefused(ctx context.Context, who string, attempt, limit int, problems []string) error {
	if len(problems) == 0 {
		return nil
	}
	next := "the " + who + " receives this list and tries again."
	if attempt >= limit {
		next = "that was the last attempt of this session."
	}
	style := f.style()
	head := style.Red(fmt.Sprintf("A script refused attempt %d of %d of the %s:", attempt, limit, who))
	return f.pause(ctx, head+"\n"+wrapped(bullets(problems), style.Width), next+" If you stop here, this step starts again later.")
}

// wrapped breaks each line of a text between words, keeping its indent.
func wrapped(text string, width int) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		indent := line[:len(line)-len(strings.TrimLeft(line, " "))]
		lines[i] = screen.Wrap(line, indent+"  ", width)
	}
	return strings.Join(lines, "\n")
}

// pauseStage shows the result of a check that passed. left are the checks that
// come after it.
func (f *Flow) pauseStage(ctx context.Context, left []stage) error {
	r := f.Feature.Stages[len(f.Feature.Stages)-1]
	done := "Verify, " + r.Name + ": " + r.Result + "."
	if r.Result == feature.Skipped {
		done = "Verify, " + r.Name + " did not run: " + r.Why + "."
	}
	if len(r.Notes) > 0 {
		done += "\n" + bullets(r.Notes)
	}
	for _, s := range left {
		if s.what != "" {
			return f.pause(ctx, done, s.what+" If you stop here, Verify starts again from its first check.")
		}
	}
	return f.pause(ctx, done+"\nVerify is finished.", f.next(""))
}
