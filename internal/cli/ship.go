package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/lbcosta/tuskfish/internal/checks"
	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/flow"
	"github.com/lbcosta/tuskfish/internal/github"
	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/login"
)

func (c *CLI) loginGitHub(ctx context.Context, store login.Store) error {
	repo, err := gitx.Open(ctx, ".")
	if err != nil {
		return err
	}
	owner, name, err := repo.GitHub(ctx)
	if err != nil {
		return err
	}
	c.say(`Use the agents' account, which is not yours. It must be a collaborator of %s/%s.
1. Log in to GitHub with the agents' account.
2. Open https://github.com/settings/tokens/new?scopes=repo&description=tuskfish
3. Leave only the "repo" permission checked, without "workflow", and create the token.
`, owner, name)
	token, err := c.secret("\nPaste the token here. It does not show on the screen.")
	if err != nil {
		return err
	}
	client := github.Client{Token: strings.TrimSpace(token), Owner: owner, Name: name}
	account, err := client.Agent(ctx, owner)
	if err != nil {
		return err
	}
	if err := store.SaveGitHub(client.Token); err != nil {
		return err
	}
	c.say("Token of the account %s stored.\n", account)
	return nil
}

func (c *CLI) status(ctx context.Context, args []string) error {
	id, err := one(args, "status")
	if err != nil {
		return err
	}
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
	return c.recording(f.Dir, c.line, func() error { return c.showStatus(ctx, repo, store, f) })
}

// showStatus first cleans up after a merge, which status is the moment to find.
func (c *CLI) showStatus(ctx context.Context, repo gitx.Repo, store feature.Store, f *feature.Feature) error {
	w, err := c.outside(ctx, repo, f)
	if err != nil {
		return err
	}
	_ = w.Cleanup(ctx) // it says what failed, and status goes on
	if f.Cleaned {
		return w.Status(ctx)
	}
	cfg, err := readable(repo.Dir, f.Tree)
	if err != nil {
		return err
	}
	return c.workWith(ctx, repo, store, f, cfg, func(w *flow.Flow) error { return w.Status(ctx) })
}

// notes asks which notes of the reviewers become work, and does the work.
func (c *CLI) notes(ctx context.Context, args []string) error {
	id, err := one(args, "notes")
	if err != nil {
		return err
	}
	return c.withFlow(ctx, id, func(f *flow.Flow) error {
		tasks := len(f.Feature.Tasks)
		if err := f.PickNotes(ctx); err != nil || len(f.Feature.Tasks) == tasks {
			return err
		}
		return c.lead(ctx, f)
	})
}

// run leads the feature on. When it stops, the reason stays in the feature and
// the maintainer gets a notice.
func (c *CLI) run(ctx context.Context, args []string) error {
	id, step, err := stepped(args, "run")
	if err != nil {
		return err
	}
	return c.withFlow(ctx, id, func(f *flow.Flow) error {
		f.Step = step
		return c.lead(ctx, f)
	})
}

// stepped reads the arguments of the commands that can go one step at a time.
func stepped(args []string, command string) (id string, step bool, err error) {
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&step, "step", false, "")
	if err := fs.Parse(args); err != nil {
		return "", false, fmt.Errorf("use: tuskfish %s 001 or tuskfish %s -step 001", command, command)
	}
	id, err = one(fs.Args(), command)
	return id, step, err
}

func (c *CLI) lead(ctx context.Context, f *flow.Flow) error {
	err := f.Run(ctx)
	f.Feature.Stopped = ""
	if err != nil {
		f.Feature.Stopped = err.Error()
	}
	if e := f.Feature.Save(); e != nil {
		return errors.Join(err, e)
	}
	if !unexpected(ctx, err) {
		return err
	}
	if e := f.Report(ctx, err); e != nil {
		c.say("Could not notify through GitHub: %v\n", e)
	}
	return err
}

// unexpected tells a stop that deserves a notice from one that the maintainer
// caused at the terminal.
func unexpected(ctx context.Context, err error) bool {
	stop, _ := errors.AsType[flow.Stop](err)
	return err != nil && ctx.Err() == nil && !stop.ByHand
}

func (c *CLI) ci(ctx context.Context, _ []string) error {
	repo, err := gitx.Open(ctx, ".")
	if err != nil {
		return err
	}
	dirs, err := config.UserDirs()
	if err != nil {
		return err
	}
	// Only on GitHub: on the maintainer's computer the images are built.
	docker := c.Docker
	docker.Published = os.Getenv("GITHUB_ACTIONS") == "true"
	return flow.CI{Repo: repo, Out: c.Out, Checks: checks.Checker{Containers: docker, Modules: checks.ModulesDir(dirs.Cache, "ci")}}.Run(ctx)
}
