package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

const newVersion = "0123456789ab"

// oldProject is a project as an older tuskfish left it, committed, with the
// parts that are the project's own.
func oldProject(t *testing.T) (gitx.Repo, *CLI, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	repo, out := gitx.Repo{Dir: dir}, &bytes.Buffer{}
	c := &CLI{Out: out}
	git := func(args ...string) {
		_, err := repo.Git(t.Context(), args...)
		must(t, err)
	}
	git("init", "-q")
	git("config", "remote.origin.url", "https://github.com/someone/app.git")
	must(t, c.Run(t.Context(), []string{"init"}))
	for old, now := range map[string]string{"goldfish-spec": "spec-reviewer", "goldfish-analyze": "plan-reviewer", "goldfish-converge": "code-reviewer", "goldfish-standards": "standards-reviewer"} {
		text := read(t, dir, ".agents/agents/"+now+".md")
		must(t, os.Remove(filepath.Join(dir, ".agents/agents", now+".md")))
		must(t, workspace.Write(dir, ".agents/agents/"+old+".md", strings.Replace(text, "name: "+now, "name: "+old, 1)))
		must(t, workspace.Write(dir, config.File, strings.Replace(read(t, dir, config.File), "  "+now+":", "  "+old+":", 1)))
	}
	for name, text := range map[string]string{
		"AGENTS.md":                "our rules\n",
		".claude/settings.json":    "{}\n",
		".claude/agents/mine.md":   "my agent\n",
		".claude/agents/tester.md": "an older tester\n",
	} {
		must(t, workspace.Write(dir, name, text))
	}
	must(t, os.Remove(filepath.Join(dir, "GLOSSARY.md")))
	_, err := repo.Commit(t.Context(), "chore: old project", ".")
	must(t, err)
	out.Reset()
	return repo, c, out
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	text, err := workspace.Read(dir, name)
	must(t, err)
	return text
}

func head(t *testing.T, repo gitx.Repo) string {
	t.Helper()
	h, err := repo.Git(t.Context(), "rev-parse", "HEAD")
	must(t, err)
	return h
}

func TestUpgrade(t *testing.T) {
	repo, c, out := oldProject(t)
	before := head(t, repo)
	must(t, c.upgradeTo(t.Context(), repo, newVersion))
	if _, err := config.Load(config.File); err != nil {
		t.Error(err)
	}
	if !strings.Contains(read(t, repo.Dir, ".agents/agents/code-reviewer.md"), "name: code-reviewer") {
		t.Error("the agent file was not renamed")
	}
	if _, err := os.Stat(".agents/agents/goldfish-converge.md"); !errors.Is(err, os.ErrNotExist) {
		t.Error("the old agent file is still there", err)
	}
	if !strings.Contains(read(t, repo.Dir, ".github/workflows/tuskfish.yml"), "tuskfish@"+newVersion+"\n") {
		t.Error("the CI must install the new version")
	}
	for name, want := range map[string]string{"AGENTS.md": "our rules\n", ".claude/settings.json": "{}\n", ".claude/agents/mine.md": "my agent\n"} {
		if got := read(t, repo.Dir, name); got != want {
			t.Errorf("%s belongs to the project: %q", name, got)
		}
	}
	for _, line := range []string{
		"upgraded  models: goldfish-spec is now spec-reviewer\n",
		"upgraded  .agents/agents/goldfish-spec.md is now .agents/agents/spec-reviewer.md\n",
		"replaced  .claude/agents/tester.md\n",
		"replaced  .github/workflows/tuskfish.yml\n",
		"created   GLOSSARY.md\n",
		"Nothing was committed. Left for you:\n1. Read the changes: git diff\n",
		"3. Send them to main in a pull request made with your own account: the agents' account cannot change the CI\n",
	} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("missing %q in:\n%s", line, out)
		}
	}
	if strings.Contains(out.String(), "planner.md") {
		t.Error("a file that did not change must not be listed:", out)
	}
	if head(t, repo) != before {
		t.Error("upgrade must not commit")
	}

	_, err := repo.Commit(t.Context(), "chore: upgrade", ".")
	must(t, err)
	out.Reset()
	must(t, c.upgradeTo(t.Context(), repo, newVersion))
	if out.String() != "This project is already up to date.\n" {
		t.Error(out)
	}
}

func TestUpgradeRefusesUncommittedWork(t *testing.T) {
	repo, c, _ := oldProject(t)
	settings := read(t, repo.Dir, config.File)
	must(t, workspace.Write(repo.Dir, "AGENTS.md", "not committed yet\n"))
	err := c.upgradeTo(t.Context(), repo, newVersion)
	if err == nil || !strings.Contains(err.Error(), "there are changes that are not committed") {
		t.Fatal(err)
	}
	if read(t, repo.Dir, config.File) != settings {
		t.Error("the settings changed")
	}
	if _, err := os.Stat(".agents/agents/goldfish-spec.md"); err != nil {
		t.Error("an agent file was touched:", err)
	}
}

func TestUpgradeRefusesAProgramWithoutACommit(t *testing.T) {
	repo, c, _ := oldProject(t)
	// A test binary has no commit, like a program built from changes.
	err := c.Run(t.Context(), []string{"upgrade"})
	if err == nil || !strings.Contains(err.Error(), "not in any commit") {
		t.Fatal(err)
	}
	if status, err := repo.Git(t.Context(), "status", "--porcelain"); err != nil || status != "" {
		t.Error("something changed:", status, err)
	}
}

func TestAFeatureFromBeforeTheUpgrade(t *testing.T) {
	repo, c, _ := oldProject(t)
	tree := t.TempDir()
	must(t, workspace.Write(tree, config.File, read(t, repo.Dir, config.File)))

	// The project is old too: upgrading comes first.
	_, err := settings(repo.Dir, tree, "001")
	if !errors.Is(err, config.ErrOld) || strings.Contains(err.Error(), "merge origin/main") {
		t.Error(err)
	}
	must(t, c.upgradeTo(t.Context(), repo, newVersion))
	_, err = settings(repo.Dir, tree, "001")
	want := "feature 001 started before the upgrade of the project. Bring main into it:\n  git -C " + tree + " fetch origin main\n  git -C " + tree + " merge origin/main\nThen run the same command again"
	if err == nil || err.Error() != want {
		t.Error(err)
	}
}
