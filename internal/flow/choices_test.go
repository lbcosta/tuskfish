package flow

import (
	"slices"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/ask"
	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/plan"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

const (
	question   = "Notes that did not block. Space marks, Enter confirms, none is marked."
	saveNote   = "Test that a failed save leaves the old file as it is. If left as is: Nothing."
	decidedSay = "The maintainer already decided about the notes below. Do not repeat them, in any words."
	howToPick  = "To turn some of these into work: tuskfish notes 001"
	pickedSay  = "Done, because the maintainer picked it: " + saveNote
)

// noted is a bench where the Code Reviewer always leaves the same note. asked
// holds what each reader was asked, the last time.
func noted(t *testing.T) (b *bench, asked map[string]string) {
	t.Helper()
	b, asked = approved(t), map[string]string{}
	b.cast["code-reviewer"] = func(_, request string) any {
		asked["code-reviewer"] = request
		return divergence{[]codeGap{}, []unasked{}, []note{{Text: "Test that a failed save leaves the old file as it is.", Level: "recommended", IfLeftAsIs: "Nothing."}}}
	}
	quiet := b.cast["standards-reviewer"]
	b.cast["standards-reviewer"] = func(dir, request string) any {
		asked["standards-reviewer"] = request
		return quiet(dir, request)
	}
	builder := b.cast["builder"]
	b.cast["builder"] = func(dir, request string) any {
		if strings.Contains(request, "picked from the reviewers' notes") {
			asked["builder"] = request
			b.write(dir, "app.go", goodCode+"\n// The old file stays.\n")
			return built{Subject: "keep the old file", ExistingDefects: none, StillOpen: none}
		}
		return builder(dir, request)
	}
	return b, asked
}

// noteTasks are the tasks that came from the notes.
func (b *bench) noteTasks() []plan.Task {
	var out []plan.Task
	for _, t := range b.Feature.Tasks {
		if t.Origin == "notes" {
			out = append(out, t)
		}
	}
	return out
}

func (b *bench) convergenceNotes() []string {
	for _, s := range b.Feature.Stages {
		if s.Name == "convergence" {
			return s.Notes
		}
	}
	return nil
}

func TestAPickedNoteBecomesATask(t *testing.T) {
	b, asked := noted(t)
	b.Step = true
	// Eleven pauses, the list, and then as many pauses as the new task has.
	b.answers(append(append(slices.Repeat([]string{"yes"}, 11), "1"), slices.Repeat([]string{"yes"}, 20)...)...)
	must(t, b.Run(t.Context()))
	tasks := b.noteTasks()
	if len(tasks) != 1 || tasks[0].Type != "fix" || !strings.Contains(tasks[0].Goal, saveNote) ||
		!strings.HasPrefix(tasks[0].Goal, "Do what the maintainer picked from the reviewers' notes, without changing what the spec says:\n- ") {
		t.Fatalf("tasks: %+v\n%s", tasks, b.out)
	}
	if !strings.Contains(asked["builder"], saveNote) {
		t.Error("the Builder did not receive the note")
	}
	if n := strings.Count(b.out.String(), question); n != 1 {
		t.Errorf("the list appeared %d times", n)
	}
	if strings.Count(b.out.String(), "=== Verify, convergence: passed") != 2 {
		t.Error("Verify must run again:\n" + b.out.String())
	}
}

func TestARefusedNoteDoesNotComeBack(t *testing.T) {
	b, asked := noted(t)
	must(t, b.Run(t.Context()))
	b.answers("")
	must(t, b.PickNotes(t.Context()))
	want := []feature.Choice{{From: "Code Reviewer", Text: saveNote}}
	if !slices.Equal(b.Feature.Choices, want) || len(b.noteTasks()) != 0 {
		t.Fatalf("choices: %+v", b.Feature.Choices)
	}
	b.Feature.Verified = "" // read everything again
	must(t, b.Run(t.Context()))
	for _, reader := range []string{"code-reviewer", "standards-reviewer"} {
		if !strings.Contains(asked[reader], decidedSay) || !strings.Contains(asked[reader], saveNote) {
			t.Errorf("the %s was not told:\n%s", reader, asked[reader])
		}
	}
	if notes := b.convergenceNotes(); len(notes) != 0 {
		t.Error("the refused note came back:", notes)
	}
	b.out.Reset()
	b.answers("1")
	must(t, b.PickNotes(t.Context()))
	if strings.Contains(b.out.String(), question) {
		t.Error("nothing was left to choose:\n" + b.out.String())
	}
	ledger, err := workspace.Read(b.Feature.Dir, "ledger.jsonl")
	must(t, err)
	if !strings.Contains(ledger, `"kind":"notes"`) || !strings.Contains(ledger, `"refused":1`) {
		t.Error("the ledger lacks the choice")
	}
}

func TestEscLeavesTheNotesToDecide(t *testing.T) {
	b, _ := noted(t)
	must(t, b.Run(t.Context()))
	b.Ask = ask.New(strings.NewReader(""), b.out) // the input ends before an answer
	must(t, b.PickNotes(t.Context()))
	if len(b.Feature.Choices) != 0 {
		t.Error("nothing may be decided:", b.Feature.Choices)
	}
}

func TestNotesNeverAskInTheBackground(t *testing.T) {
	b, _ := noted(t)
	b.answers("1")
	must(t, b.Run(t.Context()))
	if strings.Contains(b.out.String(), question) || len(b.Feature.Choices) != 0 || len(b.noteTasks()) != 0 {
		t.Error("asked without the step by step mode:\n" + b.out.String())
	}
	if body := b.pullBody(); !strings.Contains(body, howToPick) {
		t.Error("the pull request does not say how to choose:\n" + body)
	}
}

func TestNotesAfterThePullRequest(t *testing.T) {
	b, _ := noted(t)
	must(t, b.Run(t.Context()))
	b.answers("1")
	*b.calls = (*b.calls)[:1] // keep that the pull request exists
	(*b.calls)[0] = "POST /repos/someone/app/pulls\n\n"
	must(t, b.PickNotes(t.Context()))
	must(t, b.Run(t.Context()))
	body := b.sent("PATCH /repos/someone/app/pulls/5")
	if b.Feature.PR != 5 || !strings.Contains(body, pickedSay) {
		t.Errorf("the same pull request must be updated: %d\n%s", b.Feature.PR, strings.Join(*b.calls, "\n"))
	}
	if strings.Contains(body, howToPick) {
		t.Error("nothing is left to choose:\n" + body)
	}
}

func TestPickedNotesDoNotCountAsAFailure(t *testing.T) {
	b, _ := noted(t)
	must(t, b.Run(t.Context()))
	b.answers("1")
	must(t, b.PickNotes(t.Context()))
	if len(b.noteTasks()) != 1 || b.Feature.VerifyLoops != 0 {
		t.Error(b.noteTasks(), b.Feature.VerifyLoops)
	}
}

func TestOnlyWhatAnAgentLeftIsOffered(t *testing.T) {
	b := approved(t)
	b.planDeclares([]string{"An old defect."}, []string{"Editing comes later."})
	b.cast["standards-reviewer"] = func(string, string) any {
		return standards{[]point{
			{Rule: "Mysterious Name", File: "app.go", Code: "func Sum(a, b string) (int, error) {", Problem: "The name says little.", Suggestion: "Rename."},
			{Rule: "Mysterious Name", File: "app.go", Code: "not there", Problem: "Invented.", Suggestion: "No."},
		}}
	}
	must(t, b.Run(t.Context()))
	b.out.Reset()
	b.answers("")
	must(t, b.PickNotes(t.Context()))
	shown := b.out.String()
	for _, want := range []string{"The name says little.", "Standards Reviewer", "Editing comes later.", "Planner, left open"} {
		if !strings.Contains(shown, want) {
			t.Errorf("the list lacks %q:\n%s", want, shown)
		}
	}
	for _, not := range []string{"An old defect.", "A script dropped", "Invented"} {
		if strings.Contains(shown, not) {
			t.Errorf("the list has %q:\n%s", not, shown)
		}
	}
}
