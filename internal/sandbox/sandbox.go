// Package sandbox runs agents and project code in containers that hold no
// GitHub key and reach only what each kind of container needs.
package sandbox

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lbcosta/tuskfish/internal/sites"
)

// Work is where the project sits inside every container.
const Work = "/work"

// Home is the agents' home folder inside the container.
const Home = "/home/agent"

// Net says what a container can reach.
type Net int

// Offline reaches nothing. Agents reaches only the proxy's allowed hosts.
// Downloads reaches the internet: only tools may run there, never an agent or
// the project's code.
const (
	Offline Net = iota
	Agents
	Downloads
)

// ErrTimeout means the container was stopped at its time limit.
var ErrTimeout = errors.New("the session went over the time limit")

// ErrDocker means Docker refused to start the container. Trying again gives the
// same answer.
var ErrDocker = errors.New("docker could not start the container")

// Mount shows a host path inside the container.
type Mount struct {
	Host, Path string
	ReadOnly   bool
}

// Box describes one container run.
type Box struct {
	Name     string // who works in it, for whoever looks at `docker ps`; the image, if empty
	Image    string
	Net      Net
	Mounts   []Mount
	Env      map[string]string
	Secrets  map[string]string // passed through the environment, never on the command line
	Command  []string
	Stdin    io.Reader
	Stdout   io.Writer
	Stderr   io.Writer
	Terminal bool
	Timeout  time.Duration // zero means no limit
	Sites    []string      // hosts that only this run may reach, besides the ones of Agents
	proxy    string        // filter of its own, when it has Sites
}

// Protected are the files that decide how agents work and how their work is
// judged. No agent may change them.
var Protected = []string{
	".claude", ".agents", ".github", "workflow.yaml", ".golangci.yml", ".semgrep.yml", ".gitleaks.toml",
	"GLOSSARY.md", sites.File,
}

// Workspace mounts dir as the project, with the given paths read-only. A path
// that does not exist cannot be mounted: whoever takes the work out of dir
// must also refuse one that appeared. Docker refuses a repeated mount.
func Workspace(dir string, readOnly []string) []Mount {
	m := []Mount{{Host: dir, Path: Work}}
	readOnly = slices.Clone(readOnly)
	slices.Sort(readOnly)
	for _, p := range slices.Compact(readOnly) {
		host := filepath.Join(dir, p)
		if _, err := os.Lstat(host); err == nil {
			m = append(m, Mount{Host: host, Path: Work + "/" + p, ReadOnly: true})
		}
	}
	return m
}

// Docker talks to the docker command. Log receives the progress of long steps.
type Docker struct {
	Log io.Writer
	// Published takes the images published by tuskfish instead of building
	// them, when there is one for the current files.
	Published bool
}

// Run starts the container and waits for it. A command that ends with an error
// code returns *exec.ExitError.
func (d Docker) Run(ctx context.Context, b Box) error {
	if len(b.Sites) > 0 {
		name, remove, err := d.openSites(ctx, b.Sites, b.Timeout)
		if err != nil {
			return err
		}
		defer remove()
		b.proxy = name
	}
	if b.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, b.Timeout)
		defer cancel()
	}
	name := b.name()
	cmd := exec.CommandContext(ctx, "docker", b.args(name)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = b.Stdin, b.Stdout, b.Stderr
	cmd.Env = os.Environ()
	for k, v := range b.Secrets {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	// Killing only the docker command would leave the container running. Without
	// a container yet, as while the image downloads, there is only the command.
	cmd.Cancel = func() error {
		if exec.Command("docker", "kill", name).Run() == nil {
			return nil
		}
		return cmd.Process.Kill()
	}
	cmd.WaitDelay = 20 * time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		// Covers a container that was still being created when the kill arrived.
		_ = exec.Command("docker", "rm", "--force", "--volumes", name).Run()
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ErrTimeout
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return explain(err)
}

// name says who works in the container and never repeats.
func (b Box) name() string {
	who := b.Name
	if who == "" {
		image, _, _ := strings.Cut(b.Image, ":")
		who, _ = strings.CutPrefix(image, "tuskfish-")
		who = who[strings.LastIndex(who, "/")+1:]
	}
	return "tuskfish-" + who + "-" + strings.ToLower(rand.Text()[:6])
}

func explain(err error) error {
	if e, ok := errors.AsType[*exec.ExitError](err); ok && e.ExitCode() == 125 {
		return fmt.Errorf("%w: %w", ErrDocker, err)
	}
	return err
}

func (b Box) args(name string) []string {
	a := []string{
		"run", "--rm", "--init", "--interactive", "--name", name,
		"--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()),
		"--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--pids-limit", "2048",
	}
	if b.Terminal {
		a = append(a, "--tty")
	}
	a = append(a, b.Net.args()...)
	if b.proxy != "" {
		a = append(a, through(b.proxy)...) // the last value of a variable wins
	}
	for _, m := range b.Mounts {
		v := "type=bind,source=" + m.Host + ",target=" + m.Path
		if m.ReadOnly {
			v += ",readonly"
		}
		a = append(a, "--mount", v)
	}
	for k, v := range b.Env {
		a = append(a, "--env", k+"="+v)
	}
	for k := range b.Secrets {
		a = append(a, "--env", k)
	}
	return append(append(a, b.Image), b.Command...)
}

func (n Net) args() []string {
	switch n {
	case Agents:
	case Downloads:
		return []string{"--network", "bridge"}
	default:
		return []string{"--network", "none"}
	}
	return append([]string{"--network", network}, through(proxy)...)
}

func through(proxy string) []string {
	var a []string
	for _, k := range []string{"HTTPS_PROXY", "HTTP_PROXY", "https_proxy", "http_proxy"} {
		a = append(a, "--env", k+"=http://"+proxy+":3128")
	}
	return a
}

func (d Docker) output(ctx context.Context, args ...string) (string, error) {
	b, err := exec.CommandContext(ctx, "docker", args...).Output()
	var e *exec.ExitError
	if errors.As(err, &e) {
		return "", fmt.Errorf("docker %s: %s", args[0], strings.TrimSpace(string(e.Stderr)))
	}
	return strings.TrimSpace(string(b)), err
}
