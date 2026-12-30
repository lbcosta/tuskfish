package flow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lbcosta/tuskfish/internal/agent"
	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/login"
	"github.com/lbcosta/tuskfish/internal/sandbox"
	"github.com/lbcosta/tuskfish/internal/scaffold"
	"github.com/lbcosta/tuskfish/internal/telemetry"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

const pluginPath = "/opt/tuskfish"

// Interview is a conversation with Claude inside the container.
type Interview struct {
	Docker agent.Containers
	Logins login.Store
	Config config.Config
	Env    map[string]string
}

// Spec opens, or resumes, the interview that writes a feature's spec. The
// container can write only in the feature's folder and in the glossary. say,
// when it is not empty, is the first message of an interview that goes on.
func (i Interview) Spec(ctx context.Context, f *feature.Feature, say string) error {
	folder := filepath.Join(f.Tree, filepath.FromSlash(f.Folder()))
	for _, d := range []string{folder, ReviewDir(f)} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	// A file can only be mounted if it exists.
	if _, err := workspace.Read(f.Tree, glossary); errors.Is(err, fs.ErrNotExist) {
		if err := workspace.Write(f.Tree, glossary, "# Glossary\n"); err != nil {
			return err
		}
	}
	mounts := []sandbox.Mount{
		{Host: f.Tree, Path: sandbox.Work, ReadOnly: true},
		{Host: filepath.Join(f.Tree, glossary), Path: sandbox.Work + "/" + glossary},
		{Host: folder, Path: sandbox.Work + "/" + f.Folder()},
		{Host: ReviewDir(f), Path: "/review", ReadOnly: true},
	}
	home := filepath.Join(f.Dir, "interview")
	args := []string{"/tuskfish:spec " + f.Folder()}
	if resumable(home) {
		args = []string{"--continue"}
		if say != "" {
			args = append(args, say)
		}
	}
	err := i.open(ctx, home, mounts, scaffold.Values{ID: f.ID, MaxCriteria: i.Config.Spec.MaxCriteria}, args)
	return errors.Join(err, i.recordCost(f, home))
}

// recordCost adds to the feature's records what the interview cost since the
// last time. A conversation that cannot be priced is recorded as a problem: it
// never fails the interview.
func (i Interview) recordCost(f *feature.Feature, home string) error {
	out := agent.Outcome{Agent: "planner", Step: telemetry.ChatStep, Model: i.Config.Models["planner"].Model, Effort: i.Config.Models["planner"].Effort}
	total, calls, err := conversationCost(home)
	if err == nil && calls == 0 {
		return nil
	}
	if err := f.Reload(); err != nil {
		return err
	}
	if err != nil {
		out.Problem = "the cost of the interview is unknown: " + err.Error()
		return f.Record("session", out)
	}
	out.Total, out.CostUSD = total, total
	if total >= f.ChatUSD {
		out.CostUSD = total - f.ChatUSD
	}
	if err := f.Record("session", out); err != nil {
		return err
	}
	f.ChatUSD = total
	return f.Save()
}

// conversationCost prices every conversation of a home folder together, so a
// call that was copied to a second file counts once.
func conversationCost(home string) (float64, int, error) {
	prices, err := telemetry.ParsePrices(telemetry.DefaultPrices)
	if err != nil {
		return 0, 0, err
	}
	var all []io.Reader
	for _, name := range conversations(home) {
		b, err := os.ReadFile(name) //nolint:gosec // a conversation in the feature's own folder
		if err != nil {
			return 0, 0, err
		}
		all = append(all, bytes.NewReader(b), strings.NewReader("\n"))
	}
	return telemetry.ConversationCost(io.MultiReader(all...), prices)
}

func (i Interview) open(ctx context.Context, home string, mounts []sandbox.Mount, v scaffold.Values, args []string) error {
	token, err := i.Logins.Claude()
	if err != nil {
		return err
	}
	if err := i.Docker.EnsureNetwork(ctx); err != nil {
		return err
	}
	image, err := i.Docker.Image(ctx, sandbox.Claude)
	if err != nil {
		return err
	}
	if err := agent.Welcome(home); err != nil {
		return err
	}
	plugin, remove, err := tempDir()
	if err != nil {
		return err
	}
	defer remove()
	if _, _, err := scaffold.Write(plugin, scaffold.Plugin, v); err != nil {
		return err
	}
	m := i.Config.Models["planner"]
	tools := "Read,Glob,Grep,Write,Edit,WebSearch,AskUserQuestion,Skill"
	command := append([]string{
		"claude", "--plugin-dir", pluginPath, "--model", m.Model, "--effort", m.Effort, "--tools", tools,
		"--allowedTools", "Read,Glob,Grep,WebSearch,Skill", "--permission-mode", "acceptEdits",
		"--setting-sources", "project", "--strict-mcp-config",
	}, args...)
	return i.Docker.Run(ctx, sandbox.Box{
		Name: "interview", Image: image, Net: sandbox.Agents, Terminal: true, Command: command, Env: i.Env,
		Mounts:  append(mounts, sandbox.Mount{Host: home, Path: sandbox.Home}, sandbox.Mount{Host: plugin, Path: pluginPath, ReadOnly: true}),
		Secrets: map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": token},
		Stdin:   os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
	})
}

func conversations(home string) []string {
	found, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", "*.jsonl")) // the pattern is valid
	return found
}

func resumable(home string) bool { return len(conversations(home)) > 0 }

// Draft is the interview of the constitution that is not approved yet: a copy
// of the project, where the text is written, and the conversation. It outlives
// the interview, so a refusal loses nothing.
type Draft struct{ Dir string }

// Work is the copy of the project.
func (d Draft) Work() string { return filepath.Join(d.Dir, "work") }

func (d Draft) home() string { return filepath.Join(d.Dir, "interview") }

// Exists tells if there is an interview to go back to.
func (d Draft) Exists() bool { return resumable(d.home()) }

// Keep copies the conversation to a folder of its own in dir, named after the
// time of the approval.
func (d Draft) Keep(dir string, at time.Time) error {
	to := filepath.Join(dir, "constitution-conversations", at.Format("2006-01-02-150405"))
	if err := os.MkdirAll(to, 0o700); err != nil {
		return err
	}
	for _, name := range conversations(d.home()) {
		b, err := os.ReadFile(name) //nolint:gosec // a conversation in the draft's own folder
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(to, filepath.Base(name)), b, 0o600); err != nil { //nolint:gosec // the name is a file that was just listed
			return err
		}
	}
	return nil
}

// Discard deletes the text and the conversation.
func (d Draft) Discard() error { return os.RemoveAll(d.Dir) }

// begin copies the project, unless it goes back to an interview.
func (d Draft) begin(ctx context.Context, repo gitx.Repo) (args []string, err error) {
	if d.Exists() {
		return []string{"--continue"}, nil
	}
	if err := d.Discard(); err != nil {
		return nil, err
	}
	for _, dir := range []string{d.Work(), d.home()} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	return []string{"/tuskfish:constitution"}, copyLive(ctx, repo, d.Work())
}

// Constitution opens the interview on a copy of the project and returns the
// files it changed, which are only the constitution and the ADRs. Nothing
// reaches the project before the maintainer agrees.
func (i Interview) Constitution(ctx context.Context, repo gitx.Repo, d Draft) ([]string, error) {
	args, err := d.begin(ctx, repo)
	if err != nil {
		return nil, err
	}
	if err := i.open(ctx, d.home(), sandbox.Workspace(d.Work(), sandbox.Protected), scaffold.Values{}, args); err != nil {
		return nil, err
	}
	return constitutionFiles(repo.Dir, d.Work())
}

func copyLive(ctx context.Context, repo gitx.Repo, dir string) error {
	files, err := repo.Git(ctx, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return err
	}
	for f := range strings.SplitSeq(files, "\x00") {
		if f == "" {
			continue
		}
		text, err := workspace.Read(repo.Dir, f)
		if errors.Is(err, fs.ErrNotExist) {
			continue // deleted, but not committed yet
		}
		if err != nil {
			return err
		}
		if err := workspace.Write(dir, f, text); err != nil {
			return err
		}
	}
	return nil
}

func constitutionFiles(before, after string) ([]string, error) {
	files, err := workspace.List(after, "docs/adr")
	if err != nil {
		return nil, err
	}
	files = append(files, "constitution.md")
	var out []string
	for _, f := range files {
		text, err := workspace.Read(after, f)
		if err != nil {
			return nil, fmt.Errorf("the interview ended without %s: %w", f, err)
		}
		if old, err := workspace.Read(before, f); err != nil || old != text {
			out = append(out, f)
		}
	}
	slices.Sort(out)
	return out, nil
}
