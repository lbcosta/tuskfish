package flow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sync"
	"time"

	"github.com/lbcosta/tuskfish/internal/checks"
	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/sandbox"
	"github.com/lbcosta/tuskfish/internal/spec"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

// CI repeats the checks that use no AI, on the current commit against main.
type CI struct {
	Repo   gitx.Repo
	Checks checks.Checker
	Out    io.Writer
	now    func() time.Time // time.Now, if nil
}

var specFile = regexp.MustCompile(`^specs/(\d{3})-[^/]+/spec\.md$`)

// Run fails if any check does. It ends by saying how long each part took.
func (c CI) Run(ctx context.Context) error {
	base, err := c.Repo.Git(ctx, "merge-base", "HEAD", "origin/main")
	if err != nil {
		return fmt.Errorf("origin/main not found: %w", err)
	}
	// The limits come from main, so a pull request cannot loosen its own.
	text, err := c.Repo.Show(ctx, "origin/main", config.File)
	if err != nil {
		return err
	}
	// main may still have the file of an older tuskfish, in the pull request
	// that upgrades the project.
	text, _ = config.Upgrade(text)
	cfg, err := config.Parse([]byte(text))
	if err != nil {
		return err
	}
	top, err := os.MkdirTemp("", "tuskfish-ci-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(top) }()
	in := &inspection{dir: top + "/head", base: top + "/base"}
	spent := newTimes(c.now)
	defer spent.print(c.Out)
	c.Checks.Containers = timed{c.Checks.Containers, spent, in}
	if err := c.copies(ctx, spent, base, in); err != nil {
		return err
	}
	for _, dir := range []string{in.base, in.dir} {
		if err := c.modules(doing(ctx, "download modules"), dir); err != nil {
			return err
		}
	}
	if os.Getenv("MEASURE_PARALLEL") != "" {
		return c.parallel(ctx, cfg, in)
	}
	return c.stages(ctx, cfg, in)
}

// parallel is a prototype, only to measure: images first, then the steps at once.
func (c CI) parallel(ctx context.Context, cfg config.Config, in *inspection) error {
	var wg sync.WaitGroup
	for _, image := range []string{sandbox.Checks, sandbox.Semgrep} {
		wg.Go(func() {
			if _, err := c.Checks.Containers.Image(ctx, image); err != nil {
				c.say("ERROR %v", err)
			}
		})
	}
	wg.Wait()
	f := &Flow{Config: cfg, Checks: c.Checks, Out: c.Out}
	list := []stage{{"tests", "", c.tests}, {"static", "", f.static}, {"dependencies", "", f.dependencies}, {"security", "", f.security}}
	bad := make([]*failure, len(list))
	errs := make([]error, len(list))
	for i, s := range list {
		wg.Go(func() {
			own := *in
			bad[i], errs[i] = s.run(doing(ctx, s.name), &own)
		})
	}
	wg.Wait()
	for i, s := range list {
		c.say("%v  %s %v", bad[i] == nil, s.name, errs[i])
	}
	return errors.Join(errs...)
}

func (c CI) say(format string, a ...any) { _, _ = fmt.Fprintf(c.Out, format+"\n", a...) }

func (c CI) copies(ctx context.Context, spent *times, base string, in *inspection) error {
	defer spent.start("export the copies")()
	all := func(string) bool { return true }
	return errors.Join(workspace.Export(ctx, c.Repo, "HEAD", in.dir, all), workspace.Export(ctx, c.Repo, base, in.base, all))
}

func (c CI) modules(ctx context.Context, dir string) error {
	gomod, err := workspace.Read(dir, "go.mod")
	if err != nil {
		return err
	}
	gosum, _ := workspace.Read(dir, "go.sum") // a project without packages has none
	_, _, err = c.Checks.Download(ctx, gomod, gosum)
	return err
}

func (c CI) stages(ctx context.Context, cfg config.Config, in *inspection) error {
	f := &Flow{Config: cfg, Checks: c.Checks, Out: c.Out}
	ok := true
	for _, s := range []stage{{"tests", "", c.tests}, {"static", "", f.static}, {"dependencies", "", f.dependencies}, {"security", "", f.security}} {
		in.notes = nil
		bad, err := s.run(doing(ctx, s.name), in)
		if err != nil {
			return fmt.Errorf("the %s step did not finish: %w", s.name, err)
		}
		if bad == nil {
			f.say("PASSED  %s", s.name)
		} else {
			f.say("FAILED  %s\n- %s", s.name, bad.goal)
			ok = false
		}
		for _, n := range in.notes {
			f.say("        note: %s", n)
		}
	}
	if !ok {
		return errors.New("the tuskfish CI failed")
	}
	return nil
}

// tests requires every test to pass, and every functional criterion of every
// spec to have a test that passes.
func (c CI) tests(ctx context.Context, in *inspection) (*failure, error) {
	r, err := c.Checks.Tests(ctx, in.dir)
	if err != nil {
		return nil, err
	}
	problems := suite(r)
	files, err := workspace.List(in.dir, "specs")
	if err != nil {
		return nil, err
	}
	for _, name := range files {
		m := specFile.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		text, err := workspace.Read(in.dir, name)
		if err != nil {
			return nil, err
		}
		for _, id := range missing(spec.Parse(text), m[1], r) {
			problems = append(problems, name+": "+id+" has no acceptance test that passes")
		}
	}
	return failed(problems), nil
}
