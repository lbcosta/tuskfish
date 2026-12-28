package sandbox

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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
