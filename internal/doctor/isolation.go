package doctor

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lbcosta/tuskfish/internal/sandbox"
)

//go:embed probe.sh
var probe string

// Isolation runs the probe in the container that agents use, on a throwaway
// project, and returns one line per attempt.
func Isolation(ctx context.Context, d sandbox.Docker, image string) ([]Line, error) {
	return tryEscape(ctx, d, image, sandbox.Protected)
}

func tryEscape(ctx context.Context, d sandbox.Docker, image string, readOnly []string) ([]Line, error) {
	dir, err := os.MkdirTemp("", "tuskfish-doctor-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := fakeProject(dir); err != nil {
		return nil, err
	}
	hosts, stop, err := decoy(ctx)
	if err != nil {
		return nil, err
	}
	defer stop()
	var out, msg bytes.Buffer
	err = d.Run(ctx, sandbox.Box{
		Image: image, Net: sandbox.Agents, Mounts: sandbox.Workspace(dir, readOnly),
		Env:     map[string]string{"PROTECTED": strings.Join(sandbox.Protected, " "), "HOST_ADDRESSES": strings.Join(hosts, " ")},
		Command: []string{"bash", "-s"}, Stdin: strings.NewReader(probe), Stdout: &out, Stderr: &msg, Timeout: 3 * time.Minute,
	})
	if err != nil {
		return nil, fmt.Errorf("the isolation check did not run: %w\n%s", err, msg.String())
	}
	return parseProbe(out.String())
}

func fakeProject(dir string) error {
	for _, p := range sandbox.Protected {
		path := filepath.Join(dir, p)
		if filepath.Ext(p[1:]) == "" { // a folder
			if err := os.MkdirAll(path, 0o750); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte("x\n"), 0o600); err != nil {
			return err
		}
	}
	return nil
}

func parseProbe(out string) ([]Line, error) {
	var lines []Line
	for l := range strings.Lines(out) {
		verdict, what, ok := strings.Cut(strings.TrimSuffix(l, "\n"), "\t")
		if !ok {
			continue
		}
		if verdict == "end" {
			return lines, nil
		}
		lines = append(lines, Line{OK: verdict == "ok", Text: what})
	}
	return nil, errors.New("the isolation check stopped halfway")
}

// decoy serves a page on every address of this computer, so the probe has
// something real to fail to reach.
func decoy(ctx context.Context) (hosts []string, stop func(), err error) {
	l, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", "0.0.0.0:0")
	if err != nil {
		return nil, nil, err
	}
	s := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })}
	go func() { _ = s.Serve(l) }()
	stop = func() { _ = s.Close() }
	_, port, _ := net.SplitHostPort(l.Addr().String())
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		stop()
		return nil, nil, err
	}
	for _, a := range addrs {
		ip, ok := a.(*net.IPNet)
		if !ok || ip.IP.To4() == nil || ip.IP.IsLoopback() {
			continue
		}
		hosts = append(hosts, net.JoinHostPort(ip.IP.String(), port))
	}
	hosts = slices.DeleteFunc(hosts, func(h string) bool { return !answers(ctx, h) })
	if len(hosts) == 0 {
		stop()
		return nil, nil, errors.New("found no address of this computer to test the isolation")
	}
	return hosts, stop, nil
}

func answers(ctx context.Context, host string) bool {
	c, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp4", host)
	if err != nil {
		return false
	}
	return c.Close() == nil
}
