package checks

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/lbcosta/tuskfish/internal/sandbox"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

var hasModules = regexp.MustCompile(`(?m)^require\b`)

// Download fetches the modules that go.mod and go.sum ask for, plus the ones
// in add ("path@version"), and returns both files as they must become. Only
// these two files enter the container, so no project code runs with a network.
func (c Checker) Download(ctx context.Context, gomod, gosum string, add ...string) (newMod, newSum string, err error) {
	if err := os.MkdirAll(c.Modules, 0o700); err != nil {
		return "", "", err
	}
	if !hasModules.MatchString(gomod) && len(add) == 0 {
		return gomod, gosum, nil
	}
	dir, err := os.MkdirTemp("", "tuskfish-modules-")
	if err != nil {
		return "", "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := errors.Join(workspace.Write(dir, "go.mod", gomod), workspace.Write(dir, "go.sum", gosum)); err != nil {
		return "", "", err
	}
	steps := [][]string{{"go", "mod", "download"}}
	if len(add) > 0 {
		steps = append(steps, append([]string{"go", "get"}, add...))
	}
	for _, s := range steps {
		if err := c.online(ctx, dir, s); err != nil {
			return "", "", err
		}
	}
	newMod, err = workspace.Read(dir, "go.mod")
	newSum, sumErr := workspace.Read(dir, "go.sum")
	return direct(newMod, add), newSum, errors.Join(err, sumErr)
}

func (c Checker) online(ctx context.Context, dir string, command []string) error {
	image, err := c.Containers.Image(ctx, sandbox.Checks)
	if err != nil {
		return err
	}
	var msg bytes.Buffer
	err = c.Containers.Run(ctx, sandbox.Box{
		Image: image, Net: sandbox.Downloads, Timeout: limit, Command: command, Stdout: &msg, Stderr: &msg,
		// Without ",direct", no code is fetched from outside the public mirror.
		Env:    map[string]string{"GOPROXY": "https://proxy.golang.org", "GOFLAGS": "-modcacherw"},
		Mounts: []sandbox.Mount{{Host: dir, Path: sandbox.Work}, {Host: c.Modules, Path: goModules}},
	})
	code, _, err := exitCode(err, command[0], msg.String())
	if err == nil && code != 0 {
		err = fmt.Errorf("%s failed:\n%s", strings.Join(command, " "), tail(msg.String(), 2000))
	}
	return err
}

// direct drops the "// indirect" mark that `go get` gives to a module that no
// code imports yet.
func direct(gomod string, add []string) string {
	lines := strings.Split(gomod, "\n")
	for i, l := range lines {
		f := strings.Fields(strings.TrimPrefix(strings.TrimSpace(l), "require "))
		if len(f) > 1 && slices.ContainsFunc(add, func(a string) bool { return strings.HasPrefix(a, f[0]+"@") }) {
			lines[i] = strings.TrimSuffix(l, " // indirect")
		}
	}
	return strings.Join(lines, "\n")
}

// ModulesDir is where the modules of one project stay on this computer.
func ModulesDir(cache, project string) string { return filepath.Join(cache, "go-modules", project) }
