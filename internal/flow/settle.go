package flow

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/lbcosta/tuskfish/internal/agent"
	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/spec"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

// settlements is what the session proposes. It never writes a file: a script
// applies each swap, and only with a proof that it can find.
type settlements struct {
	Settled []settlement    `json:"settled" doc:"Only what a file of the project already answers."`
	Ask     []ownerQuestion `json:"ask" doc:"What only the maintainer can answer."`
}

type settlement struct {
	Point  string `json:"point" doc:"ID of the gap, such as GAP-01, or of the note, such as REC-01."`
	File   string `json:"file" doc:"spec.md, diagrams.md or GLOSSARY.md: the file to change."`
	Old    string `json:"old" doc:"The words to replace, copied exactly. They must appear once in that file."`
	New    string `json:"new" doc:"The words that take their place."`
	Source string `json:"source" doc:"The file that already answers it: constitution.md, AGENTS.md, GLOSSARY.md, the spec or a code file."`
	Quote  string `json:"quote" doc:"The words of that file that answer it, copied exactly."`
	Why    string `json:"why" doc:"In Brazilian Portuguese, one short sentence for the maintainer."`
}

type ownerQuestion struct {
	Point string `json:"point"`
	Text  string `json:"text" doc:"In Brazilian Portuguese: the question, with the options and the one you recommend."`
}

// openPoint is a gap or a recommended note that waits for an answer.
type openPoint struct{ id, text string }

func (f *Flow) openPoints() []openPoint {
	r := f.Feature.SpecReview
	if r == nil {
		return nil
	}
	var out []openPoint
	for _, b := range r.Blockers {
		id, _, _ := strings.Cut(b, " ")
		out = append(out, openPoint{id, b})
	}
	for i, n := range r.Recommended {
		out = append(out, openPoint{fmt.Sprintf("REC-%02d", i+1), n})
	}
	return out
}

// settlingRound is what a script made of one proposal.
type settlingRound struct {
	applied []settlement
	ask     []ownerQuestion
	closed  []openPoint // the points that the swaps answer
	refused int         // points whose proposal the script refused
}

// settleByProof settles what a file of the project already answers, and returns
// the swaps it made and what is left for the maintainer.
func (f *Flow) settleByProof(ctx context.Context) ([]settlement, []ownerQuestion, error) {
	points := f.openPoints()
	if len(points) == 0 {
		return nil, nil, nil
	}
	dir, remove, err := f.readerCopy(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer remove() // the proofs are looked for in it, before any swap
	got, err := f.askToSettle(ctx, dir, points)
	if err != nil {
		return nil, nil, err
	}
	before, err := f.specTexts()
	if err != nil {
		return nil, nil, err
	}
	round, after := f.judgeSwaps(dir, points, got, before)
	if err := f.writeSwaps(&round, points, before, after); err != nil {
		return nil, nil, err
	}
	return round.applied, round.ask, f.keepSettled(round)
}

// askToSettle opens the session. An answer that stays invalid settles nothing.
func (f *Flow) askToSettle(ctx context.Context, dir string, points []openPoint) (settlements, error) {
	project, err := rules(dir)
	if err != nil {
		return settlements{}, err
	}
	var list []string
	for _, p := range points {
		if strings.HasPrefix(p.id, "REC-") {
			list = append(list, p.id+": "+p.text)
		} else {
			list = append(list, p.text)
		}
	}
	request := project + "\nThe spec of this feature is in " + f.Feature.Spec() + ". A reader left the points below open.\n\n" + bullets(list) + "\n" + prompt("settle.md")
	s := f.session("", "settle", dir, request)
	s.Model, s.ReadOnly, s.Tools = f.Config.Models["planner"], []string{"."}, []string{"Read", "Glob", "Grep"}
	f.say("Looking for what the project already answers...")
	got, _, err := agent.Ask[settlements](ctx, f.Agents, s)
	if _, invalid := errors.AsType[agent.InvalidError](err); invalid {
		return settlements{}, nil
	}
	return got, err
}

// specName is the path of a file that the approval of the spec covers, or empty.
func (f *Flow) specName(name string) string {
	for _, full := range []string{f.Feature.Spec(), f.Feature.Folder() + "/diagrams.md", glossary} {
		if name == full || name == full[strings.LastIndex(full, "/")+1:] {
			return full
		}
	}
	return ""
}

// specTexts reads the files that a swap may change.
func (f *Flow) specTexts() (map[string]string, error) {
	out := map[string]string{}
	for _, name := range []string{"spec.md", "diagrams.md", glossary} {
		full := f.specName(name)
		text, err := workspace.Read(f.Feature.Tree, full)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out[full] = text
	}
	return out, nil
}

// judgeSwaps applies to a copy of the texts every swap that passes. A point
// that does not pass, or that nobody answered, becomes a question.
func (f *Flow) judgeSwaps(dir string, points []openPoint, got settlements, before map[string]string) (settlingRound, map[string]string) {
	var round settlingRound
	texts := maps.Clone(before)
	for _, p := range points {
		asked := slices.IndexFunc(got.Ask, func(q ownerQuestion) bool { return q.Point == p.id })
		swaps := slices.DeleteFunc(slices.Clone(got.Settled), func(s settlement) bool { return s.Point != p.id })
		if asked < 0 && len(swaps) > 0 {
			if next, ok := f.swapped(dir, texts, swaps); ok {
				texts = next
				round.applied, round.closed = append(round.applied, swaps...), append(round.closed, p)
				continue
			}
			round.refused++
		}
		text := p.text
		if asked >= 0 && strings.TrimSpace(got.Ask[asked].Text) != "" {
			text = got.Ask[asked].Text
		}
		round.ask = append(round.ask, ownerQuestion{Point: p.id, Text: text})
	}
	return round, texts
}

// swapped makes all the swaps of one point, or none.
func (f *Flow) swapped(dir string, texts map[string]string, swaps []settlement) (map[string]string, bool) {
	next := maps.Clone(texts)
	for _, s := range swaps {
		file := f.specName(s.File)
		source := f.specName(s.Source)
		if source == "" {
			source = s.Source
		}
		text, ok := next[file]
		if !ok || !once(text, s.Old) || s.New == s.Old || !quoted(dir, source, s.Quote) {
			return nil, false
		}
		next[file] = strings.Replace(text, s.Old, s.New, 1)
	}
	return next, true
}

// once says whether the words are in the text in one place only.
func once(text, words string) bool {
	i := strings.Index(text, words)
	return words != "" && i >= 0 && i == strings.LastIndex(text, words)
}

// writeSwaps saves the new texts, unless the spec no longer passes the check by
// script: then every swap of the round is dropped.
func (f *Flow) writeSwaps(round *settlingRound, points []openPoint, before, after map[string]string) error {
	if len(round.applied) == 0 {
		return nil
	}
	if len(spec.Parse(after[f.Feature.Spec()]).Problems(f.Config.Spec.MaxCriteria)) > 0 {
		round.refused += len(round.closed)
		for _, p := range round.closed {
			round.ask = append(round.ask, ownerQuestion{Point: p.id, Text: p.text})
		}
		slices.SortStableFunc(round.ask, func(a, b ownerQuestion) int { return pointOrder(points, a.Point) - pointOrder(points, b.Point) })
		round.applied, round.closed = nil, nil
		return nil
	}
	// What the maintainer read last has to be kept before it changes.
	if err := f.ensureRead(); err != nil {
		return err
	}
	for name, text := range after {
		if text == before[name] {
			continue
		}
		if err := workspace.Write(f.Feature.Tree, name, text); err != nil {
			return err
		}
	}
	return nil
}

func pointOrder(points []openPoint, id string) int {
	return slices.IndexFunc(points, func(p openPoint) bool { return p.id == id })
}

// keepSettled takes the answered points off the review and records the round.
func (f *Flow) keepSettled(round settlingRound) error {
	r := f.Feature.SpecReview
	for _, p := range round.closed {
		same := func(line string) bool { return line == p.text }
		if strings.HasPrefix(p.id, "REC-") {
			r.Recommended = slices.DeleteFunc(r.Recommended, same)
		} else {
			r.Blockers = slices.DeleteFunc(r.Blockers, same)
		}
	}
	for _, s := range round.applied {
		f.Feature.Swaps = append(f.Feature.Swaps, feature.Swap{File: f.specName(s.File), Old: s.Old, New: s.New, Source: s.Source, Why: s.Why})
	}
	if err := f.Feature.Save(); err != nil {
		return err
	}
	return f.Feature.Record("settle", map[string]any{"settled": len(round.closed), "refused": round.refused, "asked": len(round.ask)})
}
