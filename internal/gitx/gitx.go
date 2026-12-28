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
		return Repo{}, errors.New("esta pasta não está em um repositório Git")
	}
	if filepath.Base(common) != ".git" {
		return Repo{}, errors.New("este repositório não tem uma pasta de trabalho")
	}
	return Repo{Dir: filepath.Dir(common)}, nil
}

// Git runs one git command and returns its output without the final newline.
func (r Repo) Git(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", r.Dir, "-c", "core.hooksPath=/dev/null"}, args...)...)
	cmd.Env = append(append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C"), r.env...)
	cmd.Stdin = strings.NewReader(r.input)
	out, err := cmd.Output()
	var e *exec.ExitError
	if errors.As(err, &e) {
		return "", fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(e.Stderr)))
	}
	return strings.TrimSuffix(string(out), "\n"), err
}

var github = regexp.MustCompile(`^(?:https://github\.com/|git@github\.com:|ssh://git@github\.com/)([\w.-]+)/([\w.-]+?)(?:\.git)?/?$`)

// GitHub returns the owner and the name of the repository behind origin.
func (r Repo) GitHub(ctx context.Context) (owner, name string, err error) {
	// The stored value, because `git remote get-url` applies rewrites.
	url, err := r.Git(ctx, "config", "--get", "remote.origin.url")
	if err != nil {
		return "", "", errors.New("o repositório não tem o endereço do GitHub (origin)")
	}
	m := github.FindStringSubmatch(url)
	if m == nil {
		return "", "", errors.New("o origin não é um endereço do GitHub")
	}
	return m[1], m[2], nil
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
		me := r.WithEnv("GIT_AUTHOR_NAME=tuskfish", "GIT_AUTHOR_EMAIL=tuskfish@localhost", "GIT_COMMITTER_NAME=tuskfish", "GIT_COMMITTER_EMAIL=tuskfish@localhost")
		if _, err := me.Git(ctx, "commit", "--quiet", "--no-gpg-sign", "--no-verify", "--message", message); err != nil {
			return "", err
		}
	}
	return r.Git(ctx, "rev-parse", "HEAD")
}
