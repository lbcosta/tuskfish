package flow

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/lbcosta/tuskfish/internal/ask"
	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/plan"
)

// pause is the step by step mode: it shows what was just done and what comes
// next, and waits for the maintainer. Without the mode it does nothing. files
// are where the result can be read.
func (f *Flow) pause(ctx context.Context, done, next string, files ...string) error {
	if !f.Step {
		return nil
	}
	f.say("\n=== %s", strings.TrimSpace(done))
	for _, name := range files {
		f.say("See: %s", f.path(name))
	}
	f.say("Next: %s", next)
	question := f.Ask.Yes
	if next == publishes {
		question = f.Ask.Sure // what goes to GitHub may be public, and stays there
	}
	yes, err := f.goOn(ctx, question)
	if err != nil && !errors.Is(err, ask.ErrClosed) {
		return err
	}
	if yes {
		return nil
	}
	return Stop{Reason: "You stopped here. What is finished stays finished.", Next: f.command("run"), ByHand: true}
}

// goOn asks, but does not hold a run that was interrupted.
func (f *Flow) goOn(ctx context.Context, question func(string) (bool, error)) (bool, error) {
	type answer struct {
		yes bool
		err error
	}
	got := make(chan answer, 1)
	go func() {
		yes, err := question("Go on?")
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

// change is how the maintainer reads the last commit.
func (f *Flow) change() string {
	return "\nTo read the change: git -C " + f.Feature.Tree + " show " + f.Feature.Head[:min(7, len(f.Feature.Head))]
}

// next says what a run does from here.
func (f *Flow) next(seam string) string {
	s := f.Feature.State
	task := f.nextTask(seam)
	switch {
	case s.PlanSpec != s.ApprovedSpec:
		return "the Planner (Claude) reads the spec and the code and writes the plan. A script cuts it into tasks."
	case s.Red == "":
		return "the Tester (Claude) writes the acceptance tests. They must fail now, because the code does not exist yet."
	case !s.AnalysisOK:
		return "Gemini, which saw none of the work, checks whether the spec, the plan, the tasks and the tests agree."
	case task != nil:
		return "the Builder (Claude) writes the code of " + taskName(*task) + ". Scripts run the tests after each attempt."
	case s.Verified != s.Head:
		return "Verify, from the cheapest check to the most expensive. First, " + f.stages()[0].what
	}
	return publishes
}

const publishes = "the branch goes to GitHub with the agents' account, and the pull request opens."

func taskName(t plan.Task) string {
	if len(t.Covers) == 0 {
		return t.ID
	}
	return fmt.Sprintf("%s (%s)", t.ID, strings.Join(t.Covers, ", "))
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
	if f.waitPlan(ctx) != nil {
		return nil
	}
	folder := f.Feature.Folder()
	done := fmt.Sprintf("The plan is ready, with %d task(s), and nothing in it needs your approval.\n%s", len(f.Feature.Tasks), f.Feature.Plan.Summary)
	return f.pause(ctx, done, f.next(""), folder+"/plan.md", folder+"/tasks.md")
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
	return f.pause(ctx, fmt.Sprintf("A script refused attempt %d of %d of the %s:\n%s", attempt, limit, who, bullets(problems)),
		next+" If you stop here, this step starts again later.")
}

func (f *Flow) pauseTask(ctx context.Context, t plan.Task, skipped bool) error {
	done := taskName(t) + " is ready, with its tests passing." + f.change()
	if skipped {
		done = taskName(t) + " needed no work: the code of an earlier task already passes its tests."
	}
	return f.pause(ctx, done, f.next(t.Seam))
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
