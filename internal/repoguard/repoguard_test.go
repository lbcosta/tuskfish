package repoguard

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestMisplaced(t *testing.T) {
	refused := []string{
		"templates/AGENTS.md", "templates/agents.md", "CLAUDE.md", "docs/CLAUDE.local.md", "GEMINI.md",
		"templates/skills/spec/SKILL.md", "templates/.claude/settings.json", ".claude/agents/plan.md",
		".agents/agents/spec-reviewer.md", "templates/plugin/.claude-plugin/plugin.json", ".mcp.json",
		"templates/hooks/hooks.json", ".claude",
	}
	accepted := []string{
		"AGENTS.md", "templates/AGENTS.md.tmpl", "templates/skills/spec/SKILL.md.tmpl",
		"templates/dot-claude/settings.json", "internal/agents/agents.go", "README.md",
	}
	if got := Misplaced(append(slices.Clone(accepted), refused...)); !slices.Equal(got, refused) {
		t.Errorf("Misplaced = %q, want %q", got, refused)
	}
}

// Checks the repository itself, including files not committed yet.
func TestThisRepository(t *testing.T) {
	cmd := exec.Command("git", "ls-files", "-co", "--exclude-standard", "-z")
	cmd.Dir = "../.."
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git ls-files: %v", err)
	}
	paths := strings.Split(strings.TrimRight(string(out), "\x00"), "\x00")
	if !slices.Contains(paths, "go.mod") {
		t.Fatal("the file list is not the repository root")
	}
	if bad := Misplaced(paths); len(bad) > 0 {
		t.Errorf("active instruction names outside their place: %q. Put them in templates/ under a name no tool loads", bad)
	}
}
