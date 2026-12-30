package flow

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

// interviews plays the reopened interview: it keeps what it was told and the
// questions it found, and then does what the case needs.
type interviews struct {
	said      []string
	questions []string
	then      func()
}

func (b *bench) interviewer() *interviews {
	i := &interviews{}
	b.Reopen = func(_ context.Context, say string) error {
		i.said = append(i.said, say)
		text, _ := workspace.Read(ReviewDir(b.Feature), questionsFile)
		i.questions = append(i.questions, text)
		if i.then != nil {
			i.then()
		}
		return nil
	}
	return i
}

// gapReader reports one gap and nothing else, and counts its readings.
func (b *bench) gapReader() *int {
	calls := new(int)
	b.cast["spec-reviewer"] = func(string, string) any {
		*calls++
		return oneGap("")
	}
	return calls
}

// settler answers the settling session with these, one answer for each call,
// and then asks about everything.
func (b *bench) settler(answers ...settlements) *int {
	calls := new(int)
	b.cast[""] = func(string, string) any {
		*calls++
		if *calls <= len(answers) {
			return answers[*calls-1]
		}
		return answering()
	}
	return calls
}

func settledOnce() settlements { return answering(proofOf("GAP-01", oldWords, newWords)) }

func (b *bench) wantScreen(want ...string) {
	b.t.Helper()
	for _, w := range want {
		if !strings.Contains(b.out.String(), w) {
			b.t.Errorf("the screen lacks %q:\n%s", w, b.out)
		}
	}
}

func TestNextStepOfTheCheck(t *testing.T) {
	t.Parallel()
	for want, s := range map[step][]situation{
		askStep:    {{waiting: true}, {waiting: true, current: true, fresh: true, open: 1}},
		readStep:   {{}, {settled: true, open: 2}},
		settleStep: {{current: true, fresh: true, open: 1}},
		endStep:    {{current: true, fresh: true}, {current: true, open: 1}, {current: true, fresh: true, settled: true, open: 1}},
	} {
		for _, one := range s {
			if got := nextStep(one); got != want {
				t.Errorf("%+v: %v, want %v", one, got, want)
			}
		}
	}
}

func TestChatEndsInACheck(t *testing.T) {
	b := newBench(t)
	must(t, b.AfterInterview(t.Context(), false))
	b.wantScreen("✓ Spec 001 passed", "Approve:", "tuskfish approve 001")
	if b.Feature.SpecReview == nil {
		t.Error("nobody read the spec")
	}
}

func TestChatWithoutASpecStops(t *testing.T) {
	b := newBench(t)
	must(t, workspace.Remove(b.Feature.Tree, b.Feature.Spec()))
	b.cast["spec-reviewer"] = nil
	must(t, b.AfterInterview(t.Context(), false))
	b.wantScreen("The spec was not written yet. To go on: tuskfish chat 001")
}

func TestABrokenSpecDoesNotReopen(t *testing.T) {
	b := newBench(t)
	i := b.interviewer()
	b.answers("yes")
	b.writeSpec(strings.Replace(goodSpec, "Goal:", "Aim:", 1))
	b.wantStop(b.AfterInterview(t.Context(), false), "Goal", "chat")
	if len(i.said) != 0 {
		t.Error("the maintainer may have left in the middle on purpose")
	}
}

// The lock: a swap that the maintainer has not seen never gets approved.
func TestTheMaintainerSeesWhatChanged(t *testing.T) {
	b := newBench(t)
	calls := 0
	b.cast["spec-reviewer"] = func(string, string) any {
		calls++
		if calls == 1 {
			return oneGap("")
		}
		return specGaps{Blockers: []specGap{}, Notes: []note{}}
	}
	b.settler(settledOnce())
	must(t, b.AfterInterview(t.Context(), false))
	seen := []string{
		"What changed since you last read it", "- - AC-01 (US-01, functional): " + oldWords,
		"+ - AC-01 (US-01, functional): " + newWords, "A constituição já responde.", "constitution.md",
	}
	b.wantScreen(seen...)
	if calls != 2 {
		t.Error("a changed spec is read again:", calls)
	}
	b.out.Reset()
	b.answers("no")
	b.wantStop(b.Approve(t.Context()), "not approved", "chat")
	b.wantScreen(seen...)
	out := b.out.String()
	if strings.Index(out, "What changed") > strings.Index(out, "do you approve it") {
		t.Error("the difference comes before the question:", out)
	}
	b.answers("yes")
	must(t, b.Approve(t.Context()))
	if len(b.Feature.Swaps) != 0 {
		t.Error("an approved swap was read")
	}
}

// A second interview must not hide the swaps of the first.
func TestAnotherInterviewDoesNotHideASwap(t *testing.T) {
	b := newBench(t)
	b.gapReader()
	b.settler(settledOnce())
	must(t, b.AfterInterview(t.Context(), false))
	b.out.Reset()
	_ = b.AfterInterview(t.Context(), false)
	b.wantScreen("+ - AC-01 (US-01, functional): "+newWords, "A constituição já responde.")
}

func TestNothingChanged(t *testing.T) {
	b := newBench(t)
	must(t, b.AfterInterview(t.Context(), false))
	b.wantScreen("Nothing changed since you last read it.")
}

func TestQuestionsReopenTheInterview(t *testing.T) {
	b := newBench(t)
	reads := b.gapReader()
	b.settler()
	i := b.interviewer()
	i.then = func() {
		b.writeSpec(strings.Replace(goodSpec, oldWords, newWords, 1))
		b.cast["spec-reviewer"] = func(string, string) any { return specGaps{Blockers: []specGap{}, Notes: []note{}} }
	}
	b.answers("") // Enter means yes
	must(t, b.AfterInterview(t.Context(), false))
	b.wantScreen("The Spec Reviewer raised 1 point(s) that only you can answer. Go back to the interview now?", "✓ Spec 001 passed")
	if *reads != 1 || len(i.said) != 1 || !strings.Contains(i.said[0], "/review/questions.md") {
		t.Error(*reads, i.said)
	}
	want := "# Questions for the maintainer\n\n- GAP-01: GAP-01 (AC-01): And negative numbers? Suggestion: Accept.\n"
	if i.questions[0] != want {
		t.Errorf("questions.md has only the questions: %q", i.questions[0])
	}
	if _, err := workspace.Read(ReviewDir(b.Feature), questionsFile); err == nil || len(b.Feature.Questions) != 0 {
		t.Error("an answered question stays")
	}
}

func TestAnInterviewThatChangesNothingDoesNotAskAgain(t *testing.T) {
	b := newBench(t)
	b.gapReader()
	calls := b.settler()
	i := b.interviewer()
	b.answers("yes")
	b.wantStop(b.AfterInterview(t.Context(), false), "negative", "chat")
	if len(i.said) != 1 || *calls != 1 {
		t.Error(i.said, *calls)
	}
}

func TestSayingNoKeepsTheQuestions(t *testing.T) {
	b := newBench(t)
	reads := b.gapReader()
	calls := b.settler(answering(proofOf("REC-01", "adding now works.", "a sum now works.")))
	b.cast["spec-reviewer"] = func(string, string) any {
		*reads++
		got := oneGap("")
		got.Notes = []note{{Text: "Say sum.", Level: "recommended", IfLeftAsIs: "Two names."}}
		return got
	}
	i := b.interviewer()
	b.answers("no")
	b.wantStop(b.AfterInterview(t.Context(), false), "negative", "chat")
	b.wantScreen("+ For the user: a sum now works.", "tuskfish chat 001")
	if len(i.said) != 0 || len(b.Feature.Questions) != 1 {
		t.Fatal(i.said, b.Feature.Questions)
	}
	text, err := workspace.Read(ReviewDir(b.Feature), questionsFile)
	if err != nil || !strings.Contains(text, "And negative numbers?") {
		t.Fatal("the next interview finds them:", text, err)
	}
	b.out.Reset()
	b.answers("")
	b.wantStop(b.AfterInterview(t.Context(), true), "negative", "chat") // that interview had them
	if *calls != 1 || *reads != 1 || len(b.Feature.Questions) != 0 || strings.Contains(b.out.String(), "only you can answer") {
		t.Error("nobody is called again for the same text:", *calls, *reads, b.out)
	}
}

func TestTheReaderNeverReadsMoreThanTheLimit(t *testing.T) {
	b := newBench(t)
	reads := b.gapReader()
	calls := b.settler(settledOnce(), answering(proofOf("GAP-02", newWords, oldWords)), answering(proofOf("GAP-03", oldWords, newWords)))
	b.interviewer()
	b.answers("yes", "yes", "yes")
	must(t, b.AfterInterview(t.Context(), false))
	if *reads != b.Config.Goldfish.MaxRounds || *calls != b.Config.Goldfish.MaxRounds {
		t.Error(*reads, *calls)
	}
}

func TestCheckStillWorksAlone(t *testing.T) {
	b := newBench(t)
	b.gapReader()
	b.settler(settledOnce())
	i := b.interviewer()
	b.answers("yes")
	i.then = func() { b.writeSpec(b.specText() + "\nby hand\n") }
	_ = b.Check(t.Context(), false)
	b.wantScreen("+ - AC-01 (US-01, functional): " + newWords)
}

func TestNotesThatAreLeftAreOfferedOnce(t *testing.T) {
	b := newBench(t)
	b.cast["spec-reviewer"] = func(_, request string) any {
		got := specGaps{Blockers: []specGap{}, Notes: []note{
			{Text: "Shorter name.", Level: "optional", IfLeftAsIs: "Nothing."},
			{Text: "Longer goal.", Level: "optional", IfLeftAsIs: "Nothing."},
		}}
		if strings.Contains(request, "The maintainer already decided") && !strings.Contains(request, "Longer goal.") {
			t.Error(request)
		}
		return got
	}
	i := b.interviewer()
	b.answers("1", "yes") // picks the first, and goes back to the interview
	must(t, b.AfterInterview(t.Context(), false))
	if len(i.questions) != 1 || !strings.Contains(i.questions[0], "Shorter name.") || strings.Contains(i.questions[0], "Longer goal.") {
		t.Fatal(i.questions)
	}
	if n := strings.Count(b.out.String(), notesQuestion); n != 1 {
		t.Error("offered", n, "times")
	}
	refused := feature.Choice{From: "Spec Reviewer", Text: "Longer goal." + leftAsIs + "Nothing."}
	if len(b.Feature.Choices) != 1 || b.Feature.Choices[0] != refused || len(b.Feature.SpecReview.Optional) != 0 {
		t.Error(b.Feature.Choices, b.Feature.SpecReview.Optional)
	}
	b.writeSpec(goodSpec + "\nchanged\n")
	must(t, b.Check(t.Context(), false))
	for _, n := range b.Feature.SpecReview.Optional {
		if strings.Contains(n, "Longer goal.") {
			t.Error("a refused note came back")
		}
	}
}

func TestTheDrawStillTurnsTheReaderOff(t *testing.T) {
	b := newBench(t)
	b.Feature.SkipReview = true
	b.cast["spec-reviewer"] = nil
	b.cast[""] = func(string, string) any { t.Error("nothing was read, so nothing is settled"); return nil }
	b.interviewer()
	must(t, b.AfterInterview(t.Context(), false))
	b.wantScreen("The Spec Reviewer is off for this feature, by the draw.")
}

func TestReopenedInterviewContinuesWithTheText(t *testing.T) {
	b := newBench(t)
	var command string
	b.cast["watch"] = func(c, _ string) any { command = c; return nil }
	home := filepath.Join(b.Feature.Dir, "interview")
	must(t, os.MkdirAll(home, 0o700))
	b.write(home, ".claude/projects/work/one.jsonl", "{}")
	in := Interview{Docker: b.cast, Logins: b.Agents.Logins, Config: b.Config}
	must(t, in.Spec(t.Context(), b.Feature, ReopenText))
	if !strings.HasSuffix(command, "--continue "+ReopenText) {
		t.Error(command)
	}
}

func TestASwapThatWasWrittenOverIsNotListed(t *testing.T) {
	b := newBench(t)
	b.gapReader()
	b.settler(settledOnce())
	must(t, b.AfterInterview(t.Context(), false))
	b.writeSpec(goodSpec)
	b.out.Reset()
	_ = b.Check(t.Context(), false)
	if strings.Contains(b.out.String(), "A constituição já responde.") {
		t.Error("the words are gone, so there is nothing to explain:", b.out)
	}
}

func TestNotesLeftAsideAreNotCalledNoNote(t *testing.T) {
	b := newBench(t)
	b.cast["spec-reviewer"] = func(string, string) any {
		return specGaps{Blockers: []specGap{}, Notes: []note{{Text: "Shorter name.", Level: "optional", IfLeftAsIs: "Nothing."}}}
	}
	b.interviewer()
	b.answers("", "yes")
	must(t, b.AfterInterview(t.Context(), false))
	if out := b.out.String(); !strings.Contains(out, "no gap, 1 note that you left aside.") || strings.Contains(out, "no note") {
		t.Error(out)
	}
}
