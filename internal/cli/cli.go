// Package cli holds the commands the maintainer types.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/lbcosta/tuskfish/internal/ask"
	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/doctor"
	"github.com/lbcosta/tuskfish/internal/flow"
	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/login"
	"github.com/lbcosta/tuskfish/internal/sandbox"
	"github.com/lbcosta/tuskfish/internal/scaffold"
	"github.com/lbcosta/tuskfish/internal/screen"
)

const usageText = `tuskfish: takes a feature from the request to the pull request.

  tuskfish init            creates the files of tuskfish in the project
  tuskfish upgrade         brings the files of tuskfish in this project up to date
  tuskfish login claude    logs in with your Claude subscription
  tuskfish login gemini    logs in with your Gemini account
  tuskfish login github    stores the GitHub token of the agents' account
  tuskfish doctor          checks the project, the environment and the isolation

  tuskfish chat constitution   interview that writes the project's constitution
  tuskfish chat                starts a feature: interview and check, until the approval
  tuskfish chat 001            goes back to the interview of feature 001, then checks
  tuskfish check 001           checks a spec that you edited by hand
  tuskfish approve 001         approves the spec, the sites to research or the plan, and goes on
  tuskfish run 001             takes the feature to the PR, or resumes where it stopped
  tuskfish run -step 001       the same, but waits for you after each step (also: approve -step)
  tuskfish notes 001          lets you pick which notes of the reviewers become work
  tuskfish status 001          shows where the feature is and why it stopped

  tuskfish ci                  repeats on GitHub the checks that use no AI

Only for measured features:
  tuskfish chat -meter 07               links the feature to request 07 of the meter
  tuskfish chat -meter 07 -skip-review  also skips the Spec Reviewer, if the draw said so
`

// CLI runs the commands.
type CLI struct {
	Ask    *ask.Terminal
	Out    io.Writer
	Docker sandbox.Docker
	line   string // the command as typed, for the transcript
	// GitHubAPI is the address of GitHub's API. Empty means the real one.
	GitHubAPI string
	// Releases is where the published programs are. Empty means the real place.
	Releases string
}

type command func(*CLI, context.Context, []string) error

var commands = map[string]command{
	"init": (*CLI).init, "upgrade": (*CLI).upgrade, "login": (*CLI).login, "doctor": (*CLI).doctor,
	"chat": (*CLI).chat, "check": (*CLI).check, "approve": (*CLI).approve, "run": (*CLI).run,
	"notes": (*CLI).notes, "status": (*CLI).status, "ci": (*CLI).ci,
}

// recording runs do while what it shows, and why it ended, are kept in dir.
func (c *CLI) recording(dir, heading string, do func() error) error {
	end := c.record(dir, heading)
	defer end()
	err := do()
	if err != nil {
		screen.Note(c.Out, flow.Closing(err))
	}
	return err
}

// record keeps in dir/screen.log what the command shows and what the
// maintainer answers, until end is called. The file never leaves this
// computer.
func (c *CLI) record(dir, heading string) (end func()) {
	file, err := os.OpenFile(filepath.Join(dir, "screen.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		c.say("WARNING: the screen is not being recorded: %v\n", err)
		return func() {}
	}
	out := c.Out
	kept := screen.Record(out, file, time.Now)
	if heading != "" {
		screen.Note(kept, heading)
	}
	c.Out = kept
	restore := func() { c.Out = out }
	if a := c.Ask; a != nil {
		asked := a.Out
		a.Out, a.Heard = kept, func(answer string) { screen.Note(kept, "> "+answer) }
		restore = func() { c.Out, a.Out, a.Heard = out, asked, nil }
	}
	return func() {
		screen.Flush(kept)
		restore()
		_ = file.Close()
	}
}

// Run runs one command.
func (c *CLI) Run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		c.say("%s", usageText)
		return nil
	}
	if args[0] == "version" {
		c.say("%s\n", version())
		return nil
	}
	c.line = "$ tuskfish " + strings.Join(args, " ")
	run, ok := commands[args[0]]
	if !ok {
		return fmt.Errorf("unknown command %q\n\n%s", args[0], usageText)
	}
	return run(c, ctx, args[1:])
}

func (c *CLI) say(format string, args ...any) { _, _ = fmt.Fprintf(c.Out, format, args...) }

func (c *CLI) init(ctx context.Context, _ []string) error {
	repo, err := gitx.Open(ctx, ".")
	if err != nil {
		return err
	}
	owner, _, err := repo.GitHub(ctx)
	if err != nil {
		return err
	}
	v := scaffold.Values{Maintainer: owner, Version: pinned()}
	if v.SHA256, err = c.checksum(ctx, v.Version); err != nil {
		return err
	}
	created, kept, err := scaffold.Write(repo.Dir, scaffold.Project, v)
	for _, f := range created {
		c.say("created  %s\n", f)
	}
	for _, f := range kept {
		c.say("kept     %s, which already existed\n", f)
	}
	if err != nil {
		return err
	}
	c.say("\nNext\n  1. Read %s and choose the models of the reviewers\n  2. Run: tuskfish chat constitution\n  3. Run: tuskfish doctor\n  4. Push everything to main\n", config.File)
	return nil
}

func (c *CLI) doctor(ctx context.Context, _ []string) error {
	repo, err := gitx.Open(ctx, ".")
	if err != nil {
		return err
	}
	store, err := logins()
	if err != nil {
		return err
	}
	return doctor.Doctor{Repo: repo, Docker: c.Docker, Logins: store, Out: c.Out}.Run(ctx)
}

func logins() (login.Store, error) {
	dirs, err := config.UserDirs()
	return login.Store{Dir: dirs.Logins}, err
}

func (c *CLI) login(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errors.New("say which login: tuskfish login claude, gemini or github")
	}
	store, err := logins()
	if err != nil {
		return err
	}
	if args[0] == "github" {
		return c.loginGitHub(ctx, store)
	}
	if err := c.Docker.EnsureNetwork(ctx); err != nil {
		return err
	}
	switch args[0] {
	case "claude":
		return c.loginClaude(ctx, store)
	case "gemini":
		return c.loginGemini(ctx, store)
	}
	return fmt.Errorf("unknown login %q", args[0])
}

func (c *CLI) loginClaude(ctx context.Context, store login.Store) error {
	image, err := c.Docker.Image(ctx, sandbox.Claude)
	if err != nil {
		return err
	}
	c.say("Open the address that will appear, log in with your account and follow the instructions.\nAt the end, Claude shows a token that starts with sk-ant-oat. Copy it.\n\n")
	if err := c.interactive(ctx, sandbox.Box{Image: image, Command: []string{"claude", "setup-token"}}); err != nil {
		return err
	}
	token, err := c.secret("\nPaste the token here. It does not show on the screen.")
	if err != nil {
		return err
	}
	if err := store.SaveClaude(token); err != nil {
		return err
	}
	c.say("Claude login stored. It is valid for one year.\n")
	return nil
}

func (c *CLI) loginGemini(ctx context.Context, store login.Store) error {
	image, err := c.Docker.Image(ctx, sandbox.Gemini)
	if err != nil {
		return err
	}
	home, err := store.GeminiHome()
	if err != nil {
		return err
	}
	c.say("Antigravity will open. Log in with your Google account and then leave with /exit.\n\n")
	box := sandbox.Box{Image: image, Command: []string{"agy"}, Mounts: []sandbox.Mount{{Host: home, Path: sandbox.Home}}}
	if err := c.interactive(ctx, box); err != nil {
		return err
	}
	if _, err := store.Gemini(); err != nil {
		return errors.New("the Gemini login was not completed")
	}
	c.say("Gemini login stored.\n")
	return nil
}

// interactive gives the container this terminal.
func (c *CLI) interactive(ctx context.Context, b sandbox.Box) error {
	b.Net, b.Terminal = sandbox.Agents, true
	b.Stdin, b.Stdout, b.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c.Docker.Run(ctx, b)
}

// secret reads an answer without showing it.
func (c *CLI) secret(question string) (string, error) {
	stty := func(arg string) error {
		cmd := exec.Command("stty", arg)
		cmd.Stdin = os.Stdin
		return cmd.Run()
	}
	if stty("-echo") == nil {
		defer func() { _ = stty("echo") }()
	}
	heard := c.Ask.Heard
	c.Ask.Heard = nil // a secret goes to no transcript
	defer func() { c.Ask.Heard = heard }()
	return c.Ask.Text(question)
}
