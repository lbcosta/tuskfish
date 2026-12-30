package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

func transcript(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "screen.log"))
	must(t, err)
	return string(b)
}

func TestAnswersAreKept(t *testing.T) {
	dir := t.TempDir()
	c, out := answering("yes\n\n")
	end := c.record(dir, "$ tuskfish approve 001")
	for range 2 {
		if _, err := c.Ask.Yes("Do you approve it?"); err != nil {
			t.Fatal(err)
		}
	}
	end()
	var lines []string
	for line := range strings.Lines(transcript(t, dir)) {
		_, text, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		lines = append(lines, text)
	}
	want := "$ tuskfish approve 001|Do you approve it? [Y/n] |> yes|Do you approve it? [Y/n] |> "
	if got := strings.Join(lines, "|"); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if c.Out != out || c.Ask.Out != out || c.Ask.Heard != nil {
		t.Error("the end of the recording leaves the program as it was")
	}
	info, err := os.Stat(filepath.Join(dir, "screen.log"))
	must(t, err)
	if info.Mode().Perm() != 0o600 {
		t.Error(info.Mode())
	}
}

func TestSecretsNeverReachTheTranscript(t *testing.T) {
	dir := t.TempDir()
	c, _ := answering("sk-ant-very-secret\nafter\n")
	end := c.record(dir, "")
	got, err := c.secret("Paste the token here.")
	must(t, err)
	_, err = c.Ask.Text("And then?")
	must(t, err)
	end()
	if got != "sk-ant-very-secret" {
		t.Error(got)
	}
	if text := transcript(t, dir); strings.Contains(text, "very-secret") || !strings.Contains(text, "> after") {
		t.Error("a secret was recorded, or the answers after it were not:\n" + text)
	}
}

func TestATranscriptThatCannotBeWritten(t *testing.T) {
	dir := t.TempDir()
	must(t, os.Mkdir(filepath.Join(dir, "screen.log"), 0o700))
	c, out := answering("")
	end := c.record(dir, "$ tuskfish status 001")
	c.say("the command goes on\n")
	end()
	if got := out.String(); strings.Count(got, "WARNING: the screen is not being recorded: ") != 1 || !strings.Contains(got, "the command goes on\n") {
		t.Error(got)
	}
}

// The whole path: a command of a feature writes its own screen.log.
func TestACommandOfAFeatureIsRecorded(t *testing.T) {
	top := t.TempDir()
	for _, name := range []string{"XDG_STATE_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(name, filepath.Join(top, name))
	}
	project := filepath.Join(top, "app")
	must(t, os.Mkdir(project, 0o700))
	t.Chdir(project)
	repo := gitx.Repo{Dir: project}
	for _, args := range [][]string{{"init", "-q"}, {"config", "remote.origin.url", "https://github.com/someone/app.git"}} {
		_, err := repo.Git(t.Context(), args...)
		must(t, err)
	}
	c, out := answering("")
	must(t, c.Run(t.Context(), []string{"init"}))
	settingsFile := read(t, project, "workflow.yaml")
	feature := filepath.Join(top, "XDG_STATE_HOME", "tuskfish", "someone-app", "001")
	tree := filepath.Join(top, "tree")
	must(t, os.MkdirAll(tree, 0o700))
	must(t, os.MkdirAll(feature, 0o700))
	must(t, workspace.Write(tree, "workflow.yaml", strings.ReplaceAll(settingsFile, "choose-one", "a-model")))
	must(t, workspace.Write(feature, "state.json", `{"id":"001","branch":"feature/001-x","tree":"`+tree+`"}`))
	must(t, workspace.Write(top, "XDG_CONFIG_HOME/tuskfish/github-token", "x"))
	out.Reset()
	must(t, c.Run(t.Context(), []string{"status", "001"}))
	text := transcript(t, feature)
	for _, want := range []string{" $ tuskfish status 001\n", " Feature 001 is waiting for you: the spec needs your approval.\n", "   tuskfish check 001\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if c.Run(t.Context(), []string{"approve", "001"}) == nil {
		t.Fatal("the tree is not a repository: approve must fail")
	}
	text = transcript(t, feature)
	for _, want := range []string{" $ tuskfish approve 001\n", " ERROR: git "} {
		if !strings.Contains(text, want) {
			t.Error("why the command ended must be kept:\n" + text)
		}
	}
}
