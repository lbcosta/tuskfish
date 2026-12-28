package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"

	"github.com/lbcosta/tuskfish/internal/agent"
	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/flow"
	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/sandbox"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

// version is the commit this program was built from.
func version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	rev, dirty := "unknown", ""
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" {
			rev = s.Value[:min(12, len(s.Value))]
		}
		if s.Key == "vcs.modified" && s.Value == "true" {
			dirty = "-modified"
		}
	}
	return rev + dirty
}

func (c *CLI) project(ctx context.Context) (gitx.Repo, feature.Store, error) {
	repo, err := gitx.Open(ctx, ".")
	if err != nil {
		return repo, feature.Store{}, err
	}
	owner, name, err := repo.GitHub(ctx)
	if err != nil {
		return repo, feature.Store{}, err
	}
	dirs, err := config.UserDirs()
	if err != nil {
		return repo, feature.Store{}, err
	}
	s, err := feature.NewStore(repo, owner, name, dirs.State)
	return repo, s, err
}

func (c *CLI) chat(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("chat", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	meter := fs.String("meter", "", "")
	if err := fs.Parse(args); err != nil || fs.NArg() > 1 {
		return errors.New("use: tuskfish chat, tuskfish chat 001 ou tuskfish chat constitution")
	}
	repo, store, err := c.project(ctx)
	if err != nil {
		return err
	}
	if fs.Arg(0) == "constitution" {
		return c.constitution(ctx, repo)
	}
	f, err := c.pick(ctx, store, fs.Arg(0), *meter)
	if err != nil {
		return err
	}
	i, err := c.interview(ctx, f.Tree, f.Meter)
	if err != nil {
		return err
	}
	if err := i.Spec(ctx, f); err != nil {
		return err
	}
	c.say("\nQuando a spec estiver pronta: tuskfish check %s\nPara voltar à conversa: tuskfish chat %s\n", f.ID, f.ID)
	return nil
}

// pick opens a feature by number, or starts one when there is no number.
func (c *CLI) pick(ctx context.Context, store feature.Store, id, meter string) (*feature.Feature, error) {
	if id != "" {
		f, err := store.Open(id)
		if err != nil || meter == "" || f.Meter == meter {
			return f, err
		}
		return nil, errors.New("o número do medidor só pode ser dado no começo da feature")
	}
	release, err := store.Lock()
	if err != nil {
		return nil, err
	}
	defer release()
	slug, err := c.Ask.Text("Nome curto da feature, em inglês, com hífens. Exemplo: edit-expense")
	if err != nil {
		return nil, err
	}
	f, err := store.Create(ctx, slug)
	if err != nil {
		return nil, err
	}
	f.Meter = meter
	return f, f.Save()
}

func (c *CLI) interview(ctx context.Context, dir, meter string) (flow.Interview, error) {
	cfg, err := config.Load(filepath.Join(dir, config.File))
	if err != nil {
		return flow.Interview{}, err
	}
	store, err := logins()
	if err != nil {
		return flow.Interview{}, err
	}
	i := flow.Interview{Docker: c.Docker, Logins: store, Config: cfg}
	if t := flow.Telemetry(meter, version()); t != nil {
		i.Env = t("chat")
	}
	return i, c.collecting(ctx, meter)
}

// collecting refuses to work on a measured feature while nobody records its cost.
func (c *CLI) collecting(ctx context.Context, meter string) error {
	if meter != "" && !c.Docker.Running(ctx, sandbox.Collector) {
		return errors.New("esta feature é medida, e o medidor não está recebendo a telemetria. Rode: meter collect -container")
	}
	return nil
}

func (c *CLI) constitution(ctx context.Context, repo gitx.Repo) error {
	i, err := c.interview(ctx, repo.Dir, "")
	if err != nil {
		return err
	}
	dir, changed, remove, err := i.Constitution(ctx, repo)
	if err != nil {
		return err
	}
	defer remove()
	if len(changed) == 0 {
		c.say("Nada mudou na constituição.\n")
		return nil
	}
	texts := map[string]string{}
	for _, f := range changed {
		if texts[f], err = workspace.Read(dir, f); err != nil {
			return err
		}
		c.say("\n----- %s -----\n%s\n", f, texts[f])
	}
	yes, err := c.Ask.Yes("Aprova o texto acima?")
	if err != nil || !yes {
		return errors.Join(err, errors.New("nada foi gravado"))
	}
	return c.keep(repo.Dir, texts)
}

func (c *CLI) keep(dir string, texts map[string]string) error {
	names := slices.Sorted(maps.Keys(texts))
	for _, f := range names {
		if err := workspace.Write(dir, f, texts[f]); err != nil {
			return err
		}
	}
	c.say("Gravado: %s. Envie para a main em um PR só para isso.\n", strings.Join(names, ", "))
	return nil
}

// withFlow opens a feature for work and closes it afterwards.
func (c *CLI) withFlow(ctx context.Context, id string, do func(*flow.Flow) error) error {
	_, store, err := c.project(ctx)
	if err != nil {
		return err
	}
	release, err := store.Lock()
	if err != nil {
		return err
	}
	defer release()
	f, err := store.Open(id)
	if err != nil {
		return err
	}
	cfg, err := config.Load(filepath.Join(f.Tree, config.File))
	if err != nil {
		return err
	}
	if p := cfg.Pending(); len(p) > 0 {
		return fmt.Errorf("falta escolher no %s o modelo de: %s", config.File, strings.Join(p, ", "))
	}
	if err := c.collecting(ctx, f.Meter); err != nil {
		return err
	}
	keys, err := logins()
	if err != nil {
		return err
	}
	runner := &agent.Runner{
		Containers: c.Docker, Logins: keys, LogDir: filepath.Join(f.Dir, "sessions"),
		Env: flow.Telemetry(f.Meter, version()), Record: f.Record,
	}
	return do(&flow.Flow{Feature: f, Config: cfg, Agents: runner, Ask: c.Ask, Out: c.Out, Version: version()})
}

func one(args []string, command string) (string, error) {
	if len(args) != 1 {
		return "", fmt.Errorf("diga o número da feature: tuskfish %s 001", command)
	}
	return args[0], nil
}

func (c *CLI) check(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	skip := fs.Bool("skip-review", false, "")
	if err := fs.Parse(args); err != nil {
		return errors.New("use: tuskfish check 001")
	}
	id, err := one(fs.Args(), "check")
	if err != nil {
		return err
	}
	return c.withFlow(ctx, id, func(f *flow.Flow) error { return f.Check(ctx, *skip) })
}

func (c *CLI) run(ctx context.Context, args []string) error {
	id, err := one(args, "run")
	if err != nil {
		return err
	}
	return c.withFlow(ctx, id, func(f *flow.Flow) error { return f.Run(ctx) })
}

func (c *CLI) approve(ctx context.Context, args []string) error {
	id, err := one(args, "approve")
	if err != nil {
		return err
	}
	var log string
	err = c.withFlow(ctx, id, func(f *flow.Flow) error {
		id, log = f.Feature.ID, filepath.Join(f.Feature.Dir, "run.log")
		return f.Approve(ctx)
	})
	if err != nil {
		return err
	}
	return c.background(id, log)
}

// background starts the run in a process of its own, which goes on after this
// terminal closes.
func (c *CLI) background(id, log string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = out.Close() }()
	cmd := exec.Command(self, "run", id)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	c.say("Aprovado. O trabalho segue sozinho, mesmo com o terminal fechado.\nPara acompanhar: tail -f %s\n", log)
	return cmd.Process.Release()
}
