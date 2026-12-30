package flow

import (
	"fmt"
	"strings"

	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/screen"
)

// show writes a text broken between words, with the indent of each line kept.
func (f *Flow) show(format string, args ...any) {
	f.say("%s", wrapped(fmt.Sprintf(format, args...), f.style().Width))
}

// showNext ends a screen with what the maintainer can do, one command a line.
func (f *Flow) showNext(lines ...string) {
	style := f.style()
	f.say("\n%s", style.Bold("Next"))
	for _, line := range lines {
		f.say("%s", style.Yellow(line))
	}
}

// showNumbered writes a list. Each part of an item begins a line.
func (f *Flow) showNumbered(items []string) {
	for i, item := range items {
		head := fmt.Sprintf("  %d. ", i+1)
		indent := strings.Repeat(" ", len(head))
		for part := range strings.SplitSeq(strings.Replace(item, leftAsIs, "\nIf left as it is: ", 1), "\n") {
			f.say("%s", screen.Wrap(head+part, indent, f.style().Width))
			head = indent
		}
	}
}

// count is a number and its noun, such as "2 gaps" or "no note".
func count(n int, one, many string) string {
	switch n {
	case 0:
		return "no " + one
	case 1:
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// showReview is the screen of check: the result, what the Spec Reviewer
// understood and noticed, and what to do next.
func (f *Flow) showReview(r feature.Review, criteria int, blocked, asked bool) error {
	f.showResult(r, criteria, blocked)
	if !r.Skipped && f.Feature.SpecRounds >= f.Config.Goldfish.MaxRounds {
		f.show("\nThe Spec Reviewer already read this spec %d times, the limit in workflow.yaml. It will not be called again: the decision is yours.", f.Feature.SpecRounds)
	}
	f.showUnderstanding(r)
	f.showNotes(feature.Recommended, r.Recommended)
	f.showNotes(feature.Optional, r.Optional)
	if err := f.showChanges(); err != nil {
		return err
	}
	id := f.Feature.ID
	switch {
	case blocked && asked:
		f.showNext("  tuskfish chat "+id, "  Approve: tuskfish approve "+id)
		return nil
	case blocked:
		f.showNext("  tuskfish chat " + id)
		return nil
	}
	f.showNext(
		screen.Beside("  Read the spec:   ", f.path(f.Feature.Spec()), f.style().Width),
		"  Something wrong: tuskfish chat "+id,
		"  Approve:         tuskfish approve "+id,
		"  Approve and confirm each step: tuskfish approve -step "+id,
	)
	return nil
}

func (f *Flow) showResult(r feature.Review, criteria int, blocked bool) {
	style := f.style()
	if gaps := len(r.Blockers); gaps > 0 {
		verb := "block it"
		if gaps == 1 {
			verb = "blocks it"
		}
		head := fmt.Sprintf("✗ Spec %s has %s that %s.", f.Feature.ID, count(gaps, "gap", "gaps"), verb)
		if !blocked {
			head = fmt.Sprintf("✗ Spec %s has %s. The decision is yours.", f.Feature.ID, count(gaps, "open gap", "open gaps"))
		}
		f.say("%s\n", style.Red(head))
		f.showNumbered(r.Blockers)
		return
	}
	head := fmt.Sprintf("✓ Spec %s passed: %s", f.Feature.ID, count(criteria, "criterion", "criteria"))
	if r.Skipped {
		f.say("%s\n\nThe Spec Reviewer is off for this feature, by the draw.", style.Green(head+"."))
		return
	}
	notes := len(r.Recommended) + len(r.Optional)
	tail := " that do not block"
	switch notes {
	case 0:
		tail = ""
	case 1:
		tail = " that does not block"
	}
	said := count(notes, "note", "notes") + tail
	if notes == 0 && r.LeftAside > 0 {
		said = count(r.LeftAside, "note", "notes") + " that you left aside"
	}
	f.say("%s", style.Green(wrapped(head+", no gap, "+said+".", style.Width)))
}

// part is one of the things that the reviewer says it understood.
type part struct{ title, text string }

func parts(r feature.Review) []part {
	var out []part
	for _, p := range []part{{"What changes", r.Changes}, {"What stays out", r.StaysOut}, {"Hardest case", r.HardestCase}} {
		if p.text != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 && r.Understanding != "" {
		out = []part{{text: r.Understanding}} // recorded before the three parts
	}
	return out
}

// showUnderstanding shows what the text says to someone who only has the text.
func (f *Flow) showUnderstanding(r feature.Review) {
	list := parts(r)
	if len(list) == 0 {
		return
	}
	f.say("\n%s", f.style().Bold("What the Spec Reviewer understood"))
	for _, p := range list {
		f.say("")
		if p.title != "" {
			f.say("  %s", p.title)
		}
		for line := range strings.SplitSeq(p.text, "\n") {
			f.say("%s", screen.Wrap("    "+strings.TrimSpace(line), "    ", f.style().Width))
		}
	}
}

func (f *Flow) showNotes(level string, notes []string) {
	if len(notes) > 0 {
		f.say("\n%s", f.style().Level(level))
		f.showNumbered(notes)
	}
}
