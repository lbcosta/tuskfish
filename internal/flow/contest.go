package flow

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"

	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

var contest = regexp.MustCompile(`^[-*] (GAP-\d+): ([^\s:]+): "(.+)"$`)

func (f *Flow) contestedFile() string { return f.Feature.Folder() + "/contested.md" }

// contests handles the gaps that the interview says are not gaps. Each one
// needs a proof that the reader had at hand, and the maintainer's agreement.
func (f *Flow) contests(ctx context.Context) error {
	text, err := workspace.Read(f.Feature.Tree, f.contestedFile())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	dir, remove, err := f.readerCopy(ctx)
	if err != nil {
		return err
	}
	defer remove()
	list, problems := f.parseContests(dir, text)
	if len(problems) > 0 {
		return f.stop("chat", "The answers to the gaps did not pass the check:\n- %s", strings.Join(problems, "\n- "))
	}
	// Every answer first: a closed terminal in the middle leaves all as it was.
	agreed := make([]bool, len(list))
	for i, c := range list {
		f.say("\nGemini said:   %s\nThe interview: it is not a gap, because %s says \"%s\"", c.Gap, c.File, c.Quote)
		if agreed[i], err = f.Ask.Yes("Do you agree that it is not a gap?"); err != nil {
			return err
		}
	}
	for i, c := range list {
		f.settle(c, agreed[i])
	}
	if err := f.Feature.Record("contest", map[string]any{"contested": len(list), "agreed": len(slices.DeleteFunc(agreed, func(b bool) bool { return !b }))}); err != nil {
		return err
	}
	if err := f.Feature.Save(); err != nil {
		return err
	}
	return workspace.Remove(f.Feature.Tree, f.contestedFile())
}

func (f *Flow) parseContests(dir, text string) (list []feature.Settled, problems []string) {
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		m := contest.FindStringSubmatch(line)
		if m == nil {
			problems = append(problems, `each line must have the form - GAP-01: AGENTS.md: "exact words". This one does not: `+line)
			continue
		}
		c := feature.Settled{ID: m[1], Gap: f.gap(m[1]), File: m[2], Quote: m[3]}
		switch {
		case c.Gap == "":
			problems = append(problems, c.ID+" is not an open gap")
		case slices.ContainsFunc(list, func(o feature.Settled) bool { return o.ID == c.ID }):
			problems = append(problems, c.ID+" appears twice")
		case !proven(dir, c):
			problems = append(problems, fmt.Sprintf("%s: the words %q are not in %s, or the reader did not have that file", c.ID, c.Quote, c.File))
		}
		list = append(list, c)
	}
	return list, problems
}

// gap finds an open gap by its ID.
func (f *Flow) gap(id string) string {
	if r := f.Feature.SpecReview; r != nil {
		for _, b := range r.Blockers {
			if strings.HasPrefix(b, id+" ") {
				return b
			}
		}
	}
	return ""
}

func proven(dir string, c feature.Settled) bool {
	text, err := workspace.Read(dir, c.File)
	return err == nil && strings.Contains(oneLine(text), oneLine(c.Quote))
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func (f *Flow) settle(c feature.Settled, agreed bool) {
	r := f.Feature.SpecReview
	i := slices.Index(r.Blockers, c.Gap)
	if agreed {
		r.Blockers = slices.Delete(r.Blockers, i, i+1)
		f.Feature.Settled = append(f.Feature.Settled, c)
		return
	}
	r.Blockers[i] += " The maintainer already refused a contest: it is a gap."
}

// settled returns the gaps that must not come back, as long as their proof is
// still there, and the text that tells the reader about them.
func (f *Flow) settled(dir string) (ids []string, text string) {
	for _, c := range f.Feature.Settled {
		if proven(dir, c) {
			ids = append(ids, c.ID)
			text += fmt.Sprintf("- %s Settled by %s: \"%s\"\n", c.Gap, c.File, c.Quote)
		}
	}
	if text != "" {
		text = "\n\nThe maintainer already settled the points below. Do not report them again, in any words. If a gap of yours is about the same point, put its ID in `settled`.\n" + text
	}
	return ids, text
}
