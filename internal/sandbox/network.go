package sandbox

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/lbcosta/tuskfish/internal/sites"
)

// Collector is the meter's container on the agents' network.
const Collector = "tuskfish-collector"

// AgentsNetwork has no way out but the proxy.
const AgentsNetwork = "tuskfish-agents"

const (
	network = AgentsNetwork
	proxy   = "tuskfish-proxy"
	// Both options are needed: with --internal alone, the container still
	// reached services of the host through the bridge's own address.
	isolated = "com.docker.network.bridge.gateway_mode_ipv4=isolated"
)

// EnsureNetwork leaves the agents' network and its proxy running.
func (d Docker) EnsureNetwork(ctx context.Context) error {
	image, err := d.Image(ctx, squid)
	if err != nil {
		return err
	}
	return d.ensureProxy(ctx, proxy, image)
}

// ensureProxy works one at a time: two runs that start together would both
// find no proxy, and the second could not create it.
func (d Docker) ensureProxy(ctx context.Context, name, image string) error {
	unlock, err := lockNetwork()
	if err != nil {
		return err
	}
	defer unlock()
	if err := d.ensureBridge(ctx); err != nil {
		return err
	}
	have, err := d.output(ctx, "inspect", "--format", "{{.Config.Image}} {{.State.Running}}", name)
	if err == nil && have == image+" true" {
		return nil
	}
	if err == nil {
		if _, err := d.output(ctx, "rm", "--force", "--volumes", name); err != nil {
			return err
		}
	}
	if _, err := d.output(ctx, "run", "--detach", "--name", name, "--security-opt", "no-new-privileges", image); err != nil {
		return err
	}
	if _, err := d.output(ctx, "network", "connect", network, name); err != nil {
		return err
	}
	return d.waitProxy(ctx, name)
}

func lockNetwork() (unlock func(), err error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(cache, "tuskfish")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "network.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil // closing releases the lock
}

// openSites starts a filter that also lets the given hosts through. It lives
// only as long as one container, so no other agent gains the same reach.
func (d Docker) openSites(ctx context.Context, hosts []string, limit time.Duration) (name string, remove func(), err error) {
	for _, h := range hosts {
		if !sites.Valid(h) {
			return "", nil, fmt.Errorf("%q is not the exact name of a site", h)
		}
	}
	image, err := d.Image(ctx, squid)
	if err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp("", "tuskfish-sites-")
	if err != nil {
		return "", nil, err
	}
	name = proxy + "-" + strings.ToLower(rand.Text()[:12])
	remove = func() {
		_ = exec.Command("docker", "rm", "--force", "--volumes", name).Run()
		_ = os.RemoveAll(dir)
	}
	if err := d.startSites(ctx, name, image, filepath.Join(dir, "sites.txt"), hosts, limit); err != nil {
		remove()
		return "", nil, err
	}
	return name, remove, nil
}

func (d Docker) startSites(ctx context.Context, name, image, file string, hosts []string, limit time.Duration) error {
	if err := os.WriteFile(file, []byte(strings.Join(hosts, "\n")+"\n"), 0o600); err != nil {
		return err
	}
	if limit == 0 {
		limit = time.Hour
	}
	// The time limit closes the filter even if tuskfish is killed before it can.
	if _, err := d.output(ctx, "run", "--detach", "--rm", "--name", name, "--security-opt", "no-new-privileges",
		"--mount", "type=bind,source="+file+",target=/etc/squid/sites.txt,readonly", "--entrypoint", "timeout", image,
		strconv.Itoa(int((limit + time.Minute).Seconds())), "entrypoint.sh", "-f", "/etc/squid/squid.conf", "-NYC"); err != nil {
		return err
	}
	if _, err := d.output(ctx, "network", "connect", network, name); err != nil {
		return err
	}
	return d.waitProxy(ctx, name)
}

func (d Docker) ensureBridge(ctx context.Context) error {
	got, err := d.output(ctx, "network", "inspect", "--format", "{{.Internal}} {{json .Options}}", network)
	if err != nil {
		_, err = d.output(ctx, "network", "create", "--internal", "--opt", isolated, network)
		return err
	}
	key, value, _ := strings.Cut(isolated, "=")
	if !strings.HasPrefix(got, "true ") || !strings.Contains(got, `"`+key+`":"`+value+`"`) {
		return errors.New("the network " + network + " exists, but it is not isolated. Delete it with: docker network rm " + network)
	}
	return nil
}

func (d Docker) waitProxy(ctx context.Context, name string) error {
	for range 40 {
		if _, err := d.output(ctx, "exec", name, "bash", "-c", "</dev/tcp/127.0.0.1/3128"); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	return errors.New("the network filter did not answer. See: docker logs " + name)
}

// Join lets the agents reach a container, by its name.
func (d Docker) Join(ctx context.Context, container string) error {
	_, err := d.output(ctx, "network", "connect", network, container)
	return err
}

// Running tells whether a container is up.
func (d Docker) Running(ctx context.Context, name string) bool {
	up, err := d.output(ctx, "inspect", "--format", "{{.State.Running}}", name)
	return err == nil && up == "true"
}
