package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// old is a workflow.yaml of a tuskfish that called the reviewers "goldfish",
// with what a maintainer adds to it: comments, blank lines and chosen models.
func old(t *testing.T) (before, after string) {
	t.Helper()
	after = template(t)
	for agent, model := range map[string]string{"spec-reviewer": "gemini-a", "plan-reviewer": "gemini-b", "code-reviewer": "gemini-c", "standards-reviewer": "gemini-d"} {
		after = strings.Replace(after, "  "+agent+": { model: choose-one }", "  "+agent+": { model: "+model+" } # my choice", 1)
	}
	after += "\n# nothing below the models\n"
	before = strings.NewReplacer(
		"  spec-reviewer:", "  goldfish-spec:", "  plan-reviewer:", "  goldfish-analyze:",
		"  code-reviewer:", "  goldfish-converge:", "  standards-reviewer:", "  goldfish-standards:",
	).Replace(after)
	if before == after {
		t.Fatal("the template changed, fix the test")
	}
	return before, after
}

func TestUpgradeRenamesTheReviewers(t *testing.T) {
	before, want := old(t)
	got, changes := Upgrade(before)
	if got != want {
		t.Errorf("only the four names change:\n%s", got)
	}
	if len(changes) != 4 || changes[0] != "models: goldfish-spec is now spec-reviewer" {
		t.Error(changes)
	}
	c, err := Parse([]byte(got))
	if err != nil || c.Models["code-reviewer"].Model != "gemini-c" || c.Goldfish.MaxRounds != 2 {
		t.Error(err, c.Models)
	}
}

func TestUpgradeLeavesANewFileAlone(t *testing.T) {
	_, current := old(t)
	// An old name outside the models is not a setting of an agent.
	for _, text := range []string{current, current + "other:\n  goldfish-spec: 1\n", strings.ReplaceAll(current, "\n", "\r\n")} {
		if got, changes := Upgrade(text); got != text || len(changes) != 0 {
			t.Error(changes, got)
		}
	}
}

func TestUpgradeTwice(t *testing.T) {
	before, _ := old(t)
	once, _ := Upgrade(before)
	if twice, changes := Upgrade(once); twice != once || len(changes) != 0 {
		t.Error(changes, twice)
	}
}

func load(t *testing.T, text string) error {
	t.Helper()
	path := filepath.Join(t.TempDir(), File)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path)
	return err
}

func TestOldFileSaysHowToUpgrade(t *testing.T) {
	before, _ := old(t)
	err := load(t, before)
	if !errors.Is(err, ErrOld) || err.Error() != "this project was created by an older tuskfish. Run: tuskfish upgrade" {
		t.Error(err)
	}
	if _, err := Parse([]byte(before)); err == nil {
		t.Error("the old names must not be accepted in silence")
	}
}

func TestAMisspelledKeyIsStillAnError(t *testing.T) {
	before, current := old(t)
	for _, text := range []string{
		strings.Replace(current, "max_loops:", "max_lops:", 1),
		strings.Replace(before, "max_loops:", "max_lops:", 1), // old, and also wrong
	} {
		err := load(t, text)
		if err == nil || errors.Is(err, ErrOld) || !strings.Contains(err.Error(), "max_lops") || strings.Contains(err.Error(), "upgrade") {
			t.Error(err)
		}
	}
}
