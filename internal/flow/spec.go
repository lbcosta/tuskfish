package flow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lbcosta/tuskfish/internal/agent"
	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/spec"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

func tempDir() (string, func(), error) {
	dir, err := os.MkdirTemp("", "tuskfish-work-")
	return dir, func() { _ = os.RemoveAll(dir) }, err
}

type specGaps struct {
	Understanding string    `json:"understanding" doc:"In your own words, up to 8 short plain lines: what changes for the user, what stays out and the hardest case."`
	Blockers      []specGap `json:"blockers"`
	Notes         []note    `json:"notes"`
}

// note is an observation about the spec, with what the reader advises.
type note struct {
	Text       string `json:"text" doc:"What was noticed, in one plain sentence."`
	WorthIt    bool   `json:"worth_fixing" doc:"true if you would change the spec before approving it, false if it can stay as it is."`
	IfLeftAsIs string `json:"if_left_as_is" doc:"What happens if nobody does anything, in one plain sentence."`
}

// sorted splits the notes into the ones worth fixing and the others.
func sorted(notes []note) (worth, rest []string) {
	for _, n := range notes {
		text := n.Text + " If left as is: " + n.IfLeftAsIs
		if n.WorthIt {
			worth = append(worth, text)
		} else {
			rest = append(rest, text)
		}
	}
	return worth, rest
}

type specGap struct {
	Criterion  string `json:"criterion" doc:"ID, such as AC-01"`
	Problem    string `json:"problem"`
	Suggestion string `json:"suggestion"`
	Settled    string `json:"settled" doc:"ID of the settled point that this gap repeats, such as GAP-01. Usually empty."`
}

// Check reviews the spec: first by script, then by a reviewer that never saw
// the interview. skipReview is for the features drawn to go without it.
func (f *Flow) Check(ctx context.Context, skipReview bool) error {
	s, hash, err := f.spec()
	if err != nil {
		return err
	}
	if hash == f.Feature.ApprovedSpec {
		f.say("This version of the spec is already approved. To go on: %s", f.command("run"))
		return nil
	}
	if err := f.checkSpec(s, hash); err != nil {
		return err
	}
	if _, err := f.technicalNotes(); err != nil {
		return err
	}
	if err := f.contests(ctx); err != nil {
		return err
	}
	if err := f.review(ctx, hash, skipReview); err != nil {
		return err
	}
	return f.reviewed()
}

func (f *Flow) review(ctx context.Context, hash string, skip bool) error {
	r := f.Feature.SpecReview
	switch {
	case skip:
		f.Feature.SpecReview = &feature.Review{Hash: hash, Skipped: true}
		return f.Feature.Record("spec-review", f.Feature.SpecReview)
	case r != nil && r.Hash == hash && !r.Skipped:
		// Nothing changed since the last reading.
	case f.Feature.SpecRounds >= f.Config.Goldfish.MaxRounds:
		f.outOfRounds(hash)
	default:
		return f.reviewSpec(ctx, hash)
	}
	return nil
}

func (f *Flow) checkSpec(s spec.Spec, hash string) error {
	problems := s.Problems(f.Config.Spec.MaxCriteria)
	if err := f.Feature.Record("spec-check", map[string]any{"hash": hash, "problems": problems, "criteria": len(s.Criteria)}); err != nil {
		return err
	}
	if len(problems) > 0 {
		return f.stop("chat", "The spec did not pass the check:\n- %s", strings.Join(problems, "\n- "))
	}
	f.say("Spec check: %d criteria, all good.", len(s.Criteria))
	return nil
}

// outOfRounds keeps the last blockers and hands the decision to the maintainer.
func (f *Flow) outOfRounds(hash string) {
	f.say("Gemini already read this spec %d times, the limit in workflow.yaml. It will not be called again: the decision is yours.", f.Feature.SpecRounds)
	last := feature.Review{Hash: hash}
	if r := f.Feature.SpecReview; r != nil {
		last.Blockers, last.WorthFixing, last.Observations, last.Understanding = r.Blockers, r.WorthFixing, r.Observations, r.Understanding
	}
	f.Feature.SpecReview = &last
}

// readerCopy is what the reader of the spec sees: the last commit, plus the
// documents that wait for the approval.
func (f *Flow) readerCopy(ctx context.Context) (dir string, remove func(), err error) {
	files, err := f.specFiles()
	if err != nil {
		return "", nil, err
	}
	if dir, remove, err = f.copy(ctx, f.goldfishSees()); err != nil {
		return "", nil, err
	}
	for _, name := range files {
		text, err := workspace.Read(f.Feature.Tree, name)
		if err == nil {
			err = workspace.Write(dir, name, text)
		}
		if err != nil {
			remove()
			return "", nil, err
		}
	}
	return dir, remove, nil
}

func (f *Flow) reviewSpec(ctx context.Context, hash string) error {
	dir, remove, err := f.readerCopy(ctx)
	if err != nil {
		return err
	}
	defer remove()
	settled, known := f.settled(dir)
	f.say("Gemini is reading the spec, without having seen the interview...")
	request := "Review the spec in " + f.Feature.Spec() + ".\n\n" + prompt("blocking.md") + "\n\n" + prompt("constraints.md") + "\n\n" + prompt("notes.md") + known
	got, _, err := agent.Ask[specGaps](ctx, f.Agents, f.session("goldfish-spec", "goldfish-spec", dir, request))
	if err != nil {
		return err
	}
	worth, rest := sorted(got.Notes)
	r := feature.Review{Hash: hash, WorthFixing: worth, Observations: rest, Understanding: strings.TrimSpace(got.Understanding)}
	for _, b := range got.Blockers {
		if slices.Contains(settled, b.Settled) {
			f.say("Left out, because you already settled %s: %s", b.Settled, b.Problem)
			continue
		}
		f.Feature.Gaps++
		r.Blockers = append(r.Blockers, fmt.Sprintf("GAP-%02d (%s): %s Suggestion: %s", f.Feature.Gaps, b.Criterion, b.Problem, b.Suggestion))
	}
	f.Feature.SpecReview = &r
	f.Feature.SpecRounds++
	return f.Feature.Record("spec-review", r)
}

// reviewed shows the review, leaves it where the interview can read it, and
// says what comes next.
func (f *Flow) reviewed() error {
	r := f.Feature.SpecReview
	if err := f.Feature.Save(); err != nil {
		return err
	}
	if err := f.writeReview(*r); err != nil {
		return err
	}
	if r.Skipped {
		f.say("Gemini's reading is off for this feature, by the draw.")
	}
	f.sayUnderstanding(*r)
	f.sayNotes(*r)
	if len(r.Blockers) > 0 && f.Feature.SpecRounds < f.Config.Goldfish.MaxRounds {
		return f.stop("chat", "Gemini found %d gap(s):\n- %s\nThe interview will receive this list.", len(r.Blockers), strings.Join(r.Blockers, "\n- "))
	}
	for _, b := range r.Blockers {
		f.say("Open gap: %s", b)
	}
	f.say("\nYour turn: read the spec at %s\nIf it is right: tuskfish approve %s\nTo watch the work and confirm each step: tuskfish approve -step %s", f.path(f.Feature.Spec()), f.Feature.ID, f.Feature.ID)
	return nil
}

// sayUnderstanding shows what the text says to someone who only has the text.
func (f *Flow) sayUnderstanding(r feature.Review) {
	if r.Understanding != "" {
		f.say("\nWhat Gemini understood from the spec:\n%s\nIf this is not what you want, the text is wrong: tuskfish chat %s\n", r.Understanding, f.Feature.ID)
	}
}

func (f *Flow) sayNotes(r feature.Review) {
	if len(r.WorthFixing) > 0 {
		f.say("Notes worth fixing before you approve (tuskfish chat %s takes them to the interview):\n%s", f.Feature.ID, bullets(r.WorthFixing))
	}
	if len(r.Observations) > 0 {
		f.say("Notes you can ignore:\n%s", bullets(r.Observations))
	}
}

// ReviewDir is mounted in the interview's container.
func ReviewDir(f *feature.Feature) string { return filepath.Join(f.Dir, "review") }

func (f *Flow) writeReview(r feature.Review) error {
	if err := os.MkdirAll(ReviewDir(f.Feature), 0o700); err != nil {
		return err
	}
	understood := r.Understanding
	if understood == "" {
		understood = "Nobody read the spec."
	}
	text := "# Spec review\n\n## What the reader understood\n\n" + understood + "\n\n## Gaps\n\n" + bullets(r.Blockers) + "\n## Notes worth fixing\n\n" + bullets(r.WorthFixing) + "\n## Notes that can be ignored\n\n" + bullets(r.Observations)
	return workspace.Write(ReviewDir(f.Feature), "spec.md", text)
}

func bullets(lines []string) string {
	if len(lines) == 0 {
		return "None.\n"
	}
	return "- " + strings.Join(lines, "\n- ") + "\n"
}

// Approve records the maintainer's approval of whatever waits for it: the
// spec first, then the plan.
func (f *Flow) Approve(ctx context.Context) error {
	s, hash, err := f.spec()
	if err != nil {
		return err
	}
	if hash == f.Feature.ApprovedSpec {
		return f.approveNext(ctx)
	}
	if err := f.passed(ctx, hash); err != nil {
		return err
	}
	r := f.Feature.SpecReview
	question, confirm := "Have you read the spec, and do you approve it?", f.Ask.Yes
	if len(r.Blockers) > 0 {
		confirm = f.Ask.Sure
		question = fmt.Sprintf("The spec still has %d gap(s) that Gemini reported. Do you approve it anyway?", len(r.Blockers))
	}
	f.say("Feature %s: %s, with %d criteria.\n%s", f.Feature.ID, s.Title, len(s.Criteria), f.path(f.Feature.Spec()))
	if err := f.sayGlossary(ctx); err != nil {
		return err
	}
	yes, err := confirm(question)
	if err != nil || !yes {
		return or(err, f.stop("chat", "Spec not approved."))
	}
	return f.specApproved(ctx, hash)
}

// passed refuses a spec that changed after the check, or an answer to a gap
// that the maintainer has not seen.
func (f *Flow) passed(ctx context.Context, hash string) error {
	contested, err := f.changed(ctx, f.contestedFile())
	if err != nil {
		return err
	}
	if r := f.Feature.SpecReview; r == nil || r.Hash != hash || contested {
		return f.stop("check", "This version of the spec has not passed the check yet.")
	}
	return nil
}

// approveNext handles what waits after the spec: the sites, then the plan.
func (f *Flow) approveNext(ctx context.Context) error {
	open, err := f.undecided()
	if err != nil {
		return err
	}
	if len(open) > 0 {
		return f.approveSites(ctx, open)
	}
	return f.approvePlan(ctx)
}

func (f *Flow) sayGlossary(ctx context.Context) error {
	changed, err := f.changed(ctx, glossary)
	if changed {
		f.say("It also changes the project's glossary: %s", f.path(glossary))
	}
	return err
}

func or(err, other error) error {
	if err != nil {
		return err
	}
	return other
}

func (f *Flow) specApproved(ctx context.Context, hash string) error {
	files, err := f.specFiles()
	if err != nil {
		return err
	}
	// The approval is of the text read above, not of one changed meanwhile.
	if now, err := workspace.Hash(f.Feature.Tree, files); err != nil || now != hash {
		return or(err, f.stop("check", "The spec changed while you were approving it."))
	}
	again := f.Feature.ApprovedSpec != ""
	if err := f.commit(ctx, "docs: add the spec of feature "+f.Feature.ID, files...); err != nil {
		return err
	}
	f.Feature.ApprovedSpec, f.Feature.SpecRounds, f.Feature.AnalysisRounds, f.Feature.Lookups = hash, 0, 0, nil
	if err := f.Feature.Record("approval", map[string]any{"what": "spec", "hash": hash, "again": again, "open_blockers": len(f.Feature.SpecReview.Blockers)}); err != nil {
		return err
	}
	return f.Feature.Save()
}

// commit refuses to work on top of commits that tuskfish did not make.
func (f *Flow) commit(ctx context.Context, message string, files ...string) error {
	if err := f.intact(ctx); err != nil {
		return err
	}
	head, err := f.Feature.Repo().Commit(ctx, message, files...)
	if err != nil {
		return err
	}
	f.Feature.Head = head
	return f.Feature.Save()
}

func (f *Flow) intact(ctx context.Context) error {
	head, err := f.Feature.Repo().Git(ctx, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if head != f.Feature.Head {
		return f.stop("run", "Branch %s has a commit that tuskfish did not make (%s). Remove that commit before going on.", f.Feature.Branch, head[:8])
	}
	return nil
}

// clean refuses files that changed outside a commit of tuskfish.
func (f *Flow) clean(ctx context.Context) error {
	status, err := f.Feature.Repo().Git(ctx, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return err
	}
	if status != "" {
		lines := strings.Split(status, "\n")
		return f.stop("run", "There are changes made outside tuskfish in %s:\n%s", f.Feature.Tree, strings.Join(lines[:min(len(lines), 10)], "\n"))
	}
	return nil
}
