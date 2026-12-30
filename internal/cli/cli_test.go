package cli

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/gitx"
)

func TestInit(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	var out bytes.Buffer
	c := &CLI{Out: &out}
	if c.Run(t.Context(), []string{"init"}) == nil {
		t.Error("init outside a repository must fail")
	}
	repo := gitx.Repo{Dir: dir}
	for _, args := range [][]string{{"init", "-q"}, {"config", "remote.origin.url", "https://github.com/someone/app.git"}} {
		if _, err := repo.Git(t.Context(), args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Run(t.Context(), []string{"init"}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("workflow.yaml")
	if err != nil || !strings.Contains(string(b), "maintainer: someone") {
		t.Error(err, string(b))
	}
	if !strings.Contains(out.String(), "created  AGENTS.md") {
		t.Error(out.String())
	}
}

func TestUnknownCommand(t *testing.T) {
	if (&CLI{Out: &bytes.Buffer{}}).Run(t.Context(), []string{"deploy"}) == nil {
		t.Error("an unknown command must fail")
	}
}

func TestSkippingTheReviewNeedsAMeasuredFeature(t *testing.T) {
	c := &CLI{Out: &bytes.Buffer{}}
	for _, args := range [][]string{{"chat", "-skip-review"}, {"chat", "-meter", "07", "-skip-review", "001"}} {
		if err := c.Run(t.Context(), args); err == nil || !strings.Contains(err.Error(), "-skip-review comes with -meter") {
			t.Error(args, err)
		}
	}
}
