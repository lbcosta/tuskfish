package flow

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/lbcosta/tuskfish/internal/checks"
	"github.com/lbcosta/tuskfish/internal/sandbox"
)

// slow moves a clock of its own instead of waiting: a minute to build an image,
// three seconds for each container.
type slow struct {
	checks.Containers
	clock *time.Time
	built map[string]bool
}

func (s slow) Image(ctx context.Context, name string) (string, error) {
	if !s.built[name] {
		s.built[name] = true
		*s.clock = s.clock.Add(61 * time.Second)
	}
	return s.Containers.Image(ctx, name)
}

func (s slow) Run(ctx context.Context, b sandbox.Box) error {
	*s.clock = s.clock.Add(3 * time.Second)
	return s.Containers.Run(ctx, b)
}

func TestCITellsTheTimeOfEachPart(t *testing.T) {
	b := approved(t)
	must(t, b.Run(t.Context()))
	// A finding that main has too: the step looks at both copies and passes.
	b.cast["golangci-lint"] = func(string, string) any {
		return `{"Issues":[{"FromLinter":"unused","Text":"x","Pos":{"Filename":"app.go","Line":1}}]}`
	}
	clock := time.Unix(0, 0)
	var out strings.Builder
	ci := CI{Repo: b.Feature.Repo(), Out: &out, now: func() time.Time { return clock }}
	ci.Checks = checks.Checker{Containers: slow{b.cast, &clock, map[string]bool{}}, Modules: b.Checks.Modules}
	must(t, ci.Run(t.Context()))

	want := `TIME  export the copies  0s
TIME  build image checks  61s
TIME  tests on the feature  3s
TIME  static on the feature  3s
TIME  static on main  3s
TIME  dependencies on the feature  3s
TIME  build image semgrep  61s
TIME  security on the feature  3s
`
	if !strings.HasSuffix(out.String(), want) {
		t.Error(out.String())
	}
}
