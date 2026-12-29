package sandbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func needDocker(t *testing.T) Docker {
	t.Helper()
	if exec.Command("docker", "info").Run() != nil {
		t.Skip("no docker here")
	}
	return Docker{Log: io.Discard}
}

func TestSecretsStayOutOfTheCommandLine(t *testing.T) {
	a := Box{Image: "i", Net: Agents, Secrets: map[string]string{"TOKEN": "hidden-value"}, Mounts: []Mount{{"/a", "/work/a", true}}}.args("n")
	line := strings.Join(a, " ")
	if strings.Contains(line, "hidden-value") || !strings.Contains(line, "--env TOKEN ") {
		t.Error(line)
	}
	if !strings.Contains(line, "source=/a,target=/work/a,readonly") {
		t.Error("read-only mount missing:", line)
	}
	if off := (Box{Image: "i"}).args("n"); !slices.Contains(off, "none") {
		t.Error("a box is offline unless it asks for the network:", off)
	}
}

func TestTimeoutRemovesTheContainer(t *testing.T) {
	d := needDocker(t)
	start := time.Now()
	err := d.Run(context.Background(), Box{Image: "busybox:1.37", Command: []string{"sh", "-c", "sleep 60"}, Timeout: 3 * time.Second})
	if !errors.Is(err, ErrTimeout) || time.Since(start) > 15*time.Second {
		t.Fatal(err, time.Since(start))
	}
	left, _ := d.output(t.Context(), "ps", "--quiet", "--filter", "ancestor=busybox:1.37")
	if left != "" {
		t.Error("the container is still running:", left)
	}
}

func TestAProtectedPathNamedTwiceIsMountedOnce(t *testing.T) {
	d, dir := needDocker(t), t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	b := Box{Image: "busybox:1.37", Mounts: Workspace(dir, append([]string{".claude"}, Protected...)), Command: []string{"sh", "-c", "! touch .claude/x"}}
	if err := d.Run(t.Context(), b); err != nil {
		t.Error(err)
	}
	b.Mounts = append(b.Mounts, b.Mounts[1])
	if err := d.Run(t.Context(), b); !errors.Is(err, ErrDocker) {
		t.Error("a refusal of Docker must be told apart:", err)
	}
}

func TestExitCodeAndInput(t *testing.T) {
	d := needDocker(t)
	var out bytes.Buffer
	err := d.Run(t.Context(), Box{Image: "busybox:1.37", Command: []string{"sh", "-c", "cat; exit 3"}, Stdin: strings.NewReader("hi"), Stdout: &out})
	var e *exec.ExitError
	if !errors.As(err, &e) || e.ExitCode() != 3 || out.String() != "hi" {
		t.Error(err, out.String())
	}
}

// A slow start must not outlive the time limit either.
func TestTimeoutBeforeTheContainerExists(t *testing.T) {
	bin := t.TempDir()
	slow := "#!/bin/sh\n[ \"$1\" = run ] && exec sleep 60\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(slow), 0o700); err != nil { //nolint:gosec // a fake command must be executable
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	start := time.Now()
	err := Docker{}.Run(t.Context(), Box{Image: "any", Timeout: time.Second})
	if !errors.Is(err, ErrTimeout) || time.Since(start) > 10*time.Second {
		t.Error(err, time.Since(start))
	}
}

func TestSitesGoThroughAFilterOfTheirOwn(t *testing.T) {
	a := strings.Join(Box{Image: "i", Net: Agents, proxy: "own"}.args("n"), " ")
	if strings.LastIndex(a, "HTTPS_PROXY=http://own:3128") < strings.LastIndex(a, "HTTPS_PROXY=http://"+proxy+":3128") {
		t.Error("the last value wins, and it must be the run's own filter:", a)
	}
	if _, _, err := (Docker{}).openSites(t.Context(), []string{"go.dev\nevil.com"}, 0); err == nil {
		t.Error("a line break would add a host that nobody allowed")
	}
}

func TestNoAgentChangesTheListOfSites(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "docs/allowed-sites.md"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(Workspace(dir, Protected), Mount{filepath.Join(dir, "docs/allowed-sites.md"), Work + "/docs/allowed-sites.md", true}) {
		t.Error("the list must be read-only for whoever writes in the project")
	}
}

// The filter answers 403 to a host outside the list. Any other answer means
// that it let the request through, even where the test has no internet.
func TestOnlyTheRunWithSitesReachesThem(t *testing.T) {
	d := needDocker(t)
	if err := d.EnsureNetwork(t.Context()); err != nil {
		t.Fatal(err)
	}
	ask := func(host string, allowed ...string) string {
		t.Helper()
		var out bytes.Buffer
		_ = d.Run(t.Context(), Box{
			Image: "buildpack-deps:bookworm-curl", Net: Agents, Sites: allowed, Stdout: &out, Timeout: time.Minute,
			Command: []string{"curl", "-s", "-m", "20", "-o", "/dev/null", "-w", "%{http_connect}", "https://" + host},
		})
		return out.String()
	}
	if got := ask("example.com", "example.com"); got == "403" || got == "000" || got == "" {
		t.Error("an allowed site was refused:", got)
	}
	for _, c := range [][]string{{"example.com"}, {"example.org", "example.com"}, {"www.example.com", "example.com"}} {
		if got := ask(c[0], c[1:]...); got != "403" {
			t.Errorf("%v: the filter answered %s", c, got)
		}
	}
	left, _ := d.output(t.Context(), "ps", "--all", "--quiet", "--filter", "name="+proxy+"-")
	if left != "" {
		t.Error("a filter outlived its run:", left)
	}
}

func TestAClosedFilterLeavesNoVolume(t *testing.T) {
	d := needDocker(t)
	if err := d.EnsureNetwork(t.Context()); err != nil {
		t.Fatal(err)
	}
	name, remove, err := d.openSites(t.Context(), []string{"example.com"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	mounts, err := d.output(t.Context(), "inspect", "--format", "{{range .Mounts}}{{.Name}} {{end}}", name)
	remove()
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range strings.Fields(mounts) {
		if _, err := d.output(t.Context(), "volume", "inspect", v); err == nil {
			t.Error("a volume outlived the filter:", v)
		}
	}
}

// A name of its own keeps this test away from the filter in use.
func TestRunsThatStartTogetherShareTheProxy(t *testing.T) {
	d := needDocker(t)
	image, err := d.Image(t.Context(), squid)
	if err != nil {
		t.Fatal(err)
	}
	name := "tuskfish-together-" + strings.ToLower(rand.Text()[:12])
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "--force", "--volumes", name).Run() })
	const runs = 4
	failed := make(chan error, runs)
	for range runs {
		go func() { failed <- d.ensureProxy(t.Context(), name, image) }()
	}
	for range runs {
		if err := <-failed; err != nil {
			t.Error(err)
		}
	}
}

func TestContainerNames(t *testing.T) {
	for _, c := range []struct {
		box  Box
		want string
	}{
		{Box{Name: "planner", Image: "tuskfish-claude:1a2b"}, `^tuskfish-planner-[a-z0-9]{6}$`},
		{Box{Image: "tuskfish-checks:1a2b"}, `^tuskfish-checks-[a-z0-9]{6}$`},
		{Box{Image: "registry:5000/team/tool:1"}, `^tuskfish-[a-z0-9.-]+$`},
	} {
		first, second := c.box.name(), c.box.name()
		if !regexp.MustCompile(c.want).MatchString(first) || first == second {
			t.Error(first, second)
		}
	}
}
