package meter

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/lbcosta/tuskfish/internal/agent"
	"github.com/lbcosta/tuskfish/internal/checks"
	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/login"
	"github.com/lbcosta/tuskfish/internal/sandbox"
)

// open loads the data folder and connects it to the containers.
func (c *CLI) open() (*Store, error) {
	s, err := Open(c.Dir)
	if err != nil || c.SkipPackage {
		return s, err
	}
	dirs, err := config.UserDirs()
	if err != nil {
		return nil, err
	}
	s.Join = c.docker().Join
	s.Agents = &agent.Runner{
		Containers: c.docker(), Logins: login.Store{Dir: dirs.Logins}, LogDir: s.path("sessions"),
		Record: func(string, any) error { return nil },
	}
	return s, nil
}

func (c *CLI) docker() sandbox.Docker { return sandbox.Docker{Log: c.Out} }

// one runs a command that takes only the number of a feature.
func (c *CLI) one(args []string, do func(s *Store, id string) error) error {
	pos, _, err := positional(args, "number of the feature")
	if err != nil {
		return err
	}
	s, err := c.open()
	if err != nil {
		return err
	}
	return do(s, pos[0])
}

func (c *CLI) script(ctx context.Context, args []string) error {
	return c.one(args, func(s *Store, id string) error {
		c.say("Writing and reviewing the script of feature %s. It takes a few minutes...\n", id)
		if err := s.WriteScript(ctx, id, false); err != nil {
			return err
		}
		c.say("Script stored at %s. Do not open it: knowing the checks changes how you guide the agent.\n", s.path("scripts"))
		return nil
	})
}

func (c *CLI) exam(ctx context.Context, args []string) error {
	return c.one(args, func(s *Store, id string) error {
		c.say("Following the script on both versions of feature %s. The result stays hidden until the end...\n", id)
		if err := s.Examine(ctx, id); err != nil {
			return err
		}
		c.say("Done.\n")
		return nil
	})
}

func (c *CLI) difficulty(ctx context.Context, _ []string) error {
	s, err := c.open()
	if err != nil {
		return err
	}
	c.say("Following the scripts of the last 2 pilot features, on both flows. It may take more than an hour...\n")
	hard, err := s.Difficulty(ctx)
	if err != nil {
		return err
	}
	if hard {
		c.say("Hard enough: yes.\n")
		return nil
	}
	c.say("Hard enough: no, even with the harder script. Decide whether the comparison goes on.\n")
	return nil
}

func (c *CLI) limit(context.Context, []string) error {
	s, err := c.open()
	if err != nil {
		return err
	}
	usd, err := s.FreezeLimit()
	if err != nil {
		return err
	}
	c.say("Half of the weekly quota is worth %.2f dollars of the price table. The cost limit is frozen.\n", usd)
	return nil
}

func (c *CLI) session(ctx context.Context, args []string) error {
	pos, rest, err := positional(args, "number of the feature")
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("session", flag.ContinueOnError)
	repo := fs.String("repo", ".", "folder of the app")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	s, err := c.open()
	if err != nil {
		return err
	}
	f, _, err := s.open(pos[0], Simple)
	if err != nil {
		return err
	}
	d := c.docker()
	if !d.Running(ctx, sandbox.Collector) {
		return errors.New("the telemetry is not being received, and the cost would be lost. Run first: meter collect -container")
	}
	return c.converse(ctx, s, d, f, *repo)
}

func (c *CLI) converse(ctx context.Context, s *Store, d sandbox.Docker, f *Feature, repo string) error {
	repo, err := filepath.Abs(repo)
	if err != nil {
		return err
	}
	dirs, err := config.UserDirs()
	if err != nil {
		return err
	}
	cache := checks.ModulesDir(dirs.Cache, "meter-"+Simple)
	if err := modules(ctx, d, repo, cache); err != nil {
		return err
	}
	b, err := s.simpleBox(f, repo, cache)
	if err != nil {
		return err
	}
	token, err := s.Agents.Logins.Claude()
	if err != nil {
		return err
	}
	if err := agent.Welcome(s.simpleHome(f.ID)); err != nil {
		return err
	}
	if err := d.EnsureNetwork(ctx); err != nil {
		return err
	}
	if b.Image, err = d.Image(ctx, sandbox.Claude); err != nil {
		return err
	}
	c.say("To approve the plan: press Esc, leave plan mode with Shift+Tab, use /effort %s and write \"Plano aprovado, implemente\".\n"+
		"If the agent needs a new library, close the session and open it again: the download happens at the opening.\n", s.effort())
	b.Secrets = map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": token}
	b.Stdin, b.Stdout, b.Stderr = os.Stdin, os.Stdout, os.Stderr
	return d.Run(ctx, b)
}

func (s *Store) effort() string {
	m, err := s.models()
	if err != nil {
		return "of the Builder"
	}
	return m["builder"].Effort
}

// contain starts the collector on the agents' network, the only place that
// their sessions reach. It runs this same program.
func (c *CLI) contain(ctx context.Context) error {
	d := c.docker()
	if err := d.EnsureNetwork(ctx); err != nil {
		return err
	}
	image, err := d.Image(ctx, sandbox.Claude)
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	_ = exec.CommandContext(ctx, "docker", "rm", "--force", "--volumes", sandbox.Collector).Run() // it may not exist
	_, err = run(ctx, nil, "docker", "run", "--detach", "--name", sandbox.Collector, "--network", sandbox.AgentsNetwork,
		"--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()), "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"--mount", "type=bind,source="+self+",target=/meter,readonly", "--mount", "type=bind,source="+c.Dir+",target=/data",
		"--entrypoint", "/meter", image, "collect", "-listen", ":4318", "-out", "/data/telemetry.jsonl")
	return err
}
