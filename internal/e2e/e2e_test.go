//go:build e2e

package e2e

import (
	"embed"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/agent"
	"github.com/lbcosta/tuskfish/internal/ask"
	"github.com/lbcosta/tuskfish/internal/checks"
	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/flow"
	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/login"
	"github.com/lbcosta/tuskfish/internal/sandbox"
	"github.com/lbcosta/tuskfish/internal/scaffold"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

//go:embed sample
var sample embed.FS

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// agents are the ones of this computer or, with E2E_GEMINI set to the name of a
// Gemini model, the real ones: in containers, with the logins of tuskfish.
func agents(t *testing.T, top string) (agent.Containers, login.Store, string) {
	t.Helper()
	docker := sandbox.Docker{Log: t.Output()}
	if model := os.Getenv("E2E_GEMINI"); model != "" {
		dirs, err := config.UserDirs()
		must(t, err)
		return docker, login.Store{Dir: dirs.Logins}, model
	}
	logins := login.Store{Dir: filepath.Join(top, "logins")}
	must(t, logins.SaveClaude("sk-ant-"+"oat01-"+strings.Repeat("a", 30))) // the host's own login is used
	must(t, workspace.Write(top, "logins/gemini-home/.gemini/login", "x"))
	return host{Docker: docker, stand: "claude-haiku-5-5"}, logins, "choose-one"
}

// TestFeature takes one small feature as far as the flow goes. Set E2E_DIR to
// keep the project and the logs.
func TestFeature(t *testing.T) {
	ctx, top := t.Context(), os.Getenv("E2E_DIR")
	if top == "" {
		top = t.TempDir()
	}
	origin, main := gitx.Repo{Dir: filepath.Join(top, "origin")}, gitx.Repo{Dir: filepath.Join(top, "app")}
	files, err := fs.Sub(sample, "sample/app")
	must(t, err)
	must(t, fs.WalkDir(files, ".", func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := fs.ReadFile(files, p)
		must(t, err)
		return workspace.Write(top, "origin/"+strings.TrimSuffix(p, ".txt"), string(b))
	}))
	_, _, err = scaffold.Write(origin.Dir, scaffold.Project, scaffold.Values{Maintainer: "someone"})
	must(t, err)
	settings, err := workspace.Read(origin.Dir, config.File)
	must(t, err)
	containers, logins, gemini := agents(t, top)
	settings = strings.NewReplacer("choose-one", gemini, "claude-opus-5-6, effort: high", "claude-sonnet-5-6, effort: medium").Replace(settings)
	must(t, workspace.Write(origin.Dir, config.File, settings))
	_, err = origin.Git(ctx, "init", "-q", "-b", "main")
	must(t, err)
	_, err = origin.Commit(ctx, "chore: start", ".")
	must(t, err)
	_, err = origin.Git(ctx, "clone", "-q", origin.Dir, main.Dir)
	must(t, err)

	store, err := feature.NewStore(main, "someone", "app", filepath.Join(top, "state"))
	must(t, err)
	f, err := store.Create(ctx, "delete-expense")
	must(t, err)
	cfg, err := config.Load(filepath.Join(f.Tree, config.File))
	must(t, err)
	spec, err := sample.ReadFile("sample/spec.md")
	must(t, err)
	must(t, workspace.Write(f.Tree, f.Spec(), string(spec)))
	must(t, workspace.Write(f.Tree, f.Folder()+"/technical-notes.md", "- NOTE-01: Keep the data in the same JSON file.\n- NOTE-02: Store the expenses in PostgreSQL too.\n"))

	run := &flow.Flow{
		Feature: f, Config: cfg, Out: t.Output(), Ask: ask.New(strings.NewReader(strings.Repeat("yes\n", 5)), t.Output()),
		Checks: checks.Checker{Containers: tools{sandbox.Docker{Log: t.Output()}}, Modules: filepath.Join(top, "modules")},
		GitHub: hub(t, top),
		Agents: &agent.Runner{Containers: containers, Logins: logins, LogDir: filepath.Join(f.Dir, "sessions"), Record: f.Record},
	}
	if err := run.Check(ctx, false); err != nil {
		t.Log("the reader found gaps; going on without it:", err)
		must(t, run.Check(ctx, true))
	}
	must(t, run.Approve(ctx))
	for range 4 {
		err = run.Run(ctx)
		stop, ok := errors.AsType[flow.Stop](err)
		if !ok || !strings.Contains(stop.Next, "approve") {
			break
		}
		t.Log(stop)
		must(t, run.Approve(ctx))
	}
	must(t, err)
}
