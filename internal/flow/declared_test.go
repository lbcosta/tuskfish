package flow

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/workspace"
)

const declaredTitle = "## Found on the way and not fixed\n\n"

// pullBody is the last text that went to the pull request.
func (b *bench) pullBody() string {
	b.t.Helper()
	body := ""
	for _, c := range *b.calls {
		if strings.Contains(c, declaredTitle) {
			body = c
		}
	}
	return body
}

func (b *bench) wantDeclared(want string) {
	b.t.Helper()
	_, after, _ := strings.Cut(b.pullBody(), declaredTitle)
	got, _, _ := strings.Cut(after, "\n<details>")
	if got != want {
		b.t.Errorf("want the section:\n%q\ngot:\n%q", want, got)
	}
}

func (b *bench) planDeclares(existing, leftOut []string) {
	b.cast["planner"] = func(string, string) any {
		p := goodPlan()
		p.ExistingDefects, p.LeftOut = existing, leftOut
		return p
	}
}

func (b *bench) builderDeclares(existing, open []string) {
	b.cast["builder"] = func(dir, _ string) any {
		b.write(dir, "app.go", goodCode)
		return built{Subject: "add numbers", ExistingDefects: existing, StillOpen: open}
	}
}

func TestAnExistingDefectReachesThePullRequest(t *testing.T) {
	b := approved(t)
	b.planDeclares([]string{"app.go reads money as a float."}, []string{"Editing comes later."})
	must(t, b.Run(t.Context()))
	b.wantDeclared("- **Existing defect** (Planner): app.go reads money as a float.\n- **Left open** (Planner): Editing comes later.\n")
}

func TestWhatTheBuilderLeftOpenReachesThePullRequest(t *testing.T) {
	b := approved(t)
	b.builderDeclares([]string{"app.go ignores overflow."}, []string{"No test for two large numbers."})
	must(t, b.Run(t.Context()))
	b.wantDeclared("- **Existing defect** (Builder, T-01): app.go ignores overflow.\n- **Left open** (Builder, T-01): No test for two large numbers.\n")
}

func TestADefectDeclaredTwiceAppearsOnce(t *testing.T) {
	b := approved(t)
	b.planDeclares([]string{"app.go reads money as a float."}, none)
	b.builderDeclares([]string{"App.go  reads money\nas a FLOAT."}, none)
	must(t, b.Run(t.Context()))
	b.wantDeclared("- **Existing defect** (Planner): app.go reads money as a float.\n")
}

func TestARefusedAttemptDeclaresNothing(t *testing.T) {
	b := approved(t)
	n := 0
	b.cast["builder"] = func(dir, _ string) any {
		if n++; n == 1 {
			return built{Subject: "x", ExistingDefects: []string{"From the refused attempt."}, StillOpen: []string{"Also refused."}}
		}
		b.write(dir, "app.go", goodCode)
		return built{Subject: "add numbers", ExistingDefects: none, StillOpen: []string{"From the accepted one."}}
	}
	must(t, b.Run(t.Context()))
	b.wantDeclared("- **Left open** (Builder, T-01): From the accepted one.\n")
}

func TestTheCodeReviewerReceivesWhatIsOpen(t *testing.T) {
	b := approved(t)
	b.planDeclares([]string{"app.go reads money as a float."}, none)
	b.builderDeclares(none, []string{"No test for two large numbers."})
	asked := ""
	b.cast["code-reviewer"] = func(_, request string) any {
		asked = request
		return divergence{[]codeGap{}, []unasked{}, []note{}}
	}
	must(t, b.Run(t.Context()))
	for _, want := range []string{
		"The agents declared the points below. Check in the code whether each one matters for a criterion. Do not trust them: they are only hints.",
		"app.go reads money as a float.", "No test for two large numbers.",
	} {
		if !strings.Contains(asked, want) {
			t.Errorf("the request lacks %q:\n%s", want, asked)
		}
	}
}

func TestAnOldStateHasNothingDeclared(t *testing.T) {
	b := approved(t)
	asked := ""
	b.cast["code-reviewer"] = func(_, request string) any {
		asked = request
		return divergence{[]codeGap{}, []unasked{}, []note{}}
	}
	must(t, b.Run(t.Context()))
	if strings.Contains(asked, "The agents declared") {
		t.Error("nothing was declared:", asked)
	}
	// The state as an earlier version wrote it: none of the new keys.
	text, err := workspace.Read(b.Feature.Dir, "state.json")
	must(t, err)
	var state map[string]any
	must(t, json.Unmarshal([]byte(text), &state))
	delete(state, "declared")
	delete(state, "shipped") // so that the pull request is written again
	old, ok := state["plan"].(map[string]any)
	if !ok {
		t.Fatal("no plan in the state")
	}
	delete(old, "existing_defects")
	delete(old, "left_out")
	raw, err := json.Marshal(state)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(b.Feature.Dir, "state.json"), raw, 0o600))
	f, err := b.store.Open(b.Feature.ID)
	must(t, err)
	b.Feature = f
	*b.calls = nil
	must(t, b.Run(t.Context()))
	b.wantDeclared("Nothing.\n")
}
