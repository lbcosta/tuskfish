package flow

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/lbcosta/tuskfish/internal/checks"
	"github.com/lbcosta/tuskfish/internal/guard"
	"github.com/lbcosta/tuskfish/internal/plan"
	"github.com/lbcosta/tuskfish/internal/spec"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

type built struct {
	Subject     string `json:"subject" doc:"Commit subject in English: imperative, lower case, no type prefix, up to 60 characters."`
	Report      string `json:"report" doc:"In English, short. What you did, or what you tried and why it did not work, for whoever continues."`
	OutsideSeam string `json:"outside_seam" doc:"In English. Why you changed code files that the seam does not list. Empty if you did not."`
	WrongTest   string `json:"wrong_test" doc:"In English. The name of an acceptance test, or of an earlier test, that contradicts the spec, and how. Empty otherwise."`
	WrongTask   string `json:"wrong_task" doc:"In English. Why the plan or the task makes the criterion impossible. Empty otherwise."`

	ExistingDefects []string `json:"existing_defects" doc:"In English. Defects that the code already has today and that this feature does not fix, one sentence each, with the file. Only what you saw in the code. Usually empty."`
	StillOpen       []string `json:"still_open" doc:"In English. What you know is missing after this task: a case without a test, a check you could not run. One sentence each. Empty if nothing."`
}

// crew is the Builder's current session.
type crew struct {
	*worker
	seam  string
	tasks int
}

func (c *crew) leave() {
	if c.worker != nil {
		c.remove()
		c.worker = nil
	}
}

// build takes the tasks one by one until none is left.
func (f *Flow) build(ctx context.Context) error {
	if f.nextTask("") == nil {
		return nil
	}
	s, _, err := f.spec()
	if err != nil {
		return err
	}
	now, err := f.tests(ctx, "HEAD")
	if err != nil {
		return err
	}
	c := &crew{}
	defer c.leave()
	for t := f.nextTask(""); t != nil; t = f.nextTask(t.Seam) {
		skipped := f.green(*t, now)
		if skipped {
			// The code of an earlier task or plan already meets these criteria.
			err = f.skip(*t)
		} else {
			now, err = f.runTask(ctx, s, *t, now, c)
		}
		if err != nil {
			return err
		}
	}
	f.say("\nEvery task is ready, with its tests passing.")
	return nil
}

// skip takes a task that was already done. It does not pause: the next pause
// tells about it.
func (f *Flow) skip(t plan.Task) error {
	if f.Step {
		f.ready = append(f.ready, t.ID+" needed no work: the code of an earlier task already passes its tests.")
	}
	return or(f.Feature.Record("build-skipped", map[string]any{"task": t.ID}), f.done(t))
}

// runTask builds one task and shows how it ended.
func (f *Flow) runTask(ctx context.Context, s spec.Spec, t plan.Task, before checks.Results, c *crew) (checks.Results, error) {
	f.say("\n%s", f.taskHeader(t))
	now, seconds, err := f.buildTask(ctx, s, t, before, c)
	if err != nil {
		return now, err
	}
	return now, f.finishTask(ctx, t, seconds)
}

// nextTask picks a task whose dependencies are committed, of the same seam if
// there is one.
func (f *Flow) nextTask(seam string) *plan.Task {
	var first *plan.Task
	for i, t := range f.Feature.Tasks {
		if slices.Contains(f.Feature.Done, t.ID) || slices.ContainsFunc(t.DependsOn, func(d string) bool { return !slices.Contains(f.Feature.Done, d) }) {
			continue
		}
		if t.Seam == seam {
			return &f.Feature.Tasks[i]
		}
		if first == nil {
			first = &f.Feature.Tasks[i]
		}
	}
	return first
}

// target lists the acceptance tests that a task must turn green.
func (f *Flow) target(t plan.Task, r checks.Results) []checks.Test {
	var out []checks.Test
	for _, test := range r.Sorted() {
		if test == test.Top() && slices.Contains(t.Covers, f.criterion(test)) {
			out = append(out, test)
		}
	}
	return out
}

func (f *Flow) green(t plan.Task, r checks.Results) bool {
	target := f.target(t, r)
	return len(target) > 0 && len(r.Broken) == 0 && !slices.ContainsFunc(target, func(x checks.Test) bool { return r.Status[x] != "pass" })
}

func (f *Flow) done(t plan.Task) error {
	f.Feature.Done = append(f.Feature.Done, t.ID)
	for _, id := range t.Covers {
		if !slices.Contains(f.Feature.Built, id) {
			f.Feature.Built = append(f.Feature.Built, id)
		}
	}
	return f.Feature.Save()
}

func (f *Flow) buildTask(ctx context.Context, s spec.Spec, t plan.Task, before checks.Results, c *crew) (checks.Results, int, error) {
	seconds := 0 // of every session of this task
	notes, err := f.notes(t)
	if err != nil {
		return before, seconds, err
	}
	limit := f.Config.Builder
	for n := 1; n <= limit.MaxSessions; n++ {
		if err := f.staff(ctx, c, t); err != nil {
			return before, seconds, err
		}
		f.say("\n  Builder, session %d of %d", n, limit.MaxSessions)
		was := c.seconds
		now, tried, err := f.attempts(ctx, s, t, before, c, notes)
		seconds += c.seconds - was
		if err != nil || tried == "" {
			c.tasks++
			return now, seconds, err
		}
		c.leave()
		notes += fmt.Sprintf("## Session that did not finish\n\n%s\n", tried)
		if err := workspace.Write(f.Feature.Dir, notesFile(t), notes); err != nil {
			return before, seconds, err
		}
	}
	return before, seconds, f.stop("run", "The Builder got stuck on %s after %d sessions. What it tried: file://%s", t.ID, limit.MaxSessions, filepath.Join(f.Feature.Dir, notesFile(t)))
}

// staff keeps the current session for a task of the same seam, up to the limit
// of tasks, and otherwise opens a new one.
func (f *Flow) staff(ctx context.Context, c *crew, t plan.Task) error {
	if c.worker != nil && c.seam == t.Seam && c.tasks < f.Config.Builder.MaxTasksPerSession {
		return nil
	}
	c.leave()
	w, err := f.hire(ctx, "builder", "build")
	*c = crew{w, t.Seam, 0}
	return err
}

func notesFile(t plan.Task) string { return "notes-" + t.ID + ".md" }

func (f *Flow) notes(t plan.Task) (string, error) {
	text, err := workspace.Read(f.Feature.Dir, notesFile(t))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return text, err
}

// attempts is one session. The text it returns is what was tried without
// success; empty means that the task was committed.
func (f *Flow) attempts(ctx context.Context, s spec.Spec, t plan.Task, before checks.Results, c *crew, notes string) (checks.Results, string, error) {
	whole := f.taskRequest(s, t, before, notes)
	news := ""
	if c.resume != "" {
		news = whole // a new task in a conversation that goes on
	}
	var tried strings.Builder
	for n := 1; n <= f.Config.Builder.MaxAttempts; n++ {
		got, useless, err := askWorker[built](ctx, f, c.worker, whole, news)
		if err != nil {
			return before, "", err
		}
		v, problems := verdict{}, []string{useless}
		if useless == "" {
			if err := f.objection(ctx, t, got); err != nil {
				return before, "", err
			}
			if v, problems, err = f.judgeTask(ctx, t, before, c.dir); err != nil {
				return before, "", err
			}
		}
		if err := f.Feature.Record("build-check", map[string]any{"task": t.ID, "attempt": n, "problems": problems, "files": v.Changed, "outside_seam": got.OutsideSeam}); err != nil {
			return before, "", err
		}
		if len(problems) == 0 {
			return v.results, "", f.commitTask(ctx, t, got, v, notes)
		}
		f.say("\n  %s", f.style().Red(fmt.Sprintf("%s: attempt %d refused, with %d problem(s).", t.ID, n, len(problems))))
		if err := f.pauseRefused(ctx, "Builder", n, f.Config.Builder.MaxAttempts, problems); err != nil {
			return before, "", err
		}
		news = refused(problems)
		_, _ = fmt.Fprintf(&tried, "Attempt %d. The Builder said: %s\n\nThe checks said:\n%s\n", n, got.Report, bullets(problems))
	}
	return before, tried.String(), nil
}

func (f *Flow) taskRequest(s spec.Spec, t plan.Task, now checks.Results, notes string) string {
	var b strings.Builder
	_, _ = fmt.Fprintf(&b, "Do task %s (%s) of the plan in %s/plan.md. The spec is in %s.\n", t.ID, t.Type, f.Feature.Folder(), f.Feature.Spec())
	if t.Goal != "" {
		b.WriteString("\nGoal: " + t.Goal + "\n")
	}
	for _, seam := range f.Feature.Plan.Seams {
		if seam.ID == t.Seam {
			_, _ = fmt.Fprintf(&b, "\nSeam %s: %s\nFiles: %s\n", seam.ID, seam.Interface, strings.Join(seam.Files, ", "))
		}
	}
	for _, c := range s.Criteria {
		if slices.Contains(t.Covers, c.ID) {
			_, _ = fmt.Fprintf(&b, "\n%s: %s\n", c.ID, c.Full())
		}
	}
	f.testsOfTask(&b, t, now)
	b.WriteString("\n" + prompt("tests.md") + "\n")
	if len(f.Feature.NoPaths) > 0 {
		b.WriteString("\nThe maintainer did not allow changes to: " + strings.Join(f.Feature.NoPaths, ", ") + "\n")
	}
	if notes != "" {
		b.WriteString("\nOther sessions tried this task and did not finish. Their notes:\n\n" + notes)
	}
	return b.String()
}

func (f *Flow) testsOfTask(b *strings.Builder, t plan.Task, now checks.Results) {
	target := f.target(t, now)
	if len(target) > 0 {
		b.WriteString("\nThese tests must pass when you finish:\n")
	}
	for _, test := range target {
		b.WriteString("- " + test.String() + "\n")
	}
	var later []string
	for _, test := range now.Failed() {
		if !slices.Contains(target, test) {
			later = append(later, test.String())
		}
	}
	if len(later) > 0 {
		b.WriteString("\nThese may go on failing, because other tasks take care of them: " + strings.Join(later, ", ") + "\n")
	}
}

func (f *Flow) judgeTask(ctx context.Context, t plan.Task, before checks.Results, dir string) (verdict, []string, error) {
	v, err := f.judge(ctx, dir, guard.Builder)
	if err != nil {
		return v, nil, err
	}
	denied, err := f.sensitive(v.Sensitive)
	if err != nil {
		return v, nil, err
	}
	if problems := append(denied, v.Refusals...); len(problems) > 0 {
		return v, problems, nil
	}
	return v, f.taskProblems(t, before, v.results), nil
}

func (f *Flow) taskProblems(t plan.Task, before, now checks.Results) []string {
	if b := broken(now); len(b) > 0 {
		return b
	}
	out := lost(before, now, func(checks.Test) bool { return false })
	target := f.target(t, before)
	for _, test := range target {
		if s := now.Status[test]; s != "pass" {
			out = append(out, fmt.Sprintf("%s must pass and its result is %q:\n%s", test, s, now.Log(test)))
		}
	}
	for _, test := range now.Failed() {
		if before.Status[test] != "pass" && !slices.Contains(target, test) && !f.mayFail(t, test) {
			out = append(out, test.String()+" fails:\n"+now.Log(test))
		}
	}
	return out
}

// mayFail covers the tests that wait for a later task. After the last task,
// nothing may fail.
func (f *Flow) mayFail(t plan.Task, test checks.Test) bool {
	last := len(f.Feature.Done)+1 == len(f.Feature.Tasks)
	id := f.criterion(test)
	waiting := id != "" && !slices.Contains(t.Covers, id) && !slices.Contains(f.Feature.Built, id)
	return !last && (waiting || f.edited(test))
}

// sensitive stops for the maintainer when a file that needs a plan approved by
// them changed without one. It returns the files they already refused.
func (f *Flow) sensitive(changed []string) ([]string, error) {
	if f.Feature.ApprovedPlan != "" {
		return nil, nil
	}
	var denied, want []string
	for _, file := range changed {
		switch {
		case slices.Contains(f.Feature.Paths, file):
		case slices.Contains(f.Feature.NoPaths, file):
			denied = append(denied, file+": the maintainer did not allow this change. Undo it")
		default:
			want = append(want, file)
		}
	}
	if len(want) == 0 {
		return denied, nil
	}
	f.Feature.WantPaths = want
	if err := f.Feature.Save(); err != nil {
		return nil, err
	}
	return nil, f.stop("approve", "The Builder changed sensitive files, and the plan did not go through your approval:\n- %s", strings.Join(want, "\n- "))
}

// objection handles a Builder that says the test or the task is wrong.
func (f *Flow) objection(ctx context.Context, t plan.Task, got built) error {
	if got.WrongTask != "" {
		return f.stop("chat", "The Builder says that %s cannot be done as planned: %s\nYou can change the spec in the interview, or try again with: %s", t.ID, got.WrongTask, f.command("run"))
	}
	if got.WrongTest == "" {
		return nil
	}
	if f.Feature.Disputes == nil {
		f.Feature.Disputes = map[string]int{}
	}
	f.Feature.Disputes[t.ID]++
	if err := f.Feature.Record("dispute", map[string]any{"task": t.ID, "reason": got.WrongTest}); err != nil {
		return err
	}
	if f.Feature.Disputes[t.ID] > 1 {
		f.Feature.Disputes[t.ID] = 0
		if err := f.Feature.Save(); err != nil {
			return err
		}
		return f.stop("chat", "The Builder and the Tester disagree on %s. The Builder says: %s\nYou can make the spec clearer in the interview, or try again with: %s", t.ID, got.WrongTest, f.command("run"))
	}
	f.say("The Builder says that a test contradicts the spec. The Tester will check.")
	if err := f.sendBack(nil, []string{"The Builder says a test contradicts the spec. Check it against the spec, not against the code: " + got.WrongTest}); err != nil {
		return err
	}
	return or(f.pause(ctx, "The Builder's reason: "+got.WrongTest, f.next("")), errAgain)
}

var typePrefix = regexp.MustCompile(`^[a-z]+(\([^)]*\))?!?:\s*`)

// subject makes the commit's first line. The type comes from the task.
func subject(t plan.Task, text string) string {
	text = typePrefix.ReplaceAllString(strings.Join(strings.Fields(text), " "), "")
	text = strings.TrimSuffix(text, ".")
	if text == "" || len(text) > 72 {
		text = "complete the task"
	}
	return fmt.Sprintf("%s: %s (%s)", t.Type, text, t.ID)
}

func (f *Flow) commitTask(ctx context.Context, t plan.Task, got built, v verdict, notes string) error {
	if got.OutsideSeam != "" {
		notes += "## Work outside the seam\n\n" + got.OutsideSeam + "\n"
	}
	files := map[string]string{}
	if notes != "" {
		files[f.Feature.Folder()+"/notes/"+t.ID+".md"] = "# " + t.ID + "\n\n" + notes
	}
	if err := f.commitTree(ctx, v.tree, subject(t, got.Subject), files); err != nil {
		return err
	}
	f.declare("builder", t.ID, got.ExistingDefects, got.StillOpen)
	return f.done(t)
}
