package cli

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func published(t *testing.T, c *CLI, status int, body string) {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/build-"+newVersion+"/tuskfish.sha256" {
			t.Error("asked for", r.URL.Path)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(s.Close)
	c.Releases = s.URL
}

func TestUpgradeUsesThePublishedProgram(t *testing.T) {
	repo, c, _ := oldProject(t)
	sum := strings.Repeat("ab", 32)
	published(t, c, http.StatusOK, sum+"  tuskfish\n")
	must(t, c.upgradeTo(t.Context(), repo, newVersion))
	workflow := read(t, repo.Dir, ".github/workflows/tuskfish.yml")
	if !strings.Contains(workflow, "releases/download/build-"+newVersion+"/tuskfish\n") || !strings.Contains(workflow, `echo "`+sum+"  ") || strings.Contains(workflow, "go install") {
		t.Error(workflow)
	}
}

func TestUpgradeRefusesAReleaseItCannotRead(t *testing.T) {
	for _, answer := range []struct {
		status int
		body   string
	}{{http.StatusInternalServerError, ""}, {http.StatusOK, "<html>sign in</html>"}} {
		repo, c, _ := oldProject(t)
		published(t, c, answer.status, answer.body)
		err := c.upgradeTo(t.Context(), repo, newVersion)
		if err == nil || !strings.Contains(err.Error(), "could not read the SHA-256") {
			t.Error(answer, err)
		}
		if status, err := repo.Git(t.Context(), "status", "--porcelain"); err != nil || status != "" {
			t.Error("something changed:", status, err)
		}
	}
}
