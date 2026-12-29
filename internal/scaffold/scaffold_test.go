package scaffold

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lbcosta/tuskfish/internal/config"
)

func TestWriteGivesRealNamesAndNeverReplaces(t *testing.T) {
	root := t.TempDir()
	mine := []byte("mine\n")
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), mine, 0o600); err != nil {
		t.Fatal(err)
	}
	created, kept, err := Write(root, Project, Values{Maintainer: "someone"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(created, ".claude/settings.json") || !slices.Equal(kept, []string{"AGENTS.md"}) {
		t.Error(created, kept)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "AGENTS.md")); string(b) != string(mine) {
		t.Error("the project's own file was replaced")
	}
	c, err := config.Load(filepath.Join(root, config.File))
	if err != nil {
		t.Fatal("the template must be a valid workflow.yaml:", err)
	}
	if c.Maintainer != "someone" || len(c.Pending()) != len(config.GeminiAgents) {
		t.Error(c.Maintainer, c.Pending())
	}
}
