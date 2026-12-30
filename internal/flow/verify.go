package flow

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/lbcosta/tuskfish/internal/checks"
	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/plan"
	"github.com/lbcosta/tuskfish/internal/spec"
)

// update brings main into the feature, because the pull request is judged on
// top of the current main.
func (f *Flow) update(ctx context.Context) error {
	repo := f.Feature.Repo()
	if _, err := repo.Git(ctx, "fetch", "--quiet", "origin", "main"); err != nil {
		return fmt.Errorf("could not fetch main: %w", err)
	}
	main, err := repo.Git(ctx, "rev-parse", "FETCH_HEAD")
	if err != nil {
		return err
	}
	if main == f.Feature.Base {
		return nil
	}
	head, err := repo.Merge(ctx, main, "chore: bring main into feature "+f.Feature.ID)
	if err != nil {
		return f.stop("run", "main changed the same lines as this feature. Merge them by hand, in the folder %s:\n  git merge %s\nAfter you solve the conflict and commit, tuskfish checks everything again.", f.Feature.Tree, main)
	}
	f.Feature.Base, f.Feature.Head = main, head
	return f.Feature.Save()
}

// adopt accepts what tuskfish did not do and asked the maintainer to: bringing
// main into the branch. Verify judges the result.
func (f *Flow) adopt(ctx context.Context) error {
	repo := f.Feature.Repo()
	parents, err := repo.Git(ctx, "rev-list", "--parents", "--max-count=1", "HEAD")
	if err != nil {
		return err
	}
	p := strings.Fields(parents)
	var base string
	switch {
	case p[0] == f.Feature.Head:
	case len(p) == 3 && p[1] == f.Feature.Head && f.inMain(ctx, p[2]):
		base = p[2]
	// A branch without a commit of its own only moves forward in a merge.
	case f.Feature.Head == f.Feature.Base && f.inMain(ctx, p[0]) && f.isAncestor(ctx, f.Feature.Head, p[0]):
		base = p[0]
	}
	if base == "" {
		return nil // nothing new, or not main: intact will refuse it
	}
	f.Feature.Base, f.Feature.Head = base, p[0]
	return f.Feature.Save()
}

func (f *Flow) inMain(ctx context.Context, commit string) bool {
	return f.isAncestor(ctx, commit, "refs/remotes/origin/main")
}

func (f *Flow) isAncestor(ctx context.Context, commit, of string) bool {
	_, err := f.Feature.Repo().Git(ctx, "merge-base", "--is-ancestor", commit, of)
	return err == nil
}

// failure is what sends the work back to the Builder.
type failure struct {
	goal   string
	covers []string
	files  map[string]string // tests that show the problem
	red    string            // how those tests fail
}

type stage struct {
	name string
	what string // for the step by step mode, which does not pause at a check without it
	run  func(context.Context, *inspection) (*failure, error)
}

// stages lists the steps of Verify for this kind of work. The ones that do not
// run stay in the list, with the reason, so the pull request shows them.
func (f *Flow) stages() []stage {
	all := []stage{
		{"tests", "a script runs every test of the project, not only the new ones.", f.allTests},
		{"static", "a script looks for common mistakes in the code (golangci-lint).", f.static},
		{"dependencies", "a script looks for known vulnerabilities in the packages.", f.dependencies},
		{"security", "a script looks for insecure code (Semgrep).", f.security},
		{"mutation", "", skip("comes in the 2nd delivery of tuskfish")},
		{convergenceStage, "the Code Reviewer compares the code with the spec, without having seen the work.", f.converge},
		{standardsStage, "the Standards Reviewer reads the change against the project's standards. It only leaves notes for the pull request.", f.standards},
		{"security review", "", skip("does not exist yet in this version of tuskfish")},
		{"measurement", "a script lists the criteria that a test cannot prove, such as response time.", f.measured},
	}
	if f.Feature.HasSpec() {
		return all
	}
	// The first four only need the code.
	for i := 4; i < len(all); i++ {
		all[i].what, all[i].run = "", skip("the change has no spec")
	}
	return all
}

// inspection is one run of Verify.
type inspection struct {
	spec      spec.Spec
	dir, base string // copies of the feature and of main
	notes     []string
	skipped   string // why the stage did not run
}

// verify runs from the cheapest check to the most expensive. The first stage
// that fails sends the work back, and the next ones do not start.
func (f *Flow) verify(ctx context.Context) error {
	if f.Feature.Verified == f.Feature.Head {
		return nil
	}
	in, clean, err := f.inspect(ctx)
	if err != nil {
		return err
	}
	defer clean()
	f.Feature.Stages = nil
	stages := f.stages()
	last := len(stages) - 1
	for i, s := range stages {
		if err := f.stage(ctx, s, in); err != nil {
			return err
		}
		if i == last || s.what == "" {
			continue
		}
		if err := f.pauseStage(ctx, stages[i+1:]); err != nil {
			return err
		}
	}
	f.Feature.Verified, f.Feature.VerifyLoops = f.Feature.Head, 0
	if err := f.Feature.Save(); err != nil {
		return err
	}
	if err := f.notesAtTheEnd(ctx); err != nil {
		return err
	}
	return f.pauseStage(ctx, nil)
}

func (f *Flow) inspect(ctx context.Context) (*inspection, func(), error) {
	s, _, err := f.spec()
	if err != nil {
		return nil, nil, err
	}
	all := func(string) bool { return true }
	dir, remove, err := f.export(ctx, "HEAD", all)
	if err != nil {
		return nil, nil, err
	}
	base, removeBase, err := f.export(ctx, f.Feature.Base, all)
	if err != nil {
		remove()
		return nil, nil, err
	}
	return &inspection{spec: s, dir: dir, base: base}, func() { remove(); removeBase() }, nil
}

func (f *Flow) stage(ctx context.Context, s stage, in *inspection) error {
	if s.what != "" { // the others do not exist yet: the pull request says so
		f.say("Verify, %s...", s.name)
	}
	in.notes, in.skipped = nil, ""
	start := time.Now()
	bad, err := s.run(ctx, in)
	if err != nil {
		return err
	}
	r := feature.Stage{Name: s.name, Result: feature.Passed, Why: in.skipped, Notes: in.notes, Seconds: int(time.Since(start).Seconds())}
	switch {
	case bad != nil:
		r.Result = feature.Failed
	case in.skipped != "":
		r.Result = feature.Skipped
	}
	f.Feature.Stages = append(f.Feature.Stages, r)
	data := map[string]any{"stage": r, "commit": f.Feature.Head}
	if bad != nil {
		data["goal"], data["covers"] = bad.goal, bad.covers
	}
	if err := f.Feature.Record("verify", data); err != nil || bad == nil {
		return err
	}
	return f.fix(ctx, s.name, *bad)
}

// fix turns a failure into a task for the Builder.
func (f *Flow) fix(ctx context.Context, name string, bad failure) error {
	if f.Feature.VerifyLoops >= f.Config.Verify.MaxLoops {
		f.Feature.VerifyLoops = 0 // running again is the maintainer's decision, and gives new chances
		if err := f.Feature.Save(); err != nil {
			return err
		}
		return f.stop("run", "Verify failed again after %d fixes, on the %s step:\n%s", f.Config.Verify.MaxLoops, name, bad.goal)
	}
	f.say("Verify failed on %s. Back to the Builder.", name)
	t := plan.Task{ID: plan.TaskID(len(f.Feature.Tasks) + 1), Type: "fix", Origin: "verify/" + name, Covers: bad.covers, Goal: bad.goal}
	for _, row := range f.Feature.Plan.Criteria {
		if slices.Contains(bad.covers, row.Criterion) {
			t.Seam = row.Seam
		}
	}
	files := map[string]string{}
	message := "docs: add task " + t.ID + " from Verify"
	for name, text := range bad.files {
		files[name], message = text, "test: show the gap that "+t.ID+" must close"
	}
	if bad.red != "" {
		files[f.redLog(t.ID)] = redText(bad.red)
	}
	if err := f.addTask(ctx, t, message, files); err != nil {
		return err
	}
	f.Feature.VerifyLoops++
	if err := f.Feature.Save(); err != nil {
		return err
	}
	return or(f.pause(ctx, "Verify, "+name+": failed.\n"+bad.goal, f.next(t.Seam)), errAgain)
}

// addTask commits one more task for the Builder, with the files that go with
// it. The caller saves the state.
func (f *Flow) addTask(ctx context.Context, t plan.Task, message string, files map[string]string) error {
	tasks := append(slices.Clone(f.Feature.Tasks), t)
	files[f.Feature.Folder()+"/tasks.md"] = plan.RenderTasks(tasks)
	if err := f.commitTree(ctx, "HEAD", message, files); err != nil {
		return err
	}
	f.Feature.Tasks = tasks
	return nil
}

func skip(why string) func(context.Context, *inspection) (*failure, error) {
	return func(_ context.Context, in *inspection) (*failure, error) {
		in.skipped = why
		return nil, nil
	}
}

func (f *Flow) allTests(ctx context.Context, in *inspection) (*failure, error) {
	r, err := f.Checks.Tests(ctx, in.dir)
	if err != nil {
		return nil, err
	}
	problems := suite(r)
	for _, id := range missing(in.spec, f.Feature.ID, r) {
		problems = append(problems, id+" has no acceptance test that passes")
	}
	return failed(problems), nil
}

// suite explains every failure of a run where nothing may fail.
func suite(r checks.Results) []string {
	problems := broken(r)
	for _, t := range r.Failed() {
		problems = append(problems, t.String()+" fails:\n"+r.Log(t))
	}
	return problems
}

// missing lists the functional criteria without a passing test. The match is
// by the criterion in the test's name.
func missing(s spec.Spec, id string, r checks.Results) []string {
	passing := map[string]bool{}
	for t, status := range r.Status {
		if m := ownTest.FindStringSubmatch(t.Name); m != nil && m[1] == id && t == t.Top() && status == "pass" {
			passing["AC-"+m[2]] = true
		}
	}
	return slices.DeleteFunc(s.Functional(), func(c string) bool { return passing[c] })
}

func failed(problems []string) *failure {
	if len(problems) == 0 {
		return nil
	}
	return &failure{goal: strings.Join(problems, "\n- ")}
}

// compare runs a tool on the feature and on main, and keeps only what the
// feature brings.
func compare(in *inspection, tool func(dir string) ([]checks.Finding, error)) (fresh, old []checks.Finding, err error) {
	now, err := tool(in.dir)
	if err != nil || len(now) == 0 {
		return nil, nil, err
	}
	old, err = tool(in.base)
	return checks.Fresh(old, now), old, err
}

func lines(findings []checks.Finding) []string {
	var out []string
	for _, f := range findings {
		out = append(out, f.String())
	}
	return out
}

func (f *Flow) static(ctx context.Context, in *inspection) (*failure, error) {
	fresh, _, err := compare(in, func(dir string) ([]checks.Finding, error) {
		return f.Checks.Lint(ctx, dir, f.Config.Verify.MaxComplexity)
	})
	return failed(lines(fresh)), err
}

func (f *Flow) dependencies(ctx context.Context, in *inspection) (*failure, error) {
	fresh, old, err := compare(in, func(dir string) ([]checks.Finding, error) { return f.Checks.Vulnerabilities(ctx, dir) })
	if err != nil {
		return nil, err
	}
	serious, others := checks.Serious(fresh)
	in.notes = lines(others)
	for _, o := range old {
		in.notes = append(in.notes, "already in main: "+o.String())
	}
	return failed(lines(serious)), nil
}

func (f *Flow) security(ctx context.Context, in *inspection) (*failure, error) {
	fresh, _, err := compare(in, func(dir string) ([]checks.Finding, error) { return f.Checks.Security(ctx, dir) })
	serious, others := checks.Serious(fresh)
	in.notes = lines(others)
	return failed(lines(serious)), err
}

// measured says which criteria nobody measured, instead of hiding them.
func (f *Flow) measured(_ context.Context, in *inspection) (*failure, error) {
	in.skipped = "no criterion of the spec needs a measurement, such as response time"
	for _, c := range in.spec.Criteria {
		if c.Step == "measurement" {
			in.skipped = "this version of tuskfish does not measure by itself"
			in.notes = append(in.notes, c.ID+" was not measured: "+c.Full())
		}
	}
	return nil, nil
}
