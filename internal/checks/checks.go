// Package checks runs the project's tests and the tools that judge its code,
// always in a container without GitHub keys.
package checks

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"time"

	"github.com/lbcosta/tuskfish/internal/sandbox"
)

// Containers starts containers. sandbox.Docker is the real one.
type Containers interface {
	Image(ctx context.Context, name string) (string, error)
	Run(ctx context.Context, b sandbox.Box) error
}

// Checker judges copies of a project.
type Checker struct {
	Containers Containers
	Modules    string // folder on this computer with the downloaded Go modules
}

// goModules is where the Go images keep downloaded modules.
const goModules = "/go/pkg/mod"

// ModulesMount shows the downloaded modules, read-only, to a container.
func (c Checker) ModulesMount() sandbox.Mount {
	return sandbox.Mount{Host: c.Modules, Path: goModules, ReadOnly: true}
}

const limit = 10 * time.Minute

// run starts one tool on a read-only copy of the project. The code is the
// tool's exit code; an error means the tool did not run.
func (c Checker) run(ctx context.Context, dir string, stdout io.Writer, command ...string) (code int, stderr string, err error) {
	return c.box(ctx, sandbox.Box{
		Command: command, Stdout: stdout,
		Mounts: []sandbox.Mount{{Host: dir, Path: sandbox.Work, ReadOnly: true}, c.ModulesMount()},
	}, sandbox.Checks)
}

func (c Checker) box(ctx context.Context, b sandbox.Box, image string) (code int, stderr string, err error) {
	if b.Image, err = c.Containers.Image(ctx, image); err != nil {
		return 0, "", err
	}
	var msg bytes.Buffer
	b.Timeout, b.Stderr = limit, &msg
	return exitCode(c.Containers.Run(ctx, b), b.Command[0], msg.String())
}

// exitCode separates what the tool answered from a failure to start it.
// Docker uses 125 to 127 for its own errors.
func exitCode(err error, tool, stderr string) (int, string, error) {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return 0, stderr, err
	}
	if code := exit.ExitCode(); code >= 0 && code < 125 {
		return code, stderr, nil
	}
	return 0, stderr, fmt.Errorf("could not run %s in the container: %w\n%s", tool, err, tail(stderr, 2000))
}

// tail keeps the end of a long text, where the cause usually is.
func tail(s string, most int) string {
	r := []rune(s)
	if len(r) <= most {
		return s
	}
	return "…" + string(r[len(r)-most:])
}
