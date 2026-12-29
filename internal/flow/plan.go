package flow

import (
	"context"
	"encoding/json"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/lbcosta/tuskfish/internal/agent"
	"github.com/lbcosta/tuskfish/internal/plan"
	"github.com/lbcosta/tuskfish/internal/spec"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

// Run takes an approved feature as far as it can go.
func (f *Flow) Run(ctx context.Context) error {
	if err := f.intact(ctx); err != nil {
		return err
	}
	_, hash, err := f.spec()
	if err != nil {
		return err
	}
	if hash != f.Feature.ApprovedSpec {
		return f.stop("check", "The spec is not approved, or it changed after the approval.")
	}
	for _, step := range []func(context.Context) error{f.clean, f.planStep, f.waitPlan} {
		if err := step(ctx); err != nil {
			return err
		}
	}
	f.say("The plan and %d tasks are ready.", len(f.Feature.Tasks))
	return nil
}

// planStep writes the plan and the tasks, unless they exist for this spec.
func (f *Flow) planStep(ctx context.Context) error {
	if f.Feature.PlanSpec == f.Feature.ApprovedSpec {
		return nil
	}
	p, err := f.askPlan(ctx)
	if err != nil {
		return err
	}
	return f.savePlan(ctx, p)
}

func (f *Flow) askPlan(ctx context.Context) (plan.Plan, error) {
	dir, remove, err := f.copy(ctx, func(name string) bool {
		return f.code("spec.md", "diagrams.md")(name) || strings.HasPrefix(name, "docs/")
	})
	if err != nil {
		return plan.Plan{}, err
	}
	defer remove()
	s, _, err := f.spec()
	if err != nil {
		return plan.Plan{}, err
	}
	base, err := f.planRequest(dir)
	if err != nil {
		return plan.Plan{}, err
	}
	var problems []string
	for range f.Config.Goldfish.MaxRounds {
		var p plan.Plan
		p, problems, err = f.planRound(ctx, s, dir, base+refused(problems))
		if err != nil || len(problems) == 0 {
			return p, err
		}
	}
	return plan.Plan{}, f.stop("run", "The plan did not pass the check in %d rounds:\n- %s", f.Config.Goldfish.MaxRounds, strings.Join(problems, "\n- "))
}

func (f *Flow) planRequest(dir string) (string, error) {
	text, err := rules(dir)
	if err != nil {
		return "", err
	}
	text += "\nWrite the plan for the approved spec in " + f.Feature.Spec() + "."
	if old := f.Feature.Plan; old != nil {
		b, err := json.Marshal(old)
		if err != nil {
			return "", err
		}
		text += "\n\nThis replaces an earlier plan. Keep what still holds:\n" + string(b)
	}
	if f.Feature.PlanFeedback != "" {
		text += "\n\nThe maintainer refused the earlier plan and said:\n" + f.Feature.PlanFeedback
	}
	return text, nil
}

func refused(problems []string) string {
	if len(problems) == 0 {
		return ""
	}
	return "\n\nA script refused your previous answer. Fix it:\n- " + strings.Join(problems, "\n- ")
}

func (f *Flow) planRound(ctx context.Context, s spec.Spec, dir, request string) (plan.Plan, []string, error) {
	f.say("The Planner is working...")
	session := f.session("planner", "plan", dir, request)
	session.ReadOnly, session.Tools = []string{"."}, []string{"Read", "Glob", "Grep", "WebSearch"}
	p, _, err := agent.Ask[plan.Plan](ctx, f.Agents, session)
	if err != nil {
		return p, nil, err
	}
	problems := p.Problems(s)
	return p, problems, f.Feature.Record("plan-check", map[string]any{"problems": problems})
}

func (f *Flow) savePlan(ctx context.Context, p plan.Plan) error {
	// The files of an earlier plan go first, so none of them outlives it.
	old := f.Feature.PlanFiles
	for _, name := range old {
		if err := workspace.Remove(f.Feature.Tree, name); err != nil {
			return err
		}
	}
	adr, err := f.nextADR()
	if err != nil {
		return err
	}
	tasks := p.Tasks(f.Config.Tasks.MaxCriteria)
	files := p.Files(f.Feature.Name(), f.Feature.Folder(), adr)
	names := slices.Sorted(maps.Keys(files))
	tasksFile := f.Feature.Folder() + "/tasks.md"
	files[tasksFile] = plan.RenderTasks(tasks)
	for name, text := range files {
		if err := workspace.Write(f.Feature.Tree, name, text); err != nil {
			return err
		}
	}
	all := slices.Compact(slices.Sorted(slices.Values(slices.Concat(old, names, []string{tasksFile}))))
	if err := f.commit(ctx, "docs: add the plan and tasks of feature "+f.Feature.ID, all...); err != nil {
		return err
	}
	// The tasks stay out of the approval: Verify adds tasks along the way.
	f.Feature.Plan, f.Feature.Tasks, f.Feature.PlanFiles = &p, tasks, names
	f.Feature.PlanSpec, f.Feature.ApprovedPlan, f.Feature.PlanFeedback = f.Feature.ApprovedSpec, "", ""
	return f.Feature.Save()
}

var adrNumber = regexp.MustCompile(`^(\d{4})-`)

func (f *Flow) nextADR() (int, error) {
	files, err := workspace.List(f.Feature.Tree, "docs/adr")
	highest := 0
	for _, name := range files {
		if m := adrNumber.FindStringSubmatch(filepath.Base(name)); m != nil {
			n, _ := strconv.Atoi(m[1]) // four digits always fit
			highest = max(highest, n)
		}
	}
	return highest + 1, err
}

func (f *Flow) planHash() (string, error) {
	return workspace.Hash(f.Feature.Tree, f.Feature.PlanFiles)
}

// waitPlan stops when the plan has something only the maintainer can accept.
func (f *Flow) waitPlan(context.Context) error {
	reasons := f.Feature.Plan.NeedsApproval(f.Config.MCP.Allowed)
	if len(reasons) == 0 {
		return nil
	}
	hash, err := f.planHash()
	if err != nil {
		return err
	}
	if hash == f.Feature.ApprovedPlan {
		return nil
	}
	return f.stop("approve", "The plan needs your approval, because:\n- %s", strings.Join(reasons, "\n- "))
}

func (f *Flow) approvePlan() error {
	if f.Feature.Plan == nil || f.Feature.PlanSpec != f.Feature.ApprovedSpec {
		return f.stop("run", "The spec is already approved, and the plan does not exist yet.")
	}
	reasons := f.Feature.Plan.NeedsApproval(f.Config.MCP.Allowed)
	hash, err := f.planHash()
	if err != nil {
		return err
	}
	if len(reasons) == 0 || hash == f.Feature.ApprovedPlan {
		return f.stop("run", "Nothing waits for your approval.")
	}
	f.say("Plan of feature %s\n\n%s\n\nIt needs you because:\n%s", f.Feature.ID, f.Feature.Plan.Summary, bullets(reasons))
	f.say("The summary may leave something out. The full plan:\n%s\n", f.path(f.Feature.Folder()+"/plan.md"))
	yes, err := f.Ask.Yes("Do you approve the plan?")
	if err != nil {
		return err
	}
	if !yes {
		return f.refusePlan(hash)
	}
	f.Feature.ApprovedPlan = hash
	if err := f.Feature.Record("approval", map[string]any{"what": "plan", "hash": hash, "reasons": reasons}); err != nil {
		return err
	}
	return f.Feature.Save()
}

// refusePlan sends the maintainer's reason to the next plan.
func (f *Flow) refusePlan(hash string) error {
	why, err := f.Ask.Paragraph("What needs to change in the plan?")
	if err != nil {
		return err
	}
	f.Feature.PlanFeedback, f.Feature.PlanSpec = why, ""
	if err := f.Feature.Record("refusal", map[string]any{"what": "plan", "hash": hash}); err != nil {
		return err
	}
	if err := f.Feature.Save(); err != nil {
		return err
	}
	return f.stop("run", "Plan refused. The next plan will follow what you wrote.")
}
