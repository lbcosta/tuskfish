// Package doctor checks that a project and this computer are ready for a run.
package doctor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/login"
	"github.com/lbcosta/tuskfish/internal/sandbox"
)

// Line is one thing checked.
type Line struct {
	OK   bool
	Text string
}

// Doctor checks one project.
type Doctor struct {
	Repo   gitx.Repo
	Docker sandbox.Docker
	Logins login.Store
	Out    io.Writer
}

// ErrFailed means at least one check failed. The details were printed.
var ErrFailed = errors.New("the environment is not ready. Fix what shows as FAILED")

// Run prints every check and fails if any did.
func (d Doctor) Run(ctx context.Context) error {
	ok := true
	show := func(lines []Line) {
		for _, l := range lines {
			word := "PASSED"
			if !l.OK {
				word, ok = "FAILED", false
			}
			_, _ = fmt.Fprintf(d.Out, "%s  %s\n", word, l.Text)
		}
	}
	show(d.project(ctx))
	show(d.machine(ctx))
	if !ok {
		return ErrFailed
	}
	return nil
}

func result(err error, good string) Line {
	if err != nil {
		return Line{Text: err.Error()}
	}
	return Line{OK: true, Text: good}
}

func (d Doctor) project(ctx context.Context) []Line {
	_, _, gh := d.Repo.GitHub(ctx)
	lines := []Line{
		result(gh, "the project is on GitHub"),
		result(NoClaudeFile(d.Repo.Dir), "no CLAUDE.md takes the place of AGENTS.md"),
		result(MemoryOff(d.Repo.Dir), "Claude's automatic memory is off"),
		result(exists(d.Repo.Dir, "constitution.md", "the constitution interview"), "the constitution exists"),
	}
	c, err := config.Load(filepath.Join(d.Repo.Dir, config.File))
	lines = append(lines, result(err, "o "+config.File+" is valid"))
	if err != nil {
		return lines
	}
	if p := c.Pending(); len(p) > 0 {
		lines = append(lines, Line{Text: "choose in " + config.File + " the model of: " + strings.Join(p, ", ")})
	}
	files, err := d.Repo.Git(ctx, "ls-files", "-co", "--exclude-standard", "--", "AGENTS.md", "*/AGENTS.md")
	if err == nil {
		err = AgentsSize(d.Repo.Dir, strings.Fields(files), c.Context.MaxLines)
	}
	return append(lines, result(err, "AGENTS.md is within the line limit"))
}

func exists(root, name, how string) error {
	if _, err := os.Stat(filepath.Join(root, name)); err != nil {
		return fmt.Errorf("%s is missing. It comes from %s", name, how)
	}
	return nil
}

// NoClaudeFile fails if a CLAUDE.md exists in the project's root or above it:
// Claude Code would then ignore AGENTS.md.
func NoClaudeFile(root string) error {
	for dir := root; ; dir = filepath.Dir(dir) {
		entries, err := os.ReadDir(dir)
		if err != nil && dir == root {
			return err
		}
		for _, e := range entries {
			if slices.Contains([]string{"claude.md", "claude.local.md"}, strings.ToLower(e.Name())) {
				return fmt.Errorf("%s makes Claude ignore AGENTS.md. Remove that file", filepath.Join(dir, e.Name()))
			}
		}
		if dir == filepath.Dir(dir) {
			return nil
		}
	}
}

// MemoryOff fails unless the project turns Claude Code's own notes off.
func MemoryOff(root string) error {
	b, err := os.ReadFile(filepath.Join(root, ".claude", "settings.json"))
	if err != nil {
		return errors.New(".claude/settings.json is missing. Run: tuskfish init")
	}
	var s struct {
		AutoMemoryEnabled *bool `json:"autoMemoryEnabled"`
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("invalid .claude/settings.json: %w", err)
	}
	if s.AutoMemoryEnabled == nil || *s.AutoMemoryEnabled {
		return errors.New(`.claude/settings.json needs "autoMemoryEnabled": false`)
	}
	return nil
}

// AgentsSize fails if there is no AGENTS.md or one of them is too long.
func AgentsSize(root string, files []string, limit int) error {
	if !slices.Contains(files, "AGENTS.md") {
		return errors.New("AGENTS.md is missing. Run: tuskfish init")
	}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			return err
		}
		if n := bytes.Count(b, []byte("\n")); n > limit {
			return fmt.Errorf("%s has %d lines, and the limit is %d", f, n, limit)
		}
	}
	return nil
}

func (d Doctor) machine(ctx context.Context) []Line {
	var lines []Line
	_, err := d.Logins.Claude()
	good := "Claude login"
	if at, e := d.Logins.ClaudeExpires(); err == nil && e == nil {
		good += ", valid until " + at.Format("2006-01-02")
		if time.Until(at) < 15*24*time.Hour {
			good += ". Renew it soon with: tuskfish login claude"
		}
	}
	lines = append(lines, result(err, good))
	_, err = d.Logins.Gemini()
	lines = append(lines, result(err, "Gemini login"))
	if err := d.Docker.EnsureNetwork(ctx); err != nil {
		return append(lines, Line{Text: err.Error()})
	}
	lines = append(lines, Line{OK: true, Text: "agents' network isolated, with the filter up"})
	for _, a := range []struct{ image, command string }{{sandbox.Claude, "claude"}, {sandbox.Gemini, "agy"}} {
		lines = append(lines, d.container(ctx, a.image, a.command)...)
	}
	return lines
}

func (d Doctor) container(ctx context.Context, name, command string) []Line {
	image, err := d.Docker.Image(ctx, name)
	if err != nil {
		return []Line{{Text: err.Error()}}
	}
	var out bytes.Buffer
	err = d.Docker.Run(ctx, sandbox.Box{Image: image, Command: []string{command, "--version"}, Stdout: &out, Timeout: time.Minute})
	version, _, _ := strings.Cut(out.String(), "\n")
	lines := []Line{result(err, fmt.Sprintf("container of %s: version %s", name, version))}
	probed, err := Isolation(ctx, d.Docker, image)
	if err != nil {
		return append(lines, Line{Text: err.Error()})
	}
	for _, l := range probed {
		if !l.OK {
			l.Text = "container of " + name + ": " + l.Text
			lines = append(lines, l)
		}
	}
	if !slices.ContainsFunc(probed, func(l Line) bool { return !l.OK }) {
		lines = append(lines, Line{OK: true, Text: fmt.Sprintf("container of %s: %d attempts to escape, none worked", name, len(probed))})
	}
	return lines
}
