package scaffold

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/lbcosta/tuskfish/internal/workspace"
)

// Runs the step of the project's CI as GitHub does, with a download of its own.
func TestTheCIChecksTheProgram(t *testing.T) {
	const program = "#!/bin/sh\necho ran >> \"$RUNNER_TEMP/ran\"\n"
	sum := sha256.Sum256([]byte(program))
	for name, downloaded := range map[string]string{"the published one": program, "another one": program + "echo other\n"} {
		top := t.TempDir()
		if _, _, err := Write(top, Project, Values{Version: "0123456789ab", SHA256: hex.EncodeToString(sum[:])}); err != nil {
			t.Fatal(err)
		}
		fake := "#!/bin/sh\n# curl -sSfL -o FILE URL\ncp \"$RUNNER_TEMP/served\" \"$3\"\n"
		for file, text := range map[string]string{"bin/curl": fake, "served": downloaded} {
			if err := workspace.Write(top, file, text); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chmod(filepath.Join(top, "bin/curl"), 0o700); err != nil { //nolint:gosec // the test runs it
			t.Fatal(err)
		}
		cmd := exec.Command("bash", "-e", "-c", step(t, top)) //nolint:gosec // the text of our own template
		cmd.Env = append(os.Environ(), "RUNNER_TEMP="+top, "PATH="+filepath.Join(top, "bin")+":"+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		ran, _ := workspace.Read(top, "ran")
		if want := downloaded == program; (err == nil) != want || (ran == "ran\n") != want {
			t.Errorf("%s: ran %q, %v\n%s", name, ran, err, out)
		}
	}
}

// step is the script that downloads the program.
func step(t *testing.T, root string) string {
	t.Helper()
	text, err := workspace.Read(root, ".github/workflows/tuskfish.yml")
	if err != nil {
		t.Fatal(err)
	}
	var w struct {
		Jobs map[string]struct {
			Steps []struct{ Run string }
		}
	}
	if err := yaml.Unmarshal([]byte(text), &w); err != nil {
		t.Fatal(err)
	}
	for _, s := range w.Jobs["tuskfish"].Steps {
		if strings.Contains(s.Run, "sha256sum") {
			return s.Run
		}
	}
	t.Fatal("no step checks the program")
	return ""
}
