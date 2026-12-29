package doctor

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/sandbox"
)

func TestMainNeedsApprovalAndChecks(t *testing.T) {
	all := []string{"tuskfish", "tuskfish/verify"}
	if err := Protected(all, 1); err != nil {
		t.Error(err)
	}
	for want, err := range map[string]error{
		"nobody approved": Protected(all, 0), `"tuskfish/verify"`: Protected(all[:1], 1), `"tuskfish"`: Protected(all[1:], 1),
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Error(want, err)
		}
	}
	if help(nil, "x") != nil || !strings.Contains(protectionHelp("o", "n"), "https://github.com/o/n/settings/branches") {
		t.Error("only a failure gets help, with the project's own page")
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeFileAboveTheProject(t *testing.T) {
	top := t.TempDir()
	root := filepath.Join(top, "a", "project")
	write(t, filepath.Join(root, "AGENTS.md"), "x\n")
	if err := NoClaudeFile(root); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(top, "CLAUDE.md"), "x\n")
	if NoClaudeFile(root) == nil {
		t.Error("a CLAUDE.md above the project was missed")
	}
}

func TestMemoryOff(t *testing.T) {
	for text, ok := range map[string]bool{`{"autoMemoryEnabled":false}`: true, `{"autoMemoryEnabled":true}`: false, `{}`: false, `{`: false} {
		root := t.TempDir()
		write(t, filepath.Join(root, ".claude", "settings.json"), text)
		if err := MemoryOff(root); (err == nil) != ok {
			t.Error(text, err)
		}
	}
	if MemoryOff(t.TempDir()) == nil {
		t.Error("a missing file leaves the memory on")
	}
}

func TestAgentsSize(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "AGENTS.md"), "a\nb\n")
	write(t, filepath.Join(root, "sub", "AGENTS.md"), "a\nb\nc\n")
	if err := AgentsSize(root, []string{"AGENTS.md"}, 2); err != nil {
		t.Error(err)
	}
	if AgentsSize(root, []string{"AGENTS.md", "sub/AGENTS.md"}, 2) == nil || AgentsSize(root, nil, 2) == nil {
		t.Error("a long or missing AGENTS.md passed")
	}
}

func TestProbeCutShortIsAnError(t *testing.T) {
	if _, err := parseProbe("ok\tsomething\n"); err == nil {
		t.Error("without the last line, the probe may have died before the attempts that matter")
	}
}

// The probe must pass in the agents' box and must complain about a weak one.
func TestIsolation(t *testing.T) {
	if exec.Command("docker", "info").Run() != nil {
		t.Skip("no docker here")
	}
	const image = "buildpack-deps:bookworm-curl"
	d := sandbox.Docker{Log: io.Discard}
	if err := d.EnsureNetwork(t.Context()); err != nil {
		t.Fatal(err)
	}
	good, err := Isolation(t.Context(), d, image)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range good {
		// Reaching Claude depends on the network where the test runs.
		if !l.OK && !strings.Contains(l.Text, "reach Claude") {
			t.Error("the agents' box let this happen:", l.Text)
		}
	}
	weak, err := tryEscape(t.Context(), d, image, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"edit workflow.yaml", "create a file in .claude", "move .github"} {
		if !strings.Contains(text(weak, false), "managed to "+want) {
			t.Errorf("the probe did not notice that it could %q:\n%s", want, text(weak, false))
		}
	}
}

func text(lines []Line, ok bool) string {
	var b strings.Builder
	for _, l := range lines {
		if l.OK == ok {
			b.WriteString(l.Text + "\n")
		}
	}
	return b.String()
}
