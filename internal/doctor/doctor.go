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
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/flow"
	"github.com/lbcosta/tuskfish/internal/github"
	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/login"
	"github.com/lbcosta/tuskfish/internal/sandbox"
	"github.com/lbcosta/tuskfish/internal/screen"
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

// report writes the screen of the checks, what failed first, and says whether
// all passed.
func report(out io.Writer, lines []Line) bool {
	style := screen.Of(out)
	blocks := map[bool][]string{}
	for _, l := range lines {
		word, paint := "PASSED", style.Green
		if !l.OK {
			word, paint = "FAILED", style.Red
		}
		parts := strings.Split(word+"  "+l.Text, "\n")
		for i := range parts {
			if i > 0 {
				parts[i] = "        " + parts[i]
			}
			parts[i] = screen.Wrap(parts[i], "        ", style.Width)
		}
		parts[0] = paint(word) + strings.TrimPrefix(parts[0], word)
		blocks[l.OK] = append(blocks[l.OK], strings.Join(parts, "\n")+"\n")
	}
	failed := len(blocks[false])
	for _, ok := range []bool{false, true} {
		if len(blocks[ok]) > 0 {
			_, _ = fmt.Fprintf(out, "%s\n", strings.Join(blocks[ok], ""))
		}
	}
	switch failed {
	case 0:
		_, _ = fmt.Fprintln(out, style.Green("Ready."))
	case 1:
		_, _ = fmt.Fprintln(out, style.Red("1 thing to fix, listed at the top."))
	default:
		_, _ = fmt.Fprintln(out, style.Red(fmt.Sprintf("%d things to fix, listed at the top.", failed)))
	}
	return failed == 0
}

// Run prints every check and fails if any did.
func (d Doctor) Run(ctx context.Context) error {
	if !report(d.Out, slices.Concat(d.project(ctx), d.machine(ctx), d.models(ctx))) {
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
		result(help(gh, "Create the repository in https://github.com/new and run: git remote add origin ADDRESS"), "the project has a GitHub address"),
		result(NoClaudeFile(d.Repo.Dir), "no CLAUDE.md takes the place of AGENTS.md"),
		result(MemoryOff(d.Repo.Dir), "Claude's automatic memory is off"),
		result(exists(d.Repo.Dir, "constitution.md", "the constitution interview"), "the constitution exists"),
	}
	c, err := config.Load(filepath.Join(d.Repo.Dir, config.File))
	lines = append(lines, result(err, config.File+" is valid"))
	if err != nil {
		return lines
	}
	files, err := d.Repo.Git(ctx, "ls-files", "-co", "--exclude-standard", "--", "AGENTS.md", "*/AGENTS.md")
	if err == nil {
		err = AgentsSize(d.Repo.Dir, strings.Fields(files), c.Context.MaxLines)
	}
	lines = append(lines, result(err, "AGENTS.md is within the line limit"))
	lines = append(lines, result(CIPinned(d.Repo.Dir), "the CI uses a fixed version of tuskfish"))
	return append(lines, d.github(ctx, c.Maintainer)...)
}

// CIPinned fails unless the project's workflow runs one exact tuskfish: a
// commit that it installs, or a published program that it checks.
func CIPinned(root string) error {
	b, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "tuskfish.yml"))
	if err != nil {
		return errors.New(".github/workflows/tuskfish.yml is missing. Run: tuskfish init")
	}
	if published.Match(b) {
		if !checked.Match(b) {
			return help(errors.New(".github/workflows/tuskfish.yml downloads tuskfish without checking its SHA-256"), "Put the line back: tuskfish upgrade")
		}
		return nil
	}
	if !installed.Match(b) {
		return help(errors.New(".github/workflows/tuskfish.yml needs the number of a tuskfish commit after the @"), "Copy the number of the newest one from https://github.com/lbcosta/tuskfish/commits/main")
	}
	return nil
}

var (
	installed = regexp.MustCompile(`tuskfish/cmd/tuskfish@[0-9a-f]{12,40}\s`)
	published = regexp.MustCompile(`tuskfish/releases/download/`)
	checked   = regexp.MustCompile(`tuskfish/releases/download/build-[0-9a-f]{12}/tuskfish\n\s*echo "[0-9a-f]{64}  \$RUNNER_TEMP/tuskfish" \| sha256sum -c\n`)
)

func (d Doctor) github(ctx context.Context, maintainer string) []Line {
	owner, name, err := d.Repo.GitHub(ctx)
	if err != nil {
		return nil // already in the list
	}
	token, err := d.Logins.GitHub()
	if err != nil {
		return []Line{result(help(err, tokenHelp(owner, name)), "")}
	}
	client := github.Client{Token: token, Owner: owner, Name: name}
	account, err := client.Agent(ctx, maintainer)
	lines := []Line{result(help(err, tokenHelp(owner, name)+"\nTo invite the agents' account: https://github.com/"+owner+"/"+name+"/settings/access"), "GitHub token of the account "+account+", which is not yours")}
	if err != nil {
		return lines
	}
	required, err := client.Required(ctx)
	if err != nil {
		return append(lines, result(err, ""))
	}
	approvals, err := client.Approvals(ctx)
	if err == nil {
		err = help(Protected(required, approvals), protectionHelp(owner, name))
	}
	return append(lines, result(err, "main only accepts PRs with your approval, the CI and the seal of Verify"))
}

// help adds to a failure where to solve it and what to do there.
func help(err error, how string) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w\n%s", err, how)
}

func tokenHelp(owner, name string) string {
	// GitHub does not let a fine-grained token write to a project where the
	// account is only a collaborator.
	return "Signed in to the agents' account, open https://github.com/settings/tokens/new\n" +
		"- It must be a classic token, and the account must have access to no other project than " + owner + "/" + name + "\n" +
		"- Scopes: public_repo if the project is public, or repo if it is private\n" +
		"Then run: tuskfish login github"
}

func protectionHelp(owner, name string) string {
	return "Open https://github.com/" + owner + "/" + name + "/settings/branches and edit the rule of main, or add one\n" +
		"- Require a pull request before merging, with Require approvals set to 1\n" +
		"- Require status checks to pass before merging: " + flow.Job + " and " + github.Seal + "\n" +
		"- Do not allow bypassing the above settings"
}

// Protected fails if a merge could happen without the maintainer's approval,
// without the CI or without the seal.
func Protected(required []string, approvals int) error {
	if approvals < 1 {
		return errors.New("main accepts a merge that nobody approved")
	}
	for _, want := range []string{flow.Job, github.Seal} {
		if !slices.Contains(required, want) {
			return fmt.Errorf("the protection of main does not require %q", want)
		}
	}
	return nil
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
