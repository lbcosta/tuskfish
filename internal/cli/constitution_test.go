package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/ask"
	"github.com/lbcosta/tuskfish/internal/flow"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// interviewed is a draft with a text and a conversation.
func interviewed(t *testing.T) flow.Draft {
	t.Helper()
	top := t.TempDir()
	must(t, workspace.Write(top, "constitution/interview/.claude/projects/work/one.jsonl", "{}"))
	must(t, workspace.Write(top, "constitution/work/constitution.md", "Be simple."))
	return flow.Draft{Dir: filepath.Join(top, "constitution")}
}

func answering(answer string) (*CLI, *bytes.Buffer) {
	var out bytes.Buffer
	return &CLI{Ask: ask.New(strings.NewReader(answer), &out), Out: &out}, &out
}

func TestSettleTheConstitution(t *testing.T) {
	for _, c := range []struct {
		name, answer string
		saved        bool
	}{{"approved", "yes\n", true}, {"refused", "no\n", false}, {"terminal closed", "", false}} {
		t.Run(c.name, func(t *testing.T) {
			d, project := interviewed(t), t.TempDir()
			cli, out := answering(c.answer)
			err := cli.settle(project, d, []string{"constitution.md"})
			if (err == nil) != c.saved {
				t.Error(err)
			}
			if !c.saved && (err == nil || !strings.Contains(err.Error(), "To go back to it: tuskfish chat constitution")) {
				t.Error("a refusal must say how to go back:", err)
			}
			if !strings.Contains(out.String(), "Be simple.") {
				t.Error("the text must be shown before the question")
			}
			if _, err := os.Stat(filepath.Join(project, "constitution.md")); (err == nil) != c.saved {
				t.Error("in the project:", err)
			}
			if d.Exists() == c.saved {
				t.Error("the draft must stay until the approval, and only until then")
			}
		})
	}
}

func TestNothingToSettleKeepsTheConversation(t *testing.T) {
	d := interviewed(t)
	cli, _ := answering("")
	must(t, cli.settle(t.TempDir(), d, nil))
	if !d.Exists() {
		t.Error("the conversation was lost")
	}
}

func TestGoBackToTheInterview(t *testing.T) {
	d := interviewed(t)
	cli, _ := answering("1\n2\n\n2\nyes\n")
	must(t, cli.goBack(d))
	if !d.Exists() {
		t.Fatal("the draft was lost")
	}
	if err := cli.goBack(d); err == nil || !d.Exists() {
		t.Fatal("Enter deleted the draft")
	}
	must(t, cli.goBack(d))
	if d.Exists() {
		t.Error("the draft should be gone")
	}
	must(t, cli.goBack(d)) // nothing to ask: the input has ended
}

func TestTheConstitutionConversationIsKept(t *testing.T) {
	d := interviewed(t)
	c, _ := answering("yes\n")
	must(t, c.settle(t.TempDir(), d, []string{"constitution.md"}))
	kept, err := filepath.Glob(filepath.Join(filepath.Dir(d.Dir), "constitution-conversations", "*", "one.jsonl"))
	must(t, err)
	if len(kept) != 1 || d.Exists() {
		t.Fatal("kept:", kept, "the draft is still there:", d.Exists())
	}
	if b, err := os.ReadFile(kept[0]); err != nil || string(b) != "{}" {
		t.Error(string(b), err)
	}

	d = interviewed(t)
	c, _ = answering("2\nyes\n")
	must(t, c.goBack(d))
	if _, err := os.Stat(filepath.Join(filepath.Dir(d.Dir), "constitution-conversations")); !os.IsNotExist(err) {
		t.Error("what the maintainer asked to delete was copied:", err)
	}
}
