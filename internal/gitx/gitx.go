// Package gitx runs git without the maintainer's personal settings. A signing
// key, a hook or a rewritten address there would change what tuskfish does.
package gitx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// Repo is a working tree.
type Repo struct {
	Dir   string
	env   []string
	input string
}

// WithEnv returns the same repository with extra variables for git.
func (r Repo) WithEnv(env ...string) Repo {
	r.env = append(append([]string{}, r.env...), env...)
	return r
}

// WithInput returns the same repository with text for git's standard input.
func (r Repo) WithInput(text string) Repo {
	r.input = text
	return r
}

// Open returns the project that holds dir. Inside the folder of a feature, it
// returns the main folder of the same project.
func Open(ctx context.Context, dir string) (Repo, error) {
	common, err := Repo{Dir: dir}.Git(ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return Repo{}, errors.New("this folder is not in a Git repository")
	}
	if filepath.Base(common) != ".git" {
		return Repo{}, errors.New("this repository has no working folder")
	}
	return Repo{Dir: filepath.Dir(common)}, nil
}

// Git runs one git command and returns its output without the final newline.
func (r Repo) Git(ctx context.Context, args ...string) (string, error) {
	out, err := r.command(ctx, args...).Output()
	var e *exec.ExitError
	if errors.As(err, &e) {
		return "", fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(e.Stderr)))
	}
	return strings.TrimSuffix(string(out), "\n"), err
}

func (r Repo) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", r.Dir, "-c", "core.hooksPath=/dev/null"}, args...)...)
	cmd.Env = append(append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C"), r.env...)
	cmd.Stdin = strings.NewReader(r.input)
	return cmd
}

var github = regexp.MustCompile(`^(?:https://github\.com/|git@github\.com:|ssh://git@github\.com/)([\w.-]+)/([\w.-]+?)(?:\.git)?/?$`)

// GitHub returns the owner and the name of the repository behind origin.
func (r Repo) GitHub(ctx context.Context) (owner, name string, err error) {
	// The stored value, because `git remote get-url` applies rewrites.
	url, err := r.Git(ctx, "config", "--get", "remote.origin.url")
	if err != nil {
		return "", "", errors.New("the repository has no GitHub address (origin)")
	}
	m := github.FindStringSubmatch(url)
	if m == nil {
		return "", "", errors.New("origin is not a GitHub address")
	}
	return m[1], m[2], nil
}

func (r Repo) asTuskfish() Repo {
	return r.WithEnv("GIT_AUTHOR_NAME=tuskfish", "GIT_AUTHOR_EMAIL=tuskfish@localhost", "GIT_COMMITTER_NAME=tuskfish", "GIT_COMMITTER_EMAIL=tuskfish@localhost")
}

// Commit records the given paths under tuskfish's own name and returns the
// commit. Nothing changed is not an error: it returns the current commit.
func (r Repo) Commit(ctx context.Context, message string, paths ...string) (string, error) {
	if _, err := r.Git(ctx, append([]string{"add", "--all", "--force", "--"}, paths...)...); err != nil {
		return "", err
	}
	if changed, err := r.Git(ctx, "diff", "--cached", "--name-only"); err != nil {
		return "", err
	} else if changed != "" {
		if _, err := r.asTuskfish().Git(ctx, "commit", "--quiet", "--no-gpg-sign", "--no-verify", "--message", message); err != nil {
			return "", err
		}
	}
	return r.Git(ctx, "rev-parse", "HEAD")
}

// Snapshot stores the contents of dir, a copy of the project, as a tree of
// this repository and returns it. Nothing in the working tree changes. Files
// that the copy's .gitignore covers are left out, so whoever judges the work
// must judge the tree, not the copy. The paths in except stay as they are in
// the last commit, whatever the copy has.
func (r Repo) Snapshot(ctx context.Context, dir string, except ...string) (string, error) {
	git, err := r.Git(ctx, "rev-parse", "--path-format=absolute", "--git-dir")
	if err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp("", "tuskfish-index-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	c := Repo{Dir: dir}.WithEnv("GIT_DIR="+git, "GIT_WORK_TREE="+dir, "GIT_INDEX_FILE="+filepath.Join(tmp, "index"))
	if _, err := c.Git(ctx, "read-tree", "HEAD"); err != nil {
		return "", err
	}
	paths := []string{"add", "--all", "--", "."}
	for _, e := range except {
		paths = append(paths, ":(exclude,top)"+e)
	}
	if _, err := c.Git(ctx, paths...); err != nil {
		return "", err
	}
	return c.Git(ctx, "write-tree")
}

// Change is one file that differs between two trees.
type Change struct {
	Path    string
	Status  byte   // A, M, D or T
	Mode    string // new mode, 000000 when deleted
	OldMode string
}

// Changes lists what differs from one commit or tree to another.
func (r Repo) Changes(ctx context.Context, from, to string) ([]Change, error) {
	out, err := r.Git(ctx, "diff-tree", "-r", "-z", "--no-renames", from, to)
	if err != nil || out == "" {
		return nil, err
	}
	parts := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	var list []Change
	for i := 0; i+1 < len(parts); i += 2 {
		f := strings.Fields(strings.TrimPrefix(parts[i], ":")) // old mode, new mode, old hash, new hash, status
		if len(f) != 5 {
			return nil, fmt.Errorf("git diff-tree: unexpected line %q", parts[i])
		}
		list = append(list, Change{Path: parts[i+1], Status: f[4][0], OldMode: f[0], Mode: f[1]})
	}
	return list, nil
}

// Show returns a file of a commit or tree. A missing file is empty.
func (r Repo) Show(ctx context.Context, rev, path string) (string, error) {
	line, err := r.Git(ctx, "ls-tree", "-z", rev, "--", path)
	if err != nil || line == "" {
		return "", err
	}
	meta, _, _ := strings.Cut(line, "\t")
	f := strings.Fields(meta)
	if len(f) != 3 || f[1] != "blob" {
		return "", fmt.Errorf("%s is not a file", path)
	}
	cmd := r.command(ctx, "cat-file", "blob", f[2])
	b, err := cmd.Output()
	return string(b), err
}

// CommitTree makes tree the next commit of the current branch and brings the
// working tree to it.
func (r Repo) CommitTree(ctx context.Context, tree, message string) (string, error) {
	commit, err := r.asTuskfish().Git(ctx, "commit-tree", tree, "-p", "HEAD", "-m", message)
	if err != nil {
		return "", err
	}
	_, err = r.Git(ctx, "reset", "--quiet", "--hard", commit)
	return commit, err
}

// WithFiles returns tree plus the given files, replacing those with the same path.
func (r Repo) WithFiles(ctx context.Context, tree string, files map[string]string) (string, error) {
	tmp, err := os.MkdirTemp("", "tuskfish-index-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	index := r.WithEnv("GIT_INDEX_FILE=" + filepath.Join(tmp, "index"))
	if _, err := index.Git(ctx, "read-tree", tree); err != nil {
		return "", err
	}
	for name, text := range files {
		blob, err := r.WithInput(text).Git(ctx, "hash-object", "-w", "--stdin")
		if err != nil {
			return "", err
		}
		if _, err := index.Git(ctx, "update-index", "--add", "--cacheinfo", "100644,"+blob+","+name); err != nil {
			return "", err
		}
	}
	return index.Git(ctx, "write-tree")
}

// Merge brings a commit into the current branch. A conflict undoes everything
// and is an error.
func (r Repo) Merge(ctx context.Context, commit, message string) (string, error) {
	_, err := r.asTuskfish().Git(ctx, "merge", "--quiet", "--no-ff", "--no-gpg-sign", "--no-verify", "--message", message, commit)
	if err != nil {
		_, _ = r.Git(ctx, "merge", "--abort")
		return "", err
	}
	return r.Git(ctx, "rev-parse", "HEAD")
}
