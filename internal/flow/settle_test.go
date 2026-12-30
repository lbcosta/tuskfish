package flow

import (
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/workspace"
)

// gapped checks the spec with a reader that reports one gap and the notes, and
// then lets the settling session answer.
func (b *bench) gapped(answer settlements, notes ...note) (applied []settlement, ask []ownerQuestion) {
	b.t.Helper()
	b.cast["spec-reviewer"] = func(string, string) any {
		got := oneGap("")
		got.Notes = append(got.Notes, notes...)
		return got
	}
	b.wantStop(b.Check(b.t.Context(), false), "negative", "chat")
	b.cast[""] = func(string, string) any { return answer }
	applied, ask, err := b.settleByProof(b.t.Context())
	must(b.t, err)
	return applied, ask
}

func (b *bench) specText() string {
	b.t.Helper()
	text, err := workspace.Read(b.Feature.Tree, b.Feature.Spec())
	must(b.t, err)
	return text
}

func proofOf(point, old, text string) settlement {
	return settlement{Point: point, File: "spec.md", Old: old, New: text, Source: "constitution.md", Quote: "Be simple.", Why: "A constituição já responde."}
}

func answering(s ...settlement) settlements {
	return settlements{Settled: s, Ask: []ownerQuestion{}}
}

const (
	oldWords = "1 and 2 give 3."
	newWords = "1 and 2 give 3, and -1 is accepted."
)

// wantUnsettled is a case where nothing changes and the gap goes to the maintainer.
func wantUnsettled(t *testing.T, s settlement) {
	t.Helper()
	t.Run(s.File+" "+s.Old, func(t *testing.T) {
		b := newBench(t)
		applied, ask := b.gapped(answering(s))
		if len(applied) != 0 || len(ask) != 1 || !strings.Contains(ask[0].Text, "And negative numbers?") {
			t.Errorf("%+v: applied %v, asked %v", s, applied, ask)
		}
		if b.specText() != goodSpec || len(b.Feature.SpecReview.Blockers) != 1 {
			t.Errorf("%+v: the spec or the gaps changed", s)
		}
	})
}

func TestAGapWithProofIsSettled(t *testing.T) {
	b := newBench(t)
	var saw, command string
	b.cast["watch"] = func(c, _ string) any { command = c; return nil }
	b.cast["spec-reviewer"] = func(string, string) any { return oneGap("") }
	b.wantStop(b.Check(t.Context(), false), "negative", "chat")
	b.cast[""] = func(dir, request string) any {
		saw = request
		if _, err := workspace.Read(dir, b.Feature.Spec()); err != nil {
			t.Error("the session needs the spec that the reader saw:", err)
		}
		return answering(proofOf("GAP-01", oldWords, newWords))
	}
	applied, ask, err := b.settleByProof(t.Context())
	must(t, err)
	if len(applied) != 1 || len(ask) != 0 || !strings.Contains(b.specText(), newWords) || len(b.Feature.SpecReview.Blockers) != 0 {
		t.Error(applied, ask, b.specText(), b.Feature.SpecReview.Blockers)
	}
	for _, want := range []string{"Be simple.", "GAP-01 (AC-01): And negative numbers?", "When in doubt, ask."} {
		if !strings.Contains(saw, want) {
			t.Errorf("the request lacks %q:\n%s", want, saw)
		}
	}
	for _, want := range []string{"--model " + b.Config.Models["planner"].Model, "--tools Read,Glob,Grep "} {
		if !strings.Contains(command, want) {
			t.Error("the command lacks", want, command)
		}
	}
	if strings.Contains(command, "--agent") {
		t.Error("the session has no agent name:", command)
	}
	b.wantRecord("settle", `"settled":1`, `"refused":0`, `"asked":0`)
}

func TestAGapWithoutProofGoesToTheMaintainer(t *testing.T) {
	s := proofOf("GAP-01", oldWords, newWords)
	s.Quote = "Accept negative numbers."
	wantUnsettled(t, s)
}

func TestAnEditThatDoesNotFitGoesToTheMaintainer(t *testing.T) {
	wantUnsettled(t, proofOf("GAP-01", "words that are not there", newWords))
	wantUnsettled(t, proofOf("GAP-01", "AC-0", newWords)) // there twice
	wantUnsettled(t, proofOf("GAP-01", "", newWords))
	wantUnsettled(t, proofOf("GAP-01", oldWords, oldWords)) // changes nothing
}

func TestOnlyTheSpecFilesCanChange(t *testing.T) {
	for _, file := range []string{"constitution.md", "app.go", "../spec.md", "specs/000-old/spec.md"} {
		s := proofOf("GAP-01", "Be simple.", "Be complex.")
		s.File = file
		wantUnsettled(t, s)
	}
}

func TestTheProofCannotComeFromTheEditItself(t *testing.T) {
	s := proofOf("GAP-01", oldWords, newWords)
	s.Source, s.Quote = "spec.md", "-1 is accepted"
	wantUnsettled(t, s)
}

func TestRecommendedNotesFollowTheSameRule(t *testing.T) {
	b := newBench(t)
	b.file(glossary, "# Glossary\n\n**Sum**: Two numbers together.\n_Avoid_: add\n")
	s := proofOf("REC-01", "adding now works.", "a sum now works.")
	s.Source, s.Quote = "GLOSSARY.md", "_Avoid_: add"
	gap := proofOf("GAP-01", oldWords, newWords)
	gap.Quote = "nowhere"
	applied, ask := b.gapped(answering(s, gap), note{Text: "The spec uses a word to avoid.", Level: "recommended", IfLeftAsIs: "Two names."})
	if len(applied) != 1 || len(ask) != 1 || len(b.Feature.SpecReview.Recommended) != 0 || !strings.Contains(b.specText(), "a sum now works.") {
		t.Error(applied, ask, b.Feature.SpecReview.Recommended, b.specText())
	}
}

func TestASettledSpecIsCheckedAgain(t *testing.T) {
	b := newBench(t)
	b.file(glossary, "# Glossary\n")
	term := proofOf("REC-01", "# Glossary", "# Terms")
	term.File = "GLOSSARY.md"
	broken := proofOf("GAP-01", "Goal:", "Aim:")
	applied, ask := b.gapped(answering(term, broken), note{Text: "Rename.", Level: "recommended", IfLeftAsIs: "Nothing."})
	if len(applied) != 0 || len(ask) != 2 || b.specText() != goodSpec {
		t.Error(applied, ask, b.specText())
	}
	if text, _ := workspace.Read(b.Feature.Tree, glossary); text != "# Glossary\n" {
		t.Error("every swap of the round is undone:", text)
	}
}

func TestAPointThatIsAskedOrForgottenGoesToTheMaintainer(t *testing.T) {
	b := newBench(t)
	answer := answering(proofOf("GAP-01", oldWords, newWords), proofOf("GAP-09", "Goal: add", "Goal: sum"))
	answer.Ask = []ownerQuestion{{Point: "GAP-01", Text: "Números negativos?"}}
	applied, ask := b.gapped(answer, note{Text: "Rename.", Level: "recommended", IfLeftAsIs: "Nothing."})
	if len(applied) != 0 || len(ask) != 2 || ask[0].Text != "Números negativos?" || !strings.Contains(ask[1].Text, "Rename.") || b.specText() != goodSpec {
		t.Error(applied, ask)
	}
}

func TestAnInvalidAnswerSettlesNothing(t *testing.T) {
	b := newBench(t)
	b.cast["spec-reviewer"] = func(string, string) any { return oneGap("") }
	b.wantStop(b.Check(t.Context(), false), "negative", "chat")
	calls := 0
	b.cast[""] = func(string, string) any { calls++; return "not an answer" }
	applied, ask, err := b.settleByProof(t.Context())
	must(t, err)
	if calls != 2 || len(applied) != 0 || len(ask) != 1 || b.specText() != goodSpec {
		t.Error(calls, applied, ask)
	}
}

// wantRecord looks for one line of the ledger of that kind with those words.
func (b *bench) wantRecord(kind string, words ...string) {
	b.t.Helper()
	ledger, err := workspace.Read(b.Feature.Dir, "ledger.jsonl")
	must(b.t, err)
	for line := range strings.Lines(ledger) {
		if !strings.Contains(line, `"kind":"`+kind+`"`) {
			continue
		}
		for _, w := range words {
			if !strings.Contains(line, w) {
				b.t.Errorf("the record %s lacks %s: %s", kind, w, line)
			}
		}
		return
	}
	b.t.Error("no record of kind", kind)
}
