package flow

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lbcosta/tuskfish/internal/plan"
	"github.com/lbcosta/tuskfish/internal/screen"
	"github.com/lbcosta/tuskfish/internal/spec"
)

const (
	rightEnd = 64 // column where what is at the right of a task's line ends
	subjects = 60 // letters of a subject
)

func (f *Flow) style() screen.Style { return screen.Of(f.Out) }

// taskSubject is what a task is about: the title of its first criterion, the
// first words of that criterion when it has none, or the goal of a task
// without criteria.
func (f *Flow) taskSubject(t plan.Task) string {
	text := t.Goal
	if len(t.Covers) > 0 {
		if s, _, err := f.spec(); err == nil {
			text = firstSubject(s, t.Covers[0], text)
		}
	}
	// The text comes from an agent: nothing in it may command the terminal.
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, text)
	return firstWords(text, subjects)
}

func firstSubject(s spec.Spec, id, otherwise string) string {
	i := slices.IndexFunc(s.Criteria, func(c spec.Criterion) bool { return c.ID == id })
	if i < 0 {
		return otherwise
	}
	if c := s.Criteria[i]; c.Title != "" {
		return c.Title
	}
	return s.Criteria[i].Text
}

// firstWords keeps the whole words that fit in that many letters.
func firstWords(text string, most int) string {
	words := strings.Fields(text)
	out := strings.Join(words, " ")
	if utf8.RuneCountInString(out) <= most || len(words) < 2 {
		return out
	}
	out = words[0]
	for _, word := range words[1:] {
		if utf8.RuneCountInString(out+" "+word) >= most {
			break
		}
		out += " " + word
	}
	return out + "…"
}

// taskLine puts the subject of a task after its code and something at the
// right. bold is for the title of the screen.
func (f *Flow) taskLine(before string, t plan.Task, where string, bold bool) string {
	s := f.style()
	left := before + t.ID + "  " + f.taskSubject(t)
	if where == "" {
		return left
	}
	gap := max(2, min(rightEnd, s.Width)-screen.Columns(left)-screen.Columns(where))
	if bold {
		left = s.Bold(left)
	}
	return left + strings.Repeat(" ", gap) + where
}

// taskHeader opens the screen of a task: what it is about, its criteria and
// its place among the others.
func (f *Flow) taskHeader(t plan.Task) string {
	where := fmt.Sprintf("%d of %d", len(f.Feature.Done)+1, len(f.Feature.Tasks))
	if len(t.Covers) > 0 {
		where = strings.Join(t.Covers, ", ") + " · " + where
	}
	return f.taskLine("● ", t, where, true)
}

// finishTask shows how a task ended. In the step by step mode it also lists
// the files and what comes next, and waits.
func (f *Flow) finishTask(ctx context.Context, t plan.Task, seconds int) error {
	ready := f.style().Green(fmt.Sprintf("✓ Ready in %s, tests passing", time.Duration(seconds)*time.Second))
	if !f.Step {
		f.say("\n  %s", ready)
		return nil
	}
	files, err := f.fileList(ctx)
	if err != nil {
		return err
	}
	f.tellReady()
	f.say("\n  %s", ready)
	for line := range strings.Lines(files) {
		f.say("  %s", strings.TrimSuffix(line, "\n"))
	}
	next := "  Next   " + screen.Wrap(f.next(t.Seam), "", f.style().Width-9)
	if after := f.nextTask(t.Seam); after != nil {
		next = f.taskLine("  Next   ", *after, strings.Join(after.Covers, ", "), false)
	}
	f.say("\n%s", strings.ReplaceAll(next, "\n", "\n         "))
	return f.wait(ctx, "  ")
}
