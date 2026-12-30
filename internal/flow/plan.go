package flow

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/lbcosta/tuskfish/internal/agent"
	"github.com/lbcosta/tuskfish/internal/plan"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

// Run takes an approved feature as far as it can go.
func (f *Flow) Run(ctx context.Context) error {
	// Work without a spec has an empty plan, which the later steps read. Its
	// hashes are both empty, so the check of the approval passes.
	if !f.Feature.HasSpec() && f.Feature.Plan == nil {
		f.Feature.Plan = &plan.Plan{}
	}
	if err := f.adopt(ctx); err != nil {
		return err
	}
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
	if err := f.pauseStart(ctx); err != nil {
		return err
	}
	for {
		err := f.steps(ctx)
		if !errors.Is(err, errAgain) {
			f.tellReady() // when nothing paused after the task, it is not lost
			return err
		}
	}
}

// errAgain means that a step sent the work back to an earlier one.
var errAgain = errors.New("an earlier step must run again")

// steps runs what is missing. Each step does nothing when its result is
// already there, so a run can stop anywhere and start again.
func (f *Flow) steps(ctx context.Context) error {
	for _, step := range f.route() {
		if err := step(ctx); err != nil {
			return err
		}
	}
	return nil
}

// route lists the steps of this kind of work, in order.
func (f *Flow) route() []func(context.Context) error {
	if !f.Feature.HasSpec() {
		return []func(context.Context) error{f.clean, f.update, f.modules, f.build, f.update, f.modules, f.verify, f.ship}
	}
	return []func(context.Context) error{
		f.takeNotes, f.clean, f.planStep, f.waitPlan, f.dropNotes, f.update, f.modules, f.acceptance, f.analyze, f.build, f.size, f.update, f.modules, f.verify, f.ship,
	}
}

// planStep writes the plan and the tasks, unless they exist for this spec.
func (f *Flow) planStep(ctx context.Context) error {
	if f.Feature.PlanSpec == f.Feature.ApprovedSpec {
		return nil
	}
	if err := f.waitSites(); err != nil {
		return err
	}
	p, err := f.askPlan(ctx)
	if err != nil {
		return err
	}
	if len(p.Lookups) > 0 {
		f.Feature.Lookups = p.Lookups
		return or(f.Feature.Save(), f.waitSites())
	}
	if err := f.savePlan(ctx, p); err != nil {
		return err
	}
	return f.pausePlan(ctx)
}

func (f *Flow) askPlan(ctx context.Context) (plan.Plan, error) {
	dir, remove, err := f.copy(ctx, func(name string) bool {
		return f.code("spec.md", "diagrams.md", notesName)(name) || strings.HasPrefix(name, "docs/")
	})
	if err != nil {
		return plan.Plan{}, err
	}
	defer remove()
	given, err := f.given()
	if err != nil {
		return plan.Plan{}, err
	}
	base, err := f.planRequest(dir, given)
	if err != nil {
		return plan.Plan{}, err
	}
	var problems []string
	limit := f.Config.Goldfish.MaxRounds
	for n := 1; n <= limit; n++ {
		var p plan.Plan
		p, problems, err = f.planRound(ctx, given, dir, base+refused(problems))
		if err != nil || len(problems) == 0 {
			return p, err
		}
		if err := f.pauseRefused(ctx, "Planner", n, limit, problems); err != nil {
			return plan.Plan{}, err
		}
	}
	return plan.Plan{}, f.stop("run", "The plan did not pass the check in %d rounds:\n- %s", limit, strings.Join(problems, "\n- "))
}

func (f *Flow) given() (plan.Given, error) {
	s, _, err := f.spec()
	if err != nil {
		return plan.Given{}, err
	}
	notes, err := f.toAnswer()
	if err != nil {
		return plan.Given{}, err
	}
	_, allowed, err := f.sitesList()
	return plan.Given{Spec: s, Notes: notes, Sites: allowed, Refused: f.Feature.NoSites}, err
}

func (f *Flow) planRequest(dir string, given plan.Given) (string, error) {
	text, err := rules(dir)
	if err != nil {
		return "", err
	}
	text += "\nWrite the plan for the approved spec in " + f.Feature.Spec() + "."
	if len(given.Notes) > 0 {
		text += "\n\nTechnical notes of the maintainer. Answer each one in `notes`:"
		for _, n := range given.Notes {
			text += "\n- " + n.ID + ": " + n.Text
		}
	}
	text += f.researchRequest(given.Sites)
	if old := f.Feature.Plan; old != nil {
		b, err := json.Marshal(old)
		if err != nil {
			return "", err
		}
		text += "\n\nThis replaces an earlier plan. Keep what still holds:\n" + string(b)
	}
	if f.Feature.PlanFeedback != "" {
		text += "\n\nThe earlier plan was refused. Reasons:\n" + f.Feature.PlanFeedback
	}
	return text, nil
}

func refused(problems []string) string {
	if len(problems) == 0 {
		return ""
	}
	return "\n\nA script refused your previous answer. Fix it:\n- " + strings.Join(problems, "\n- ")
}

func (f *Flow) planRound(ctx context.Context, given plan.Given, dir, request string) (plan.Plan, []string, error) {
	f.say("The Planner is working...")
	session := f.session("planner", "plan", dir, request)
	session.ReadOnly, session.Tools = []string{"."}, []string{"Read", "Glob", "Grep"}
	if len(given.Sites) > 0 {
		session.Tools, session.Sites = append(session.Tools, "WebFetch"), given.Sites
	}
	p, _, err := agent.Ask[plan.Plan](ctx, f.Agents, session)
	if err != nil {
		return p, nil, err
	}
	p.Quote(given.Notes)
	p.WideChange = strings.TrimSpace(p.WideChange)
	problems := p.Problems(given)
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
	f.Feature.PlanSpec, f.Feature.ApprovedPlan, f.Feature.PlanFeedback, f.Feature.Lookups = f.Feature.ApprovedSpec, "", "", nil
	f.Feature.Red, f.Feature.Done, f.Feature.Disputes = "", nil, nil
	f.declare("planner", "", p.ExistingDefects, p.LeftOut)
	f.redoAnalysis()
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
	if wide := f.Feature.Plan.WideChange; wide != "" {
		return f.stop("approve", "This feature needs a change across the whole code first, in a pull request of its own:\n%s\n%s", wide, wideHelp)
	}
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

const wideHelp = "tuskfish cannot make that pull request yet. Make it, merge it, and start this feature again from the new main. If you do not want it, say in the next command what the plan must do instead."

func (f *Flow) approvePlan(ctx context.Context) error {
	if f.Feature.Plan == nil || f.Feature.PlanSpec != f.Feature.ApprovedSpec {
		return f.stop("run", "The spec is already approved, and the plan does not exist yet.")
	}
	hash, err := f.planHash()
	if err != nil {
		return err
	}
	if wide := f.Feature.Plan.WideChange; wide != "" {
		f.show("The plan cannot go on. It needs this change first:\n%s\n%s\n", wide, wideHelp)
		return f.refusePlan(hash)
	}
	reasons := f.Feature.Plan.NeedsApproval(f.Config.MCP.Allowed)
	if len(reasons) == 0 || hash == f.Feature.ApprovedPlan {
		return f.approveRest(ctx)
	}
	f.show("Plan of feature %s\n\n%s\n\nIt needs you because:\n%s", f.Feature.ID, f.Feature.Plan.Summary, bullets(reasons))
	f.sayRefusedNotes()
	f.say("The summary may leave something out. The full plan:\n%s\n", f.path(f.Feature.Folder()+"/plan.md"))
	yes, err := f.Ask.Sure("Do you approve the plan?")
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
