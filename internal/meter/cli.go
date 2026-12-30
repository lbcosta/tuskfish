package meter

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lbcosta/tuskfish/internal/ask"
	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/telemetry"
)

const usageText = `meter: records errors and cost per feature, with and without tuskfish.

  meter init                          creates the measurements folder and freezes the price table
  meter request [-phase F] [-small]   fills in the original request and gives it a number
  meter change 07                     records a new request linked to 07
  meter script 07                     writes the hidden script, or updates it after a new request
  meter order tiebreak                draws the order of the 6 tiebreak features
  meter message 07                    shows the first message of the simple flow
  meter start 07 FLOW -repo DIR       opens a version of the feature
  meter session 07 -repo DIR          opens the session of the simple flow, in the container
  meter correction 07 FLOW            records a fix you asked for with the PR open
  meter finish 07 FLOW -repo DIR      closes the version at the merge or when you give up
  meter status                        shows what is open, without comparing the flows
  meter collect -container            receives the telemetry of Claude Code
  meter drop 07                       leaves out a feature that you no longer want

  End of the pilot:
  meter difficulty                    says only whether the script is hard enough
  meter limit                         converts half of the weekly quota into dollars

  After the tiebreak:
  meter accept                        asks whether you accept the work that tuskfish gives you
  meter run 07                        follows the script on both versions, without showing the result
  meter verdict                       does the first count and, after you judge, gives the verdict
  meter judge                         shows the results for you to judge, without the name of the flow

FLOW is tuskfish or simple. The measurements folder comes from METER_DIR, or it is ~/.local/share/tuskfish-meter.
`

// CLI runs the commands of the meter.
type CLI struct {
	Dir string
	Ask *ask.Terminal
	Out io.Writer
	// SkipPackage is for tests without Docker.
	SkipPackage bool
}

type command func(*CLI, context.Context, []string) error

var commands = map[string]command{
	"init": (*CLI).init, "request": (*CLI).request, "change": (*CLI).change, "order": (*CLI).order,
	"message": (*CLI).message, "start": (*CLI).start, "correction": (*CLI).correction,
	"finish": (*CLI).finish, "status": (*CLI).status, "collect": (*CLI).collect,
	"script": (*CLI).script, "run": (*CLI).exam, "difficulty": (*CLI).difficulty, "limit": (*CLI).limit, "session": (*CLI).session,
	"drop": (*CLI).drop, "accept": (*CLI).accept, "judge": (*CLI).judge, "verdict": (*CLI).verdict,
}

// DefaultDir is where the measurements live unless METER_DIR says otherwise.
func DefaultDir() (string, error) {
	if d := os.Getenv("METER_DIR"); d != "" {
		return filepath.Abs(d)
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "tuskfish-meter"), err
}

// Run executes one command.
func (c *CLI) Run(ctx context.Context, args []string) error {
	if len(args) == 0 || commands[args[0]] == nil {
		c.say("%s", usageText)
		if len(args) == 0 || args[0] == "help" {
			return nil
		}
		return fmt.Errorf("unknown command: %s", args[0])
	}
	return commands[args[0]](c, ctx, args[1:])
}

func (c *CLI) say(format string, a ...any) { _, _ = fmt.Fprintf(c.Out, format, a...) }

func positional(args []string, names ...string) ([]string, []string, error) {
	if len(args) < len(names) {
		return nil, nil, fmt.Errorf("missing: %s", strings.Join(names[len(args):], ", "))
	}
	return args[:len(names)], args[len(names):], nil
}

func (c *CLI) init(context.Context, []string) error {
	if _, err := Create(c.Dir); err != nil {
		return err
	}
	c.say("Measurements folder created at %s. The price table is frozen.\n", c.Dir)
	return nil
}

func (c *CLI) request(_ context.Context, args []string) error {
	fs := flag.NewFlagSet("request", flag.ContinueOnError)
	phase := fs.String("phase", App, "pilot, app, tiebreak or extra")
	small := fs.Bool("small", false, "text, style or another small change")
	if err := fs.Parse(args); err != nil {
		return err
	}
	s, err := c.open()
	if err != nil {
		return err
	}
	c.say("Fill this in as if nobody would ask you anything later.\n")
	r := Request{Phase: *phase, Small: *small}
	for _, q := range []struct {
		text string
		to   *string
	}{{"What I want", &r.Want}, {"What it is for", &r.Purpose}, {"How I know it is ready", &r.Done}, {"What I do not want", &r.Avoid}} {
		if *q.to, err = c.Ask.Paragraph(q.text); err != nil {
			return err
		}
	}
	id, err := s.AddRequest(r)
	if err != nil {
		return err
	}
	c.say("Request %s stored. It does not change anymore.\n", id)
	if !r.Small {
		c.say("Now write the hidden script: meter script %s\n", id)
	}
	return nil
}

func (c *CLI) change(_ context.Context, args []string) error {
	pos, _, err := positional(args, "number of the feature")
	if err != nil {
		return err
	}
	s, err := c.open()
	if err != nil {
		return err
	}
	var n Change
	if n.Text, err = c.Ask.Paragraph("The new request"); err != nil {
		return err
	}
	when, err := c.Ask.Choice("When did it come up?", "in the interview or in the plan", "with the PR open", "after the merge")
	if err != nil {
		return err
	}
	n.When = []string{DuringPlan, DuringPR, AfterMerge}[when]
	contradicts, err := c.Ask.YesOrNo("Does it contradict a sentence of the original request?")
	if err != nil {
		return err
	}
	if contradicts {
		if n.Contradicts, err = c.Ask.Text("Copy the sentence of the original request"); err != nil {
			return err
		}
	}
	id, err := s.AddChange(pos[0], n)
	if err != nil {
		return err
	}
	c.say("New request %s stored. The second version will receive it at the same moment.\n", id)
	if contradicts {
		c.say("It changes the hidden script. Run: meter script %s\n", pos[0])
	}
	return nil
}

func (c *CLI) order(_ context.Context, args []string) error {
	pos, _, err := positional(args, "phase (tiebreak or extra)")
	if err != nil {
		return err
	}
	s, err := c.open()
	if err != nil {
		return err
	}
	id, err := s.DrawOrder(pos[0])
	if err != nil {
		return err
	}
	c.say("tuskfish goes first only on feature %s. On the other 5, the simple flow goes first.\n", id)
	return nil
}

func (c *CLI) message(_ context.Context, args []string) error {
	pos, _, err := positional(args, "number of the feature")
	if err != nil {
		return err
	}
	s, err := c.open()
	if err != nil {
		return err
	}
	st, err := s.State()
	if err != nil {
		return err
	}
	f, err := st.feature(pos[0])
	if err != nil {
		return err
	}
	c.say("%s", Message(f))
	return nil
}

type versionArgs struct{ feature, flow, repo, commit string }

func parseVersion(name string, args []string) (versionArgs, error) {
	pos, rest, err := positional(args, "number of the feature", "flow (tuskfish or simple)")
	if err != nil {
		return versionArgs{}, err
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	repo := fs.String("repo", ".", "folder of the app")
	commit := fs.String("commit", "HEAD", "commit of the version")
	if err := fs.Parse(rest); err != nil {
		return versionArgs{}, err
	}
	return versionArgs{pos[0], pos[1], *repo, *commit}, checkFlow(pos[1])
}

// pack saves a version and proves that it opens from scratch.
func (c *CLI) pack(ctx context.Context, s *Store, v versionArgs, moment string) error {
	if c.SkipPackage {
		return nil
	}
	name := strings.Join([]string{v.feature, v.flow, moment}, "-")
	c.say("Saving the package %s and opening it from scratch, without internet...\n", name)
	if err := s.Save(ctx, v.repo, v.commit, name); err != nil {
		return c.setAside(s, name, err)
	}
	i, err := s.OpenPackage(ctx, name, false)
	if err != nil {
		return c.setAside(s, name, err)
	}
	i.Close()
	return nil
}

// setAside renames a package that failed, so the next try starts clean and
// nothing is lost.
func (c *CLI) setAside(s *Store, name string, cause error) error {
	from := s.path("packages", name)
	if err := os.Rename(from, from+"-failed-"+s.Now().Format("20060102T150405")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.Join(cause, err)
	}
	return cause
}

// begin opens a version whose script is ready, and reads the quota first.
func (c *CLI) begin(ctx context.Context, s *Store, v versionArgs) (*Feature, error) {
	st, err := s.State()
	if err != nil {
		return nil, err
	}
	f, err := st.feature(v.feature)
	if err != nil {
		return nil, err
	}
	if !c.SkipPackage {
		if err := f.ready(); err != nil {
			return nil, err
		}
	}
	return s.Start(v.feature, v.flow, v.commit, c.quota(ctx, s))
}

// quota never stops the work: a reading that fails is only missing data.
func (c *CLI) quota(ctx context.Context, s *Store) *float64 {
	points, err := s.weekly(ctx)
	if err != nil || points == nil && s.Agents != nil {
		c.say("WARNING: the quota was not read and stays blank. %v\n", err)
	}
	return points
}

// keep copies the records of a version before they disappear.
func (c *CLI) keep(ctx context.Context, s *Store, v versionArgs) error {
	if c.SkipPackage {
		return nil
	}
	from := ""
	if v.flow == Tuskfish {
		dirs, err := config.UserDirs()
		if err != nil {
			return err
		}
		if from, err = tuskfishFeature(dirs.State, v.feature); err != nil {
			return err
		}
	}
	return s.keepRecords(ctx, v.feature, v.flow, from)
}

func (c *CLI) start(ctx context.Context, args []string) error {
	v, err := parseVersion("start", args)
	if err != nil {
		return err
	}
	s, err := c.open()
	if err != nil {
		return err
	}
	f, err := c.begin(ctx, s, v)
	if err != nil {
		return err
	}
	if err := c.pack(ctx, s, v, "before"); err != nil {
		c.say("WARNING: the version was opened, but the package of the previous state failed. The check of earlier functions will need it.\n")
		return err
	}
	c.say("Version %s of feature %s opened.\n", v.flow, v.feature)
	if v.flow == Tuskfish && f.Reading != nil && !*f.Reading {
		c.say("The draw turned off the Spec Reviewer for this feature. Start it with: tuskfish chat -meter %s -skip-review\n", v.feature)
	}
	if f.Flows[other(v.flow)] != nil {
		c.say("This is the second version: do not show the agent the code, the spec, the plan or the PR of the first one.\n")
		for _, ch := range f.Changes {
			c.say("New request %s, to be given %q: %s\n", ch.ID, ch.When, ch.Text)
		}
	}
	return nil
}

func (c *CLI) correction(_ context.Context, args []string) error {
	v, err := parseVersion("correction", args)
	if err != nil {
		return err
	}
	s, err := c.open()
	if err != nil {
		return err
	}
	if _, _, err := s.open(v.feature, v.flow); err != nil {
		return err
	}
	var k Correction
	if k.Text, err = c.Ask.Paragraph("What you asked to change"); err != nil {
		return err
	}
	class, err := c.Ask.Choice("Can you point to the sentence of the request that the result breaks?", "yes, it is rework", "no, it is a new request", "I don't know")
	if err != nil {
		return err
	}
	k.Class = []string{"rework", "new", "unknown"}[class]
	if err := s.AddCorrection(v.feature, v.flow, k); err != nil {
		return err
	}
	c.say("Correction recorded.\n")
	if k.Class == "new" {
		c.say("Record the new request too, so that the other version receives it: meter change %s\n", v.feature)
	}
	return nil
}

func (c *CLI) askFinish(f *Finish) error {
	i, err := c.Ask.Choice("How did this version end?", "with a merge", "stopped without a merge")
	if err != nil {
		return err
	}
	f.Delivered = i == 0
	if !f.Delivered {
		if f.Reason, err = c.Ask.Text("Why did it stop?"); err != nil {
			return err
		}
	}
	missing, err := c.Ask.Paragraph(`What is missing to use the feature today? One thing per line, "nothing" or "I don't know"`)
	if err != nil {
		return err
	}
	switch strings.ToLower(missing) {
	case "nothing":
		f.Missing = []string{}
	case "i don't know", "i do not know":
	default:
		f.Missing = strings.Split(missing, "\n")
	}
	return nil
}

func (c *CLI) closable(ctx context.Context, s *Store, v versionArgs) error {
	f, _, err := s.open(v.feature, v.flow)
	if err != nil || c.SkipPackage {
		return err
	}
	return errors.Join(f.ready(), c.keep(ctx, s, v))
}

func (c *CLI) finish(ctx context.Context, args []string) error {
	v, err := parseVersion("finish", args)
	if err != nil {
		return err
	}
	s, err := c.open()
	if err != nil {
		return err
	}
	if err := c.closable(ctx, s, v); err != nil {
		return err
	}
	fin := Finish{Commit: v.commit}
	if err := c.askFinish(&fin); err != nil {
		return err
	}
	if err := c.pack(ctx, s, v, "after"); err != nil {
		if fin.Delivered {
			return fmt.Errorf("the version stays open until the package opens: %w", err)
		}
		c.say("The app of this version does not open: it counts as 10 errors in the script. %v\n", err)
		fin.Broken = true
	}
	fin.Quota = c.quota(ctx, s)
	u, err := s.CloseVersion(v.feature, v.flow, fin)
	if err != nil {
		return err
	}
	c.say("Version %s of feature %s closed.\n", v.flow, v.feature)
	if u.USD == nil {
		c.say("WARNING: the cost stayed blank, because data is missing: %s\n", u.Problem)
	}
	c.say("Models used: %s\n", strings.Join(u.Models, "; "))
	return nil
}

func (c *CLI) status(context.Context, []string) error {
	s, err := c.open()
	if err != nil {
		return err
	}
	st, err := s.State()
	if err != nil {
		return err
	}
	c.say("Record intact. %d requests.\n", len(st.Order))
	for _, id := range st.Order {
		f := st.Features[id]
		c.say("%s  %-8s  %s\n", id, f.Request.Phase, describe(f))
	}
	for _, w := range Expensive(st) {
		c.say("WARNING: %s cost more than 3 times the usual of its own flow.\n", w)
	}
	return nil
}

func describe(f *Feature) string {
	var parts []string
	for _, flow := range []string{Tuskfish, Simple} {
		v, state := f.Flows[flow], "to do"
		switch {
		case v != nil && v.Finished == nil:
			state = "open"
		case v != nil && v.Finish.Usage.USD == nil:
			state = "ready, without cost"
		case v != nil:
			state = "ready"
		}
		parts = append(parts, flow+": "+state)
	}
	return strings.Join(parts, "  ")
}

func (c *CLI) collect(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("collect", flag.ContinueOnError)
	listen := fs.String("listen", "127.0.0.1:4318", "address")
	out := fs.String("out", filepath.Join(c.Dir, "telemetry.jsonl"), "file")
	box := fs.Bool("container", false, "runs in a container, on the agents' network, and gives the terminal back")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *box {
		return c.contain(ctx)
	}
	f, err := os.OpenFile(*out, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close() //nolint:errcheck // every write is checked by the collector
	srv := &http.Server{Addr: *listen, Handler: &telemetry.Collector{Out: f}, ReadHeaderTimeout: 10 * time.Second}
	context.AfterFunc(ctx, func() { _ = srv.Close() })
	c.say("Receiving telemetry at %s\n", *listen)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Commands lists the command names, for tests and completion.
func Commands() []string {
	var out []string
	for name := range commands {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}
