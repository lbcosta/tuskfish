package flow

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/lbcosta/tuskfish/internal/ask"
	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/spec"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

const (
	questionsFile = "questions.md"
	ReopenText    = "Read /review/questions.md and ask me only what is there."
)

// step is what the check of a spec does next.
type step int

const (
	askStep    step = iota // questions wait for the maintainer
	readStep               // this text has no reading
	settleStep             // open points that the project may answer
	endStep
)

// situation is what decides the next step.
type situation struct {
	waiting bool // there are questions for the text as it is
	current bool // the review is of the text as it is
	fresh   bool // the reader really read this text
	settled bool // this text was already settled
	open    int  // gaps and recommended notes
}

func nextStep(s situation) step {
	switch {
	case s.waiting:
		return askStep
	case !s.current:
		return readStep
	case s.fresh && !s.settled && s.open > 0:
		return settleStep
	}
	return endStep
}

func (f *Flow) situation(hash string, skip bool) situation {
	r := f.Feature.SpecReview
	s := situation{
		waiting: f.Feature.SettledHash == hash && len(f.pending()) > 0,
		settled: f.Feature.SettledHash == hash,
		open:    len(f.openPoints()),
	}
	if r != nil {
		s.current = r.Hash == hash && (!r.Skipped || skip)
		s.fresh = !r.Stale && !r.Skipped
	}
	return s
}

// pending lists the questions that still stand: a gap that a contest removed is
// not asked.
func (f *Flow) pending() []feature.Question {
	points := f.openPoints()
	return slices.DeleteFunc(slices.Clone(f.Feature.Questions), func(q feature.Question) bool {
		return q.About != "" && !slices.ContainsFunc(points, func(p openPoint) bool { return strings.HasPrefix(p.text, q.About) })
	})
}

// AfterInterview keeps what the maintainer has just read and checks the spec.
// delivered says that the interview had the pending questions.
func (f *Flow) AfterInterview(ctx context.Context, delivered bool) error {
	if delivered {
		if err := f.dropQuestions(); err != nil {
			return err
		}
	}
	_, err := workspace.Read(f.Feature.Tree, f.Feature.Spec())
	if errors.Is(err, fs.ErrNotExist) {
		f.say("\nThe spec was not written yet. To go on: tuskfish chat %s", f.Feature.ID)
		return nil
	}
	if err != nil {
		return err
	}
	if err := f.keepReadIfSeen(); err != nil {
		return err
	}
	return f.Check(ctx, false)
}

// checking is one run of the check, which may go back to the interview.
type checking struct {
	skip    bool
	offered bool // the notes were offered
	asked   bool // the maintainer was asked to go back and did not
}

// Check reviews the spec: first by script, then by a reviewer that never saw
// the interview. What the reviewer leaves open is settled with a proof or asked
// to the maintainer. skipReview is for the features drawn to go without it.
func (f *Flow) Check(ctx context.Context, skipReview bool) error {
	c := &checking{skip: skipReview || f.Feature.SkipReview}
	for {
		s, hash, err := f.spec()
		if err != nil {
			return err
		}
		if hash == f.Feature.ApprovedSpec {
			f.say("%s", f.style().Green("✓ Spec "+f.Feature.ID+" is already approved."))
			f.showNext("  " + f.command("run"))
			return nil
		}
		if err := f.beforeReading(ctx, s, hash); err != nil {
			return err
		}
		again, err := f.rounds(ctx, c)
		if err != nil {
			return err
		}
		if !again {
			return f.ending(c)
		}
	}
}

func (f *Flow) beforeReading(ctx context.Context, s spec.Spec, hash string) error {
	if err := f.checkSpec(s, hash); err != nil {
		return err
	}
	if _, err := f.technicalNotes(); err != nil {
		return err
	}
	return f.contests(ctx)
}

// rounds reads and settles until there is nothing left to do, or until the
// maintainer goes back to the interview, when again is true.
func (f *Flow) rounds(ctx context.Context, c *checking) (again bool, err error) {
	for {
		_, hash, err := f.spec()
		if err != nil {
			return false, err
		}
		switch nextStep(f.situation(hash, c.skip)) {
		case readStep:
			err = f.review(ctx, hash, c.skip)
		case settleStep:
			err = f.settleRound(ctx)
		case askStep:
			return f.goBackToInterview(ctx, c, hash)
		default:
			var picked bool
			if picked, err = f.offerNotes(ctx, c, hash); err == nil && !picked {
				return false, nil
			}
		}
		if err != nil {
			return false, err
		}
	}
}

// ending leaves the review where the next interview reads it and shows the last
// screen.
func (f *Flow) ending(c *checking) error {
	s, _, err := f.spec()
	if err != nil {
		return err
	}
	return f.reviewed(len(s.Criteria), c.asked)
}

// settleRound settles what it can and keeps the rest as questions.
func (f *Flow) settleRound(ctx context.Context) error {
	points := f.openPoints()
	applied, asked, err := f.settleByProof(ctx)
	if err != nil {
		return err
	}
	_, hash, err := f.spec()
	if err != nil {
		return err
	}
	f.Feature.SettledHash, f.Feature.Questions = hash, nil
	for _, q := range asked {
		about := points[pointOrder(points, q.Point)].text
		f.Feature.Questions = append(f.Feature.Questions, feature.Question{Point: q.Point, Text: q.Text, About: about})
	}
	if len(applied) > 0 {
		f.say("%s", count(len(applied), "swap", "swaps")+" of words made with a proof. They show below.")
	}
	return f.Feature.Save()
}

func (f *Flow) canTalk() bool { return f.Reopen != nil && f.Ask != nil && f.Ask.Interactive() }

// goBackToInterview asks the maintainer to answer the questions now.
func (f *Flow) goBackToInterview(ctx context.Context, c *checking, hash string) (bool, error) {
	yes := false
	if f.canTalk() {
		var err error
		f.say("")
		yes, err = f.Ask.Yes(fmt.Sprintf("The Spec Reviewer raised %d point(s) that only you can answer. Go back to the interview now?", len(f.pending())))
		if err != nil && !errors.Is(err, ask.ErrClosed) {
			return false, err
		}
		c.asked = !yes
	}
	if !yes {
		f.leaveToMaintainer(hash)
		return false, nil
	}
	if err := f.writeReview(*f.Feature.SpecReview); err != nil {
		return false, err
	}
	if err := f.Feature.Save(); err != nil {
		return false, err
	}
	if err := f.Reopen(ctx, ReopenText); err != nil {
		return false, err
	}
	if err := f.dropQuestions(); err != nil {
		return false, err
	}
	return true, f.keepReadIfSeen()
}

// dropQuestions forgets the questions that an interview received: what it did
// not change stays as a gap of the review.
func (f *Flow) dropQuestions() error {
	f.Feature.Questions = nil
	if err := f.writeQuestions(); err != nil {
		return err
	}
	return f.Feature.Save()
}

// leaveToMaintainer lets a spec with swaps be approved without another reading:
// the maintainer decides what is open, and sees the difference first.
func (f *Flow) leaveToMaintainer(hash string) {
	if r := f.Feature.SpecReview; r != nil && r.Hash != hash {
		r.Hash, r.Stale = hash, true
	}
}

// offerNotes asks, once, which of the notes left are worth a question. The
// others do not come back.
func (f *Flow) offerNotes(ctx context.Context, c *checking, hash string) (picked bool, err error) {
	if c.offered || !f.canTalk() {
		return false, nil
	}
	notes := f.notesLeft()
	if len(notes) == 0 {
		return false, nil
	}
	c.offered = true
	marked, decided, err := f.askNotes(ctx, notes)
	if err != nil || !decided {
		return false, err
	}
	return f.keepNotes(notes, marked, hash)
}

// notesLeft lists the notes of the review, unless gaps still block the spec.
func (f *Flow) notesLeft() []candidate {
	r := f.Feature.SpecReview
	if r == nil || len(r.Blockers) > 0 && f.Feature.SpecRounds < f.Config.Goldfish.MaxRounds {
		return nil
	}
	var out []candidate
	for _, t := range r.Recommended {
		out = append(out, candidate{config.Title("spec-reviewer"), feature.Recommended, t})
	}
	for _, t := range r.Optional {
		out = append(out, candidate{config.Title("spec-reviewer"), feature.Optional, t})
	}
	return out
}

// keepNotes turns the marked notes into questions and the others into choices.
func (f *Flow) keepNotes(notes []candidate, marked []int, hash string) (bool, error) {
	var questions []feature.Question
	refused := 0
	for i, n := range notes {
		if slices.Contains(marked, i) {
			questions = append(questions, feature.Question{Point: fmt.Sprintf("NOTE-%02d", len(questions)+1), Text: n.text})
			continue
		}
		f.Feature.Choices = append(f.Feature.Choices, feature.Choice{From: n.from, Text: n.text})
		refused++
	}
	// The marked ones are questions now, and the others are decided.
	f.Feature.SpecReview.Recommended, f.Feature.SpecReview.Optional = nil, nil
	f.Feature.SpecReview.LeftAside = refused
	f.Feature.SettledHash, f.Feature.Questions = hash, questions
	if err := f.Feature.Save(); err != nil {
		return false, err
	}
	return len(questions) > 0, f.Feature.Record("spec-notes", map[string]any{"shown": len(notes), "accepted": len(questions), "refused": refused})
}

// writeQuestions gives the interview only what it has to ask.
func (f *Flow) writeQuestions() error {
	list := f.pending()
	if len(list) == 0 {
		return workspace.Remove(ReviewDir(f.Feature), questionsFile)
	}
	var lines []string
	for _, q := range list {
		lines = append(lines, q.Point+": "+oneLine(q.Text))
	}
	return workspace.Write(ReviewDir(f.Feature), questionsFile, "# Questions for the maintainer\n\n"+bullets(lines))
}
