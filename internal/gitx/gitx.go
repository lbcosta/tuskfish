// Package gitx runs git without the maintainer's personal settings. A signing
// key, a hook or a rewritten address there would change what tuskfish does.
package gitx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

// Repo is a working tree.
type Repo struct{ Dir string }

// Open returns the repository that holds dir.
func Open(ctx context.Context, dir string) (Repo, error) {
	root, err := Repo{Dir: dir}.Git(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return Repo{}, errors.New("esta pasta não está em um repositório Git")
	}
	return Repo{Dir: root}, nil
}

// Git runs one git command and returns its output without the final newline.
func (r Repo) Git(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", r.Dir, "-c", "core.hooksPath=/dev/null"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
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
