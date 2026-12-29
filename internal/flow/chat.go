package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/login"
	"github.com/lbcosta/tuskfish/internal/sandbox"
	"github.com/lbcosta/tuskfish/internal/scaffold"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

const pluginPath = "/opt/tuskfish"

// Interview is a conversation with Claude inside the container.
type Interview struct {
	Docker sandbox.Docker
	Logins login.Store
	Config config.Config
	Env    map[string]string
}

// Spec opens, or resumes, the interview that writes a feature's spec. The
// container can write only in the feature's folder and in the glossary.
func (i Interview) Spec(ctx context.Context, f *feature.Feature) error {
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
	}
	return i.open(ctx, home, mounts, scaffold.Values{ID: f.ID, MaxCriteria: i.Config.Spec.MaxCriteria}, args)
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
	if err := welcome(home); err != nil {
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
		Image: image, Net: sandbox.Agents, Terminal: true, Command: command, Env: i.Env,
		Mounts:  append(mounts, sandbox.Mount{Host: home, Path: sandbox.Home}, sandbox.Mount{Host: plugin, Path: pluginPath, ReadOnly: true}),
		Secrets: map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": token},
		Stdin:   os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
	})
}

// welcome skips the first-use screens, which ask for a login that the
// container already has.
func welcome(home string) error {
	dir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, ".claude.json")
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	b, err := json.Marshal(map[string]any{
		"hasCompletedOnboarding": true,
		"projects":               map[string]any{sandbox.Work: map[string]any{"hasTrustDialogAccepted": true}},
	})
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

func resumable(home string) bool {
	found, err := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", "*.jsonl"))
	return err == nil && len(found) > 0
}

// Constitution opens the interview on a copy of the project and returns the
// files it changed, which are only the constitution and the ADRs. Nothing
// reaches the project before the maintainer agrees.
func (i Interview) Constitution(ctx context.Context, repo gitx.Repo) (dir string, changed []string, remove func(), err error) {
	dir, remove, err = tempDir()
	if err != nil {
		return "", nil, nil, err
	}
	defer func() {
		if err != nil {
			remove()
		}
	}()
	if err := copyLive(ctx, repo, dir); err != nil {
		return "", nil, nil, err
	}
	home, removeHome, err := tempDir()
	if err != nil {
		return "", nil, nil, err
	}
	defer removeHome()
	mounts := sandbox.Workspace(dir, sandbox.Protected)
	if err := i.open(ctx, home, mounts, scaffold.Values{}, []string{"/tuskfish:constitution"}); err != nil {
		return "", nil, nil, err
	}
	changed, err = constitutionFiles(repo.Dir, dir)
	return dir, changed, remove, err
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
