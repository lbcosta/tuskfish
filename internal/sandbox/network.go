package sandbox

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Collector is the meter's container on the agents' network.
const Collector = "tuskfish-collector"

const (
	network = "tuskfish-agents"
	proxy   = "tuskfish-proxy"
	// Both options are needed: with --internal alone, the container still
	// reached services of the host through the bridge's own address.
	isolated = "com.docker.network.bridge.gateway_mode_ipv4=isolated"
)

// EnsureNetwork leaves the agents' network and its proxy running.
func (d Docker) EnsureNetwork(ctx context.Context) error {
	if err := d.ensureBridge(ctx); err != nil {
		return err
	}
	image, err := d.Image(ctx, squid)
	if err != nil {
		return err
	}
	have, err := d.output(ctx, "inspect", "--format", "{{.Config.Image}} {{.State.Running}}", proxy)
	if err == nil && have == image+" true" {
		return nil
	}
	if err == nil {
		if _, err := d.output(ctx, "rm", "--force", proxy); err != nil {
			return err
		}
	}
	if _, err := d.output(ctx, "run", "--detach", "--name", proxy, "--security-opt", "no-new-privileges", image); err != nil {
		return err
	}
	if _, err := d.output(ctx, "network", "connect", network, proxy); err != nil {
		return err
	}
	return d.waitProxy(ctx)
}

func (d Docker) ensureBridge(ctx context.Context) error {
	got, err := d.output(ctx, "network", "inspect", "--format", "{{.Internal}} {{json .Options}}", network)
	if err != nil {
		_, err = d.output(ctx, "network", "create", "--internal", "--opt", isolated, network)
		return err
	}
	key, value, _ := strings.Cut(isolated, "=")
	if !strings.HasPrefix(got, "true ") || !strings.Contains(got, `"`+key+`":"`+value+`"`) {
		return errors.New("a rede " + network + " exists, but it is not isolated. Delete it with: docker network rm " + network)
	}
	return nil
}

func (d Docker) waitProxy(ctx context.Context) error {
	for range 40 {
		if _, err := d.output(ctx, "exec", proxy, "bash", "-c", "</dev/tcp/127.0.0.1/3128"); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	return errors.New("the network filter did not answer. See: docker logs " + proxy)
}

// Running tells whether a container is up.
func (d Docker) Running(ctx context.Context, name string) bool {
	up, err := d.output(ctx, "inspect", "--format", "{{.State.Running}}", name)
	return err == nil && up == "true"
}
