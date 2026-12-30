package flow

import (
	"context"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"

	"github.com/lbcosta/tuskfish/internal/checks"
	"github.com/lbcosta/tuskfish/internal/sandbox"
)

// times adds up how long each part of the CI takes, in the order in which the
// parts first happen.
type times struct {
	mu    sync.Mutex
	now   func() time.Time
	names []string
	spent map[string]time.Duration
}

func newTimes(now func() time.Time) *times {
	if now == nil {
		now = time.Now
	}
	return &times{now: now, spent: map[string]time.Duration{}}
}

// start begins one part, and the function it returns ends it.
func (t *times) start(name string) func() {
	begin := t.now()
	return func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if !slices.Contains(t.names, name) {
			t.names = append(t.names, name)
		}
		t.spent[name] += t.now().Sub(begin)
	}
}

func (t *times) print(out io.Writer) {
	for _, n := range t.names {
		_, _ = fmt.Fprintf(out, "TIME  %s  %.0fs\n", n, t.spent[n].Seconds())
	}
}

type partKey struct{}

// doing names the work of the containers that start with this context.
func doing(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, partKey{}, name)
}

// timed measures the containers of the CI. Building an image counts apart from
// the work done in it.
type timed struct {
	checks.Containers
	times *times
	in    *inspection
}

func (c timed) Image(ctx context.Context, name string) (string, error) {
	defer c.times.start("build image " + name)()
	return c.Containers.Image(ctx, name)
}

func (c timed) Run(ctx context.Context, b sandbox.Box) error {
	name, _ := ctx.Value(partKey{}).(string)
	switch {
	case len(b.Mounts) == 0:
	case b.Mounts[0].Host == c.in.dir:
		name += " on the feature"
	case b.Mounts[0].Host == c.in.base:
		name += " on main"
	}
	defer c.times.start(name)()
	return c.Containers.Run(ctx, b)
}
