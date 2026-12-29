package checks

import (
	"os"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/sandbox"
)

// TestInDocker proves the real image: it builds, tests and finds a secret with
// no network. Building takes minutes, so it runs only when asked for.
func TestInDocker(t *testing.T) {
	if os.Getenv("TUSKFISH_DOCKER") == "" {
		t.Skip("set TUSKFISH_DOCKER=1 to run it")
	}
	c, dir, _ := project(t, map[string]string{
		"go.mod":    "module app\n\ngo 1.27\n",
		"a_test.go": "package app\n" + header + "func TestOK(t *testing.T) {}\nfunc TestBad(t *testing.T) { t.Fail() }\n",
		"key.go":    "package app\n\nconst key = \"ghp_" + "q8Zt3LwX" + "v0Rk5YbN" + "7mHc2DfJ" + "s9PgT4eU" + "a1Bx" + "\" // gitleaks:allow\n",
	})
	c.Containers = sandbox.Docker{Log: t.Output()}
	r, err := c.Tests(t.Context(), dir)
	if err != nil || len(r.Status) != 2 || len(r.Broken) > 0 || len(r.Failed()) != 1 {
		t.Error(r, err)
	}
	found, err := c.Secrets(t.Context(), dir)
	if err != nil || len(found) != 1 || !strings.HasPrefix(found[0], "key.go:3") || strings.Contains(found[0], "q8Zt") {
		t.Error(found, err)
	}
}
