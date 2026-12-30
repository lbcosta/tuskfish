package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/lbcosta/tuskfish/internal/agent"
	"github.com/lbcosta/tuskfish/internal/checks"
	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/flow"
	"github.com/lbcosta/tuskfish/internal/github"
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
	// `go install` leaves only the version, which ends with the commit.
	if _, commit, ok := strings.Cut(strings.TrimPrefix(info.Main.Version, "v0.0.0-"), "-"); ok {
		rev = commit
	}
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

// chatArgs is what comes after `tuskfish chat`.
type chatArgs struct {
	id, meter string
	skip      bool // the draw turned off the Spec Reviewer
}

func parseChat(args []string) (chatArgs, error) {
	fs := flag.NewFlagSet("chat", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	meter := fs.String("meter", "", "")
	skip := fs.Bool("skip-review", false, "")
	if err := fs.Parse(args); err != nil || fs.NArg() > 1 {
		return chatArgs{}, errors.New("use: tuskfish chat, tuskfish chat 001 or tuskfish chat constitution")
	}
	a := chatArgs{id: fs.Arg(0), meter: *meter, skip: *skip}
	if a.skip && (a.meter == "" || a.id != "") {
		return chatArgs{}, errors.New("-skip-review comes with -meter, when the feature starts: tuskfish chat -meter 07 -skip-review")
	}
	return a, nil
}

func (c *CLI) chat(ctx context.Context, args []string) error {
	a, err := parseChat(args)
	if err != nil {
		return err
	}
	repo, store, err := c.project(ctx)
	if err != nil {
		return err
	}
	if a.id == "constitution" {
		return c.constitution(ctx, repo, flow.Draft{Dir: filepath.Join(store.Dir, "constitution")})
	}
	if a.id == "" {
		c.cleanMerged(ctx, repo, store)
	}
	f, err := c.pick(ctx, store, a.id, a.meter)
	if err != nil {
		return err
	}
	if a.skip {
		f.SkipReview = true
		if err := f.Save(); err != nil {
			return err
		}
	}
	return c.recording(f.Dir, c.line, func() error { return c.talk(ctx, repo, store, f) })
}

// talk opens the interview of a feature and then checks the spec.
func (c *CLI) talk(ctx context.Context, repo gitx.Repo, store feature.Store, f *feature.Feature) error {
	i, err := c.interview(ctx, repo.Dir, f.Tree, f.ID, f.Meter)
	if err != nil {
		return err
	}
	say := ""
	if len(f.Questions) > 0 {
		say = flow.ReopenText
	}
	if err := i.Spec(ctx, f, say); err != nil {
		return err
	}
	release, err := store.Lock()
	if err != nil {
		return fmt.Errorf("%w. Then run: tuskfish check %s", err, f.ID)
	}
	defer release()
	now, err := store.Open(f.ID)
	if err != nil {
		return err
	}
	return c.work(ctx, repo, store, now, func(w *flow.Flow) error { return w.AfterInterview(ctx, say != "") })
}

// pick opens a feature by number, or starts one when there is no number.
func (c *CLI) pick(ctx context.Context, store feature.Store, id, meter string) (*feature.Feature, error) {
	if id != "" {
		f, err := store.Open(id)
		if err == nil {
			err = finished(f)
		}
		if err != nil || meter == "" || f.Meter == meter {
			return f, err
		}
		return nil, errors.New("the meter number can only be given when the feature starts")
	}
	release, err := store.Lock()
	if err != nil {
		return nil, err
	}
	defer release()
	slug, err := c.Ask.Text("Short name of the feature, in English, with hyphens. Example: edit-expense")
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

func (c *CLI) interview(ctx context.Context, main, dir, id, meter string) (flow.Interview, error) {
	cfg, err := settings(main, dir, id)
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
		return errors.New("this feature is measured, and the meter is not receiving the telemetry. Run: meter collect -container")
	}
	return nil
}

func (c *CLI) constitution(ctx context.Context, repo gitx.Repo, d flow.Draft) error {
	i, err := c.interview(ctx, repo.Dir, repo.Dir, "", "")
	if err != nil {
		return err
	}
	if err := c.goBack(d); err != nil {
		return err
	}
	c.say("The interview writes in a copy of the project. To read the text while it is open:\n%s\n\n", filepath.Join(d.Work(), "constitution.md"))
	changed, err := i.Constitution(ctx, repo, d)
	if err != nil && d.Exists() {
		return fmt.Errorf("%w\n%s", err, unfinished)
	}
	if err != nil {
		return err
	}
	return c.settle(repo.Dir, d, changed)
}

const unfinished = "The conversation is kept. To go back to it: tuskfish chat constitution"

// goBack asks what to do with an interview that did not end in an approval.
func (c *CLI) goBack(d flow.Draft) error {
	if !d.Exists() {
		return nil
	}
	i, err := c.Ask.Choice("There is an interview of the constitution that you did not approve.", "go back to it", "delete it and start again")
	if err != nil || i == 0 {
		return err
	}
	sure, err := c.Ask.Sure("The text and the conversation cannot be recovered. Delete them?")
	if err != nil || !sure {
		return errors.Join(err, errors.New("nothing was deleted. "+unfinished))
	}
	return d.Discard()
}

// settle takes the text to the project if the maintainer approves it, and
// keeps the draft otherwise.
func (c *CLI) settle(dir string, d flow.Draft, changed []string) error {
	if len(changed) == 0 {
		c.say("Nothing changed in the constitution. %s\n", unfinished)
		return nil
	}
	texts := map[string]string{}
	for _, f := range changed {
		text, err := workspace.Read(d.Work(), f)
		if err != nil {
			return err
		}
		texts[f] = text
		c.say("\n----- %s -----\n%s\n", f, text)
	}
	yes, err := c.Ask.Yes("Do you approve the text above?")
	if err != nil || !yes {
		return errors.Join(err, errors.New("nothing went to the project. "+unfinished))
	}
	if err := c.keep(dir, texts); err != nil {
		return err
	}
	// The draft is in the state folder of the project, and so is what stays of it.
	if err := d.Keep(filepath.Dir(d.Dir), time.Now()); err != nil {
		return fmt.Errorf("the text is saved, but the conversation could not be copied from %s: %w", d.Dir, err)
	}
	return d.Discard()
}

func (c *CLI) keep(dir string, texts map[string]string) error {
	names := slices.Sorted(maps.Keys(texts))
	for _, f := range names {
		if err := workspace.Write(dir, f, texts[f]); err != nil {
			return err
		}
	}
	c.say("Saved: %s. Send it to main in a PR of its own.\n", strings.Join(names, ", "))
	return nil
}

// settings reads the workflow.yaml of dir, the folder where the work happens.
// A feature that started before an upgrade of the project still has the old
// file, and needs main rather than the upgrade.
func settings(main, dir, id string) (config.Config, error) {
	cfg, err := config.Load(filepath.Join(dir, config.File))
	if !errors.Is(err, config.ErrOld) || dir == main {
		return cfg, err
	}
	if _, broken := config.Load(filepath.Join(main, config.File)); broken != nil {
		return cfg, err
	}
	return cfg, fmt.Errorf("feature %s started before the upgrade of the project. Bring main into it:\n  git -C %s fetch origin main\n  git -C %s merge origin/main\nThen run the same command again", id, dir, dir)
}

// readable is settings for what only reads the project, such as status: a
// feature from before an upgrade is not stopped, and one whose folder is gone
// is read with the settings of the main folder.
func readable(main, dir string) (config.Config, error) {
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		dir = main
	}
	return config.LoadUpgraded(filepath.Join(dir, config.File))
}

func finished(f *feature.Feature) error {
	if f.Cleaned {
		return fmt.Errorf("feature %s is finished and its folder was removed", f.ID)
	}
	return nil
}

// cleanMerged removes what the merged features of the project left behind. It
// never stops the command that was asked for: each cleanup says what happened,
// and what is left is tried again.
func (c *CLI) cleanMerged(ctx context.Context, repo gitx.Repo, store feature.Store) {
	release, err := store.Lock()
	if err != nil {
		return // another command is at work, and will find them later
	}
	defer release()
	features, err := store.All()
	if err != nil {
		c.say("WARNING: the merged features were not cleaned up: %v\n", err)
		return
	}
	for _, f := range features {
		if f.PR == 0 || f.Cleaned {
			continue
		}
		w, err := c.outside(ctx, repo, f)
		if err != nil {
			return // without the token there is nothing to ask GitHub
		}
		_ = w.Cleanup(ctx) // it says what failed
	}
}

// outside is a flow for what needs only GitHub and the folders, and no
// settings: the cleanup, and the status of a cleaned feature.
func (c *CLI) outside(ctx context.Context, repo gitx.Repo, f *feature.Feature) (*flow.Flow, error) {
	client, err := c.github(ctx, repo)
	if err != nil {
		return nil, err
	}
	meter, err := config.MeterDir()
	if err != nil {
		return nil, err
	}
	return &flow.Flow{Feature: f, Out: c.Out, GitHub: client, Main: repo, MeterDir: meter}, nil
}

func (c *CLI) github(ctx context.Context, repo gitx.Repo) (github.Client, error) {
	keys, err := logins()
	if err != nil {
		return github.Client{}, err
	}
	token, err := keys.GitHub()
	if err != nil {
		return github.Client{}, err
	}
	owner, name, err := repo.GitHub(ctx)
	return github.Client{Token: token, Owner: owner, Name: name, API: c.GitHubAPI}, err
}

// withFlow opens a feature for work and closes it afterwards.
func (c *CLI) withFlow(ctx context.Context, id string, do func(*flow.Flow) error) error {
	repo, store, err := c.project(ctx)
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
	if err := finished(f); err != nil {
		return err
	}
	return c.recording(f.Dir, c.line, func() error { return c.work(ctx, repo, store, f, do) })
}

// work does the command on a feature that is open and recorded.
func (c *CLI) work(ctx context.Context, repo gitx.Repo, store feature.Store, f *feature.Feature, do func(*flow.Flow) error) error {
	cfg, err := settings(repo.Dir, f.Tree, f.ID)
	if err != nil {
		return err
	}
	return c.workWith(ctx, repo, store, f, cfg, do)
}

func (c *CLI) workWith(ctx context.Context, repo gitx.Repo, store feature.Store, f *feature.Feature, cfg config.Config, do func(*flow.Flow) error) error {
	if p := cfg.Pending(); len(p) > 0 {
		return fmt.Errorf("choose in %s the model of: %s", config.File, strings.Join(p, ", "))
	}
	if err := c.collecting(ctx, f.Meter); err != nil {
		return err
	}
	w, err := c.flow(ctx, repo, store, f, cfg)
	if err != nil {
		return err
	}
	return do(w)
}

// flow gathers what the steps need: logins, containers and the GitHub account.
func (c *CLI) flow(ctx context.Context, repo gitx.Repo, store feature.Store, f *feature.Feature, cfg config.Config) (*flow.Flow, error) {
	keys, err := logins()
	if err != nil {
		return nil, err
	}
	dirs, err := config.UserDirs()
	if err != nil {
		return nil, err
	}
	client, err := c.github(ctx, repo)
	if err != nil {
		return nil, err
	}
	meter, err := config.MeterDir()
	if err != nil {
		return nil, err
	}
	reopen := func(ctx context.Context, say string) error {
		i, err := c.interview(ctx, repo.Dir, f.Tree, f.ID, f.Meter)
		if err != nil {
			return err
		}
		return i.Spec(ctx, f, say)
	}
	return &flow.Flow{
		Feature: f, Config: cfg, Ask: c.Ask, Out: c.Out, Version: version(), Reopen: reopen,
		GitHub: client, Main: repo, MeterDir: meter,
		Checks: checks.Checker{Containers: c.Docker, Modules: checks.ModulesDir(dirs.Cache, filepath.Base(store.Dir))},
		Agents: &agent.Runner{
			Containers: c.Docker, Logins: keys, LogDir: filepath.Join(f.Dir, "sessions"),
			Env: flow.Telemetry(f.Meter, version()), Record: f.Record, Progress: c.Out,
		},
	}, nil
}

func one(args []string, command string) (string, error) {
	if len(args) != 1 {
		return "", fmt.Errorf("give the number of the feature: tuskfish %s 001", command)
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

func (c *CLI) approve(ctx context.Context, args []string) error {
	id, step, err := stepped(args, "approve")
	if err != nil {
		return err
	}
	var log string
	err = c.withFlow(ctx, id, func(f *flow.Flow) error {
		id, log, f.Step = f.Feature.ID, filepath.Join(f.Feature.Dir, "run.log"), step
		if err := f.Approve(ctx); err != nil || !step {
			return err
		}
		return c.lead(ctx, f)
	})
	if err != nil || step {
		return err
	}
	return c.recording(filepath.Dir(log), "", func() error { return c.background(id, log) })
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
	c.say("\nNoted. The work goes on by itself, even with the terminal closed.\n\nNext\n  To follow it:\n    tail -f %s\n", log)
	return cmd.Process.Release()
}

// pinned is the version that a project's CI installs. A program built from
// changes that are not in any commit has none.
func pinned() string {
	v := version()
	if v == "unknown" || strings.Contains(v, "modified") || strings.Contains(v, "dirty") {
		return config.Unchosen
	}
	return v
}
