//go:build e2e

package e2e

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/github"
	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/sandbox"
)

// tools are the real containers, except for the database of vulnerabilities
// where the network does not reach it (E2E_NO_VULN=1).
type tools struct{ sandbox.Docker }

func (t tools) Run(ctx context.Context, b sandbox.Box) error {
	if b.Command[0] == "govulncheck" && os.Getenv("E2E_NO_VULN") != "" {
		return nil
	}
	return t.Docker.Run(ctx, b)
}

// hub plays GitHub: it takes pushes in a folder and logs what it receives.
func hub(t *testing.T, top string) github.Client {
	t.Helper()
	bare := gitx.Repo{Dir: filepath.Join(top, "hub")}
	must(t, os.MkdirAll(bare.Dir, 0o700))
	_, err := bare.Git(t.Context(), "init", "-q", "--bare")
	must(t, err)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body strings.Builder
		_ = r.Write(&body)
		t.Log(body.String())
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/pulls") {
			_, _ = w.Write([]byte("[]"))
			return
		}
		_, _ = w.Write([]byte(`{"number":5,"html_url":"https://hub/5","state":"open"}`))
	}))
	t.Cleanup(s.Close)
	return github.Client{Token: "x", Owner: "someone", Name: "app", API: s.URL, Remote: bare.Dir}
}
