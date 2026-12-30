package flow

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lbcosta/tuskfish/internal/agent"
	"github.com/lbcosta/tuskfish/internal/checks"
	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/github"
	"github.com/lbcosta/tuskfish/internal/guard"
	"github.com/lbcosta/tuskfish/internal/spec"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

// Job is the name of the CI job in the workflow that tuskfish writes.
const Job = "tuskfish"

// ship sends the branch, opens the pull request and seals the commit.
func (f *Flow) ship(ctx context.Context) error {
	if f.Feature.Shipped == f.Feature.Head {
		return f.pullStatus(ctx)
	}
	if err := f.stillOpen(ctx); err != nil {
		return err
	}
	p, err := f.send(ctx)
	if err != nil {
		return err
	}
	first := f.Feature.PR == 0
	f.Feature.PR, f.Feature.Shipped = p.Number, f.Feature.Head
	if err := f.Feature.Record("pull-request", map[string]any{"number": p.Number, "commit": f.Feature.Head, "stages": f.Feature.Stages}); err != nil {
		return err
	}
	if err := f.Feature.Save(); err != nil {
		return err
	}
	f.say("PR ready for your review: %s", p.URL)
	if !first {
		return nil
	}
	return f.Notify(ctx, "the PR is ready for your review: "+p.URL)
}

func (f *Flow) stillOpen(ctx context.Context) error {
	if f.Feature.PR == 0 {
		return nil
	}
	p, err := f.GitHub.Pull(ctx, f.Feature.PR)
	if err == nil && p.State != "open" {
		err = f.stop("chat", "The PR of this feature is already closed: %s", p.URL)
	}
	return err
}

func (f *Flow) send(ctx context.Context) (github.Pull, error) {
	s, _, err := f.spec()
	if err != nil {
		return github.Pull{}, err
	}
	results, err := f.tests(ctx, "HEAD")
	if err != nil {
		return github.Pull{}, err
	}
	body, err := f.body(ctx, s, results)
	if err != nil {
		return github.Pull{}, err
	}
	if err := f.GitHub.Push(ctx, f.Feature.Repo(), f.Feature.Branch); err != nil {
		return github.Pull{}, err
	}
	p, err := f.GitHub.PutPull(ctx, f.Feature.Branch, s.Title, body)
	if err != nil {
		return p, err
	}
	return p, f.GitHub.PutSeal(ctx, f.Feature.Head, f.seal())
}

// seal sums up the stages. Each result is also in the pull request.
func (f *Flow) seal() string {
	by := map[string][]string{}
	for _, s := range f.Feature.Stages {
		by[s.Result] = append(by[s.Result], s.Name)
	}
	return "Passed: " + strings.Join(by[feature.Passed], ", ") + ". Did not run: " + strings.Join(by[feature.Skipped], ", ")
}

// body writes the pull request by script. What is missing appears as missing.
func (f *Flow) body(ctx context.Context, s spec.Spec, r checks.Results) (string, error) {
	var b strings.Builder
	section := func(title string, items []string, empty string) {
		b.WriteString("\n## " + title + "\n\n")
		if len(items) == 0 {
			b.WriteString(empty + "\n")
			return
		}
		b.WriteString(bullets(items))
	}
	outside, err := f.outsideSeams()
	if err != nil {
		return "", err
	}
	lines, err := f.codeLines(ctx)
	if err != nil {
		return "", err
	}
	before, err := f.failedBefore()
	if err != nil {
		return "", err
	}
	danger, err := f.hardToUndo(ctx)
	if err != nil {
		return "", err
	}
	b.WriteString(danger)
	b.WriteString(f.opening(s))
	b.WriteString(f.criteria(s, r, before))
	var edited []string
	for _, e := range f.Feature.Edited {
		edited = append(edited, "`"+e.Where+"`")
	}
	section("Earlier tests that changed", edited, "None.")
	section("What went beyond the plan", outside, "Nothing.")
	section("Found on the way and not fixed", f.declared(), "Nothing.")
	b.WriteString("\n<details><summary>What the reviewers noticed and did not block</summary>\n")
	notes, last := f.noteLines()
	section("Notes", notes, "Nothing.")
	b.WriteString(last)
	b.WriteString("\n</details>\n")
	points, none := f.standardsNotes()
	section("Where the code strays from the project's rules", points, none)
	b.WriteString("\n## Verify\n\n| Step | Result | Notes |\n| --- | --- | --- |\n")
	for _, st := range f.Feature.Stages {
		if st.Name == standardsStage && len(st.Notes) > 0 {
			st.Notes = []string{"listed above"}
		}
		_, _ = fmt.Fprintf(&b, "| %s | %s | %s |\n", st.Name, cell(strings.TrimSuffix(st.Result+": "+st.Why, ": ")), cell(strings.Join(st.Notes, "<br>")))
	}
	_, _ = fmt.Fprintf(&b, "\n## Size\n\n%d lines of code, without tests. The project's limit is %d.\n", lines, f.Config.PR.MaxLines)
	b.WriteString("\n## Diagrams\n\n" + f.diagrams() + "\n")
	documents, err := f.documents()
	b.WriteString(documents)
	return b.String(), err
}

// documents links the documents that the feature has.
func (f *Flow) documents() (string, error) {
	var links []string
	for _, name := range []string{"spec", "plan", "tasks"} {
		there, err := exists(filepath.Join(f.Feature.Tree, f.Feature.Folder(), name+".md"))
		if err != nil {
			return "", err
		}
		if there {
			links = append(links, fmt.Sprintf("[%s](%s)", name, f.link(name+".md")))
		}
	}
	return "\nDocuments of the feature: " + strings.Join(links, ", ") + ".\n", nil
}

// criteria is the table of the acceptance criteria, or, for work without a
// spec, the sentence that it started from.
func (f *Flow) criteria(s spec.Spec, r checks.Results, before map[string]bool) string {
	if len(s.Criteria) == 0 {
		return fmt.Sprintf("\nThis pull request has no spec. The request was: \"%s\"\n", oneLine(f.Feature.Request))
	}
	return "\n## Acceptance criteria\n\n| Criterion | Test that proves it | Before the code | Now |\n| --- | --- | --- | --- |\n" + f.criteriaTable(s, r, before)
}

// opening says what the feature is for, and that its data change can be reverted.
func (f *Flow) opening(s spec.Spec) string {
	text := fmt.Sprintf("%s\n\n**For the user:** %s\n", s.Goal, s.ForUser)
	if f.Feature.Plan.OldVersionOpensNewData() {
		text += "\nChanges the stored data. The previous version still opens it.\n"
	}
	return text
}

// hardToUndo warns when reverting the pull request would not bring everything
// back. It comes from what the plan declared and from the files that changed.
func (f *Flow) hardToUndo(ctx context.Context) (string, error) {
	changes, err := f.Feature.Repo().Changes(ctx, f.Feature.Base, "HEAD")
	if err != nil {
		return "", err
	}
	reasons := f.Feature.Plan.HardToRevert()
	for _, c := range changes {
		listed := len(f.Feature.Plan.Packages) > 0 && slices.Contains([]string{"go.mod", "go.sum"}, c.Path)
		if !listed && guard.Under(c.Path, f.Config.Sensitive.Paths) {
			reasons = append(reasons, "changes a sensitive file: `"+c.Path+"`")
		}
	}
	if len(reasons) == 0 {
		return "", nil
	}
	return "> [!WARNING]\n> **This merge is hard to undo.** Look at these points before you merge. The feature:\n>\n> " +
		strings.ReplaceAll(strings.TrimSpace(bullets(reasons)), "\n", "\n> ") + "\n\n", nil
}

// diagrams points to what was approved with the spec. The ones drawn from the
// code come in the 2nd delivery.
func (f *Flow) diagrams() string {
	if _, err := workspace.Read(f.Feature.Tree, f.Feature.Folder()+"/diagrams.md"); err != nil {
		return "The spec asked for no diagram."
	}
	return fmt.Sprintf("[Expected by the spec](%s). tuskfish does not draw what the code really does yet.", f.link("diagrams.md"))
}

func (f *Flow) link(name string) string {
	return fmt.Sprintf("https://github.com/%s/%s/blob/%s/%s/%s", f.GitHub.Owner, f.GitHub.Name, f.Feature.Head, f.Feature.Folder(), name)
}

// cell keeps a text inside one cell of a table.
func cell(text string) string {
	return strings.ReplaceAll(strings.Join(strings.Fields(text), " "), "|", "\\|")
}

func (f *Flow) criteriaTable(s spec.Spec, r checks.Results, before map[string]bool) string {
	var b strings.Builder
	proven := f.criteriaTests(r)
	for _, c := range s.Criteria {
		first, _, _ := strings.Cut(c.Text, "\n")
		first = cmp.Or(c.Title, first)
		what := c.ID + ": " + first
		if !c.Functional {
			_, _ = fmt.Fprintf(&b, "| %s | Verify, %s step | | see below |\n", cell(what), c.Step)
			continue
		}
		if len(proven[c.ID]) == 0 {
			_, _ = fmt.Fprintf(&b, "| %s | no test | | |\n", cell(what))
		}
		for _, t := range proven[c.ID] {
			result := map[string]string{"pass": "passed", "fail": "failed", "skip": "skipped"}[r.Status[t]]
			was := "not recorded"
			if before[t.String()] {
				was = "failed"
			} else if c.Kept {
				was = "passed, kept"
			}
			_, _ = fmt.Fprintf(&b, "| %s | `%s` | %s | %s |\n", cell(what), t, was, result)
			what = "" // the text appears once
		}
	}
	return b.String()
}

func (f *Flow) outsideSeams() ([]string, error) {
	files, err := workspace.List(f.Feature.Tree, f.Feature.Folder()+"/notes")
	var out []string
	for _, name := range files {
		out = append(out, fmt.Sprintf("[%s](%s)", strings.TrimPrefix(name, f.Feature.Folder()+"/"), f.link(strings.TrimPrefix(name, f.Feature.Folder()+"/"))))
	}
	return out, err
}

func (f *Flow) readerNotes() []string {
	var out []string
	for who, r := range map[string]*feature.Review{"Spec": f.Feature.SpecReview, "Plan and tests": f.Feature.Analysis} {
		if r == nil {
			continue
		}
		if r.Skipped {
			out = append(out, who+": the reading was turned off by the draw.")
		}
		for _, text := range slices.Concat(r.Blockers, r.Notes()) {
			out = append(out, who+": "+strings.Join(strings.Fields(text), " "))
		}
	}
	slices.Sort(out)
	return out
}

// Notify mentions the maintainer in the feature's issue, which reaches their
// phone. It carries only the number, the reason and what to do: the issue may
// be public.
func (f *Flow) Notify(ctx context.Context, text string) error {
	if f.GitHub.Token == "" {
		return nil
	}
	if f.Feature.Issue == 0 {
		n, err := f.GitHub.OpenIssue(ctx, "Feature "+f.Feature.ID, "Notices from tuskfish about feature "+f.Feature.ID+".")
		if err != nil {
			return err
		}
		f.Feature.Issue = n
		if err := f.Feature.Save(); err != nil {
			return err
		}
	}
	return f.GitHub.Comment(ctx, f.Feature.Issue, "@"+f.Config.Maintainer+" feature "+f.Feature.ID+": "+text)
}

// Report tells the maintainer why a run ended early. The details stay on
// their computer.
func (f *Flow) Report(ctx context.Context, err error) error {
	why, next := "stopped on an error", f.command("run")
	var stop Stop
	var quota agent.QuotaError
	switch {
	case errors.As(err, &stop):
		why, next = "needs you", stop.Next
	case errors.As(err, &quota):
		why = "stopped because the quota ran out"
	}
	return f.Notify(ctx, why+". See the reason on the computer with: tuskfish status "+f.Feature.ID+". To go on: "+next)
}

// ended is what a pull request that is no longer open means for the feature.
func ended(p github.Pull) string {
	switch {
	case p.Merged:
		return "It is merged: the feature is finished."
	case p.State != "open":
		return "It was closed without a merge."
	}
	return ""
}

// pull is the feature's pull request and, while it is open, its CI.
type pull struct {
	github.Pull
	ci   github.CI
	link string // of the run of the CI
}

func (f *Flow) pull(ctx context.Context) (pull, error) {
	p, err := f.GitHub.Pull(ctx, f.Feature.PR)
	if err != nil || p.State != "open" {
		return pull{Pull: p}, err
	}
	state, link, err := f.GitHub.CI(ctx, f.Feature.Head, Job)
	return pull{p, state, link}, err
}

var ciSays = map[github.CI]string{
	github.Pending: "not finished yet", github.Green: "passed", github.Red: "failed",
	github.NotStarted: "GitHub did not start the CI, perhaps for lack of minutes. It is not an error in the code",
}

func (f *Flow) showPull(p pull) {
	f.say("PR: %s", p.URL)
	if end := ended(p.Pull); end != "" {
		f.say("%s", end)
		return
	}
	f.show("CI: %s %s", ciSays[p.ci], p.link)
}

func (f *Flow) pullStatus(ctx context.Context) error {
	p, err := f.pull(ctx)
	if err != nil {
		return err
	}
	f.showPull(p)
	return nil
}
