package flow

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/lbcosta/tuskfish/internal/ask"
	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/plan"
)

const (
	convergenceStage = "convergence"
	notesQuestion    = "Notes that did not block. Space marks, Enter confirms, none is marked."
	notesGoal        = "Do what the maintainer picked from the reviewers' notes, without changing what the spec says:\n- "
	pickedIt         = "Done, because the maintainer picked it: "
)

// candidate is one note that can become work.
type candidate struct{ from, detail, text string }

// candidates lists the notes of the readers of the code and what was left
// open, without what the maintainer already decided about.
func (f *Flow) candidates() []candidate {
	var all []candidate
	for _, s := range f.Feature.Stages {
		switch s.Name {
		case convergenceStage:
			for _, note := range s.Notes {
				all = append(all, codeNote(note))
			}
		case standardsStage:
			for _, note := range s.Notes {
				if !strings.HasPrefix(note, droppedPoints) {
					from := config.Title("standards-reviewer")
					all = append(all, candidate{from, from, note})
				}
			}
		}
	}
	all = append(all, f.leftOpen()...)
	seen := map[string]bool{}
	return slices.DeleteFunc(all, func(c candidate) bool {
		key := sameWords(c.text)
		again := seen[key]
		seen[key] = true
		return again || f.decided(c.text)
	})
}

// codeNote takes the level of a note of the Code Reviewer off its text.
func codeNote(note string) candidate {
	from := config.Title("code-reviewer")
	detail := from
	for _, level := range []string{feature.Recommended, feature.Optional} {
		if text, ok := strings.CutPrefix(note, level+": "); ok {
			return candidate{from, from + ", " + strings.ToLower(level), text}
		}
	}
	return candidate{from, detail, note}
}

func (f *Flow) leftOpen() []candidate {
	var out []candidate
	for _, d := range f.Feature.Declared {
		if d.Kind != feature.LeftOpen {
			continue
		}
		who := d.From
		if d.Task != "" {
			who += ", " + d.Task
		}
		out = append(out, candidate{d.From, who + ", " + d.Kind, d.Text})
	}
	return out
}

func (f *Flow) choice(text string) (feature.Choice, bool) {
	i := slices.IndexFunc(f.Feature.Choices, func(c feature.Choice) bool { return sameWords(c.Text) == sameWords(text) })
	if i < 0 {
		return feature.Choice{}, false
	}
	return f.Feature.Choices[i], true
}

func (f *Flow) decided(text string) bool {
	_, ok := f.choice(text)
	return ok
}

// dropDecided drops the notes that the maintainer already decided about.
func (f *Flow) dropDecided(notes []string) []string {
	return slices.DeleteFunc(notes, func(note string) bool { return f.decided(codeNote(note).text) })
}

// decisions tells a reader what it must not say again.
func (f *Flow) decisions() string {
	var texts []string
	for _, c := range f.Feature.Choices {
		texts = append(texts, c.Text)
	}
	if len(texts) == 0 {
		return ""
	}
	return "\n\nThe maintainer already decided about the notes below. Do not repeat them, in any words.\n" + bullets(texts)
}

// PickNotes asks which notes become work. The marked ones become one task for
// the Builder, and the others do not come back.
func (f *Flow) PickNotes(ctx context.Context) error {
	notes := f.candidates()
	if len(notes) == 0 {
		if !f.Step {
			f.say("There is no note left to choose.")
		}
		return nil
	}
	if err := f.canAddWork(ctx); err != nil {
		return err
	}
	picked, decided, err := f.askNotes(ctx, notes)
	if err != nil || !decided {
		return err
	}
	return f.keepChoices(ctx, notes, picked)
}

// canAddWork refuses before asking what could not be done after the answer.
func (f *Flow) canAddWork(ctx context.Context) error {
	if f.Feature.PlanSpec != f.Feature.ApprovedSpec {
		return f.stop("run", "The plan of the current spec is not written yet. Choose the notes after it.")
	}
	if err := f.stillOpen(ctx); err != nil {
		return err
	}
	if err := f.intact(ctx); err != nil {
		return err
	}
	return f.clean(ctx)
}

func (f *Flow) askNotes(ctx context.Context, notes []candidate) ([]int, bool, error) {
	items := make([]ask.Item, len(notes))
	for i, n := range notes {
		items[i] = ask.Item{Text: n.text, Detail: n.detail}
	}
	f.Ask.Done = ctx.Done()
	f.say("")
	picked, decided, err := f.Ask.Pick(notesQuestion, items)
	switch {
	case errors.Is(err, ask.ErrClosed):
		return nil, false, nil // no answer is no decision
	case errors.Is(err, ask.ErrInterrupted):
		return nil, false, ctx.Err()
	}
	return picked, decided, err
}

func (f *Flow) keepChoices(ctx context.Context, notes []candidate, picked []int) error {
	var choices []feature.Choice
	var work []string
	for i, n := range notes {
		marked := slices.Contains(picked, i)
		choices = append(choices, feature.Choice{From: n.from, Text: n.text, Picked: marked})
		if marked {
			work = append(work, n.text)
		}
	}
	if len(work) > 0 {
		t := plan.Task{ID: plan.TaskID(len(f.Feature.Tasks) + 1), Type: "fix", Origin: "notes", Goal: notesGoal + strings.Join(work, "\n- ")}
		if err := f.addTask(ctx, t, "docs: add task "+t.ID+" from the maintainer's notes", map[string]string{}); err != nil {
			return err
		}
	}
	f.Feature.Choices = append(f.Feature.Choices, choices...)
	if err := f.Feature.Save(); err != nil {
		return err
	}
	return f.Feature.Record("notes", map[string]any{"shown": len(notes), "accepted": len(work), "refused": len(notes) - len(work)})
}

// notesAtTheEnd offers the notes when Verify ends, in the step by step mode.
func (f *Flow) notesAtTheEnd(ctx context.Context) error {
	if !f.Step {
		return nil // in the background nothing asks
	}
	tasks := len(f.Feature.Tasks)
	if err := f.PickNotes(ctx); err != nil || len(f.Feature.Tasks) == tasks {
		return err
	}
	t := f.Feature.Tasks[tasks]
	return or(f.pause(ctx, "The notes you picked are now task "+t.ID+".", f.next(t.Seam)), errAgain)
}

// noteLines is the notes section of the pull request: what the readers of the
// documents noticed, what became work and how to pick more.
func (f *Flow) noteLines() (notes []string, last string) {
	notes = f.readerNotes()
	for _, c := range f.Feature.Choices {
		if c.Picked {
			notes = append(notes, pickedIt+oneLine(c.Text))
		}
	}
	if len(f.candidates()) > 0 {
		last = "\nTo turn some of these into work: " + f.command("notes") + "\n"
	}
	return notes, last
}
