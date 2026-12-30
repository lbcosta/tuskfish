package flow

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/lbcosta/tuskfish/internal/checks"
	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/guard"
	"github.com/lbcosta/tuskfish/internal/spec"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

type testsAnswer struct {
	SpecProblem string `json:"spec_problem" doc:"In English. Only when a criterion contradicts another or cannot be tested at all. Usually empty."`
	Reply       string `json:"reply" doc:"In English. When you were told that a test is wrong and you disagree, why. Usually empty."`
}

// acceptance asks another agent, not the Builder, for tests that fail today
// and will pass when each criterion is met.
func (f *Flow) acceptance(ctx context.Context) error {
	if f.Feature.Red != "" {
		return nil
	}
	s, _, err := f.spec()
	if err != nil {
		return err
	}
	before, err := f.baseline(ctx)
	if err != nil {
		return err
	}
	w, err := f.hire(ctx, "tester", "tests")
	if err != nil {
		return err
	}
	defer w.remove()
	var problems []string
	limit := f.Config.Builder.MaxAttempts
	for n := 1; n <= limit; n++ {
		var v verdict
		if v, problems, err = f.testsRound(ctx, s, before, w, problems); err != nil {
			return err
		}
		if len(problems) == 0 {
			return f.saveTests(ctx, v)
		}
		if err := f.pauseRefused(ctx, "Tester", n, limit, problems); err != nil {
			return err
		}
	}
	return f.stop("run", "The acceptance tests did not pass the check:\n- %s", strings.Join(problems, "\n- "))
}

func (f *Flow) testsRound(ctx context.Context, s spec.Spec, before checks.Results, w *worker, problems []string) (verdict, []string, error) {
	f.say("The Tester is writing the acceptance tests...")
	got, useless, err := askWorker[testsAnswer](ctx, f, w, f.testsRequest(s), refused(problems))
	if err != nil {
		return verdict{}, nil, err
	}
	if got.SpecProblem != "" {
		return verdict{}, nil, f.stop("chat", "The Tester found a problem in the spec: %s", got.SpecProblem)
	}
	if useless != "" {
		return verdict{}, []string{useless}, nil
	}
	v, err := f.judge(ctx, w.dir, guard.Tester)
	if err != nil {
		return v, nil, err
	}
	problems = f.testProblems(s, before, v)
	return v, problems, f.Feature.Record("tests-check", map[string]any{"problems": problems, "earlier": v.Earlier, "reply": got.Reply})
}

// baseline runs the tests before the agents touch anything. A project that
// already fails cannot show what a feature broke.
func (f *Flow) baseline(ctx context.Context) (checks.Results, error) {
	r, err := f.tests(ctx, "HEAD")
	if err != nil {
		return r, err
	}
	problems := broken(r)
	for _, t := range r.Failed() {
		if f.criterion(t) == "" && !f.edited(t) {
			problems = append(problems, t.String()+" already fails:\n"+r.Log(t))
		}
	}
	if len(problems) > 0 {
		return r, f.stop("run", "The project's tests already fail without this feature. Fix main first:\n- %s", strings.Join(problems, "\n- "))
	}
	return r, nil
}

func (f *Flow) testsRequest(s spec.Spec) string {
	var b strings.Builder
	_, _ = fmt.Fprintf(&b, "Write the acceptance tests of the spec in %s. The plan, with the code seams, is in %s/plan.md.\n\n", f.Feature.Spec(), f.Feature.Folder())
	_, _ = fmt.Fprintf(&b, "They go in a file named %s, in the package of each seam. Name each test after the criterion it proves:\n", guard.AcceptanceFile(f.Feature.ID))
	for _, id := range s.Functional() {
		_, _ = fmt.Fprintf(&b, "- %s: %s, plus a few words\n", id, testName(f.Feature.ID, id))
	}
	if f.Feature.TestFeedback != "" {
		b.WriteString("\nThese tests already exist and need another look. Change only what is wrong:\n" + f.Feature.TestFeedback + "\n")
	}
	b.WriteString("\n" + keptRules(s))
	b.WriteString("\n" + prompt("tests.md") + "\n")
	return b.String()
}

func (f *Flow) testProblems(s spec.Spec, before checks.Results, v verdict) []string {
	if len(v.Refusals) > 0 {
		return v.Refusals
	}
	if b := broken(v.results); len(b) > 0 {
		return b
	}
	covered := map[string]bool{}
	var out []string
	for _, t := range v.results.Sorted() {
		id := f.criterion(t)
		if id == "" || t != t.Top() {
			continue
		}
		covered[id] = true
		if why := f.testProblem(s, before, v, t, id); why != "" {
			out = append(out, t.String()+why)
		}
	}
	for _, id := range s.Functional() {
		if !covered[id] {
			out = append(out, fmt.Sprintf("%s has no test that ran. Its name must start with %s", id, testName(f.Feature.ID, id)))
		}
	}
	return append(out, lost(before, v.results, func(t checks.Test) bool {
		return f.criterion(t) != "" || slices.Contains(v.Edited, t.Top())
	})...)
}

func (f *Flow) testProblem(s spec.Spec, before checks.Results, v verdict, t checks.Test, id string) string {
	fresh := before.Status[t] == "" || slices.Contains(v.Edited, t)
	switch {
	case !slices.Contains(s.Functional(), id):
		return " names " + id + ", which is not a functional criterion of the spec"
	case v.results.Status[t] == "skip":
		return " is skipped. It must run"
	case slices.Contains(s.Kept(), id):
		return keptProblem(id, v.results.Status[t])
	case v.results.Status[t] == "pass" && fresh && !slices.Contains(f.Feature.Built, id):
		return " already passes, before the code exists. It proves nothing yet: make it check what the criterion adds"
	}
	return ""
}

// keptProblem refuses the test of a criterion marked kept that does not pass
// on the code as it is.
func keptProblem(id, status string) string {
	if status == "pass" {
		return ""
	}
	return " fails, but " + id + " is marked kept: it must pass before the code changes. Test only what the application does today. If the criterion asks for something new, say so in spec_problem: the mark is wrong"
}

// keptRules tells the Tester which criteria are the exception to "every test
// fails first".
func keptRules(s spec.Spec) string {
	text := "When a criterion mixes new behavior with behavior that stays, check both in the same test function, so that it fails today.\n"
	for _, id := range s.Kept() {
		text += id + " is marked kept: the application already does it. Its tests must pass now and after the change, unlike the others, which fail today. Call it through the interface that exists today.\n"
	}
	return text
}

func (f *Flow) saveTests(ctx context.Context, v verdict) error {
	message := "test: add the failing acceptance tests of feature " + f.Feature.ID
	if f.Feature.TestFeedback != "" {
		message = "test: fix the acceptance tests of feature " + f.Feature.ID
	}
	for _, e := range v.Earlier {
		f.Feature.Edited = append(f.Feature.Edited, earlier(e))
	}
	if err := f.commitTree(ctx, v.tree, message, f.redLogs(v.results)); err != nil {
		return err
	}
	f.Feature.Red, f.Feature.TestFeedback = f.Feature.Head, ""
	f.redoAnalysis()
	if err := f.Feature.Save(); err != nil {
		return err
	}
	change, err := f.change(ctx)
	if err != nil {
		return err
	}
	ready := "The acceptance tests are ready, and they fail as they should."
	if s, _, err := f.spec(); err == nil && len(s.Kept()) > 0 {
		ready += " Those of " + strings.Join(s.Kept(), ", ") + " pass, as kept criteria should."
	}
	return f.pause(ctx, ready+change, f.next(""), f.Feature.Folder()+"/red")
}

func earlier(d guard.Decl) feature.Edited {
	e := feature.Edited{Where: strings.TrimSuffix(d.File+": "+d.Name, ": "), Dir: path.Dir(d.File)}
	if strings.HasPrefix(d.Name, "Test") {
		e.Test = d.Name
	}
	return e
}

func (f *Flow) redLog(task string) string { return f.Feature.Folder() + "/red/" + task + ".log" }

func redText(entries string) string { return time.Now().Format(time.DateOnly) + "\n\n" + entries }

func redEntry(t checks.Test, r checks.Results) string {
	return fmt.Sprintf("=== %s\n%s\n", t, r.Log(t))
}

// failedBefore lists the tests that these logs saw fail.
func (f *Flow) failedBefore() (map[string]bool, error) {
	files, err := workspace.List(f.Feature.Tree, f.Feature.Folder()+"/red")
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, name := range files {
		text, err := workspace.Read(f.Feature.Tree, name)
		if err != nil {
			return nil, err
		}
		for line := range strings.Lines(text) {
			if test, ok := strings.CutPrefix(line, "=== "); ok {
				seen[strings.TrimSpace(test)] = true
			}
		}
	}
	return seen, nil
}

// redLogs records how each task's tests fail before its code exists.
func (f *Flow) redLogs(r checks.Results) map[string]string {
	files := map[string]string{}
	for _, task := range f.Feature.Tasks {
		var b strings.Builder
		for _, t := range r.Failed() {
			if slices.Contains(task.Covers, f.criterion(t)) {
				b.WriteString(redEntry(t, r))
			}
		}
		if b.Len() > 0 {
			files[f.redLog(task.ID)] = redText(b.String())
		}
	}
	return files
}
