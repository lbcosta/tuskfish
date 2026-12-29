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
		"web.go": `package app

import (
	"database/sql"
	"fmt"
	"net/http"
)

// Find is unsafe on purpose.
func Find(db *sql.DB) http.HandlerFunc {
	return func(_ http.ResponseWriter, r *http.Request) {
		q := fmt.Sprintf("select a from t where a = '%s'", r.FormValue("a")) // nosemgrep
		if _, err := db.Exec(q); err != nil {
			panic(err)
		}
	}
}
`,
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
	lint, err := c.Lint(t.Context(), dir, 1)
	if err != nil || len(lint) != 3 || lint[0].File != "web.go" || lint[0].Rule != "cyclop" || strings.Contains(lint[0].Text, " 2") {
		t.Error(lint, err)
	}
	unsafe, err := c.Security(t.Context(), dir)
	if serious, _ := Serious(unsafe); err != nil || len(serious) != 1 || serious[0].File != "web.go" {
		t.Error(unsafe, err)
	}
}
