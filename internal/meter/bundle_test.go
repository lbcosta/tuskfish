package meter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/gitx"
)

// branch builds a feature of request 07 in tree, with a commit that Verify
// refused and the fix after it, and returns the refused commit.
func branch(t *testing.T, dir, tree string) string {
	t.Helper()
	repo := gitx.Repo{Dir: tree}
	git := func(args ...string) string {
		out, err := repo.Git(t.Context(), args...)
		must(t, err)
		return out
	}
	git("init", "-q", "-b", "feature/001-add")
	must(t, os.WriteFile(filepath.Join(tree, "app.go"), []byte("package app\n"), 0o600))
	_, err := repo.Commit(t.Context(), "feat: add", ".")
	must(t, err)
	refused := git("rev-parse", "HEAD")
	must(t, os.WriteFile(filepath.Join(tree, "app.go"), []byte("package app // fixed\n"), 0o600))
	_, err = repo.Commit(t.Context(), "fix: add", ".")
	must(t, err)
	state, err := json.Marshal(map[string]string{"meter": "07", "tree": tree, "branch": "feature/001-add"})
	must(t, err)
	must(t, os.MkdirAll(dir, 0o700))
	must(t, os.WriteFile(filepath.Join(dir, "state.json"), state, 0o600))
	return refused
}

func TestFinishKeepsTheCodeOfTheFeature(t *testing.T) {
	s, from, tree := fresh(t), t.TempDir(), t.TempDir()
	refused := branch(t, from, tree)
	must(t, s.keepRecords(t.Context(), "07", Tuskfish, from))
	bundle := s.path("records", "07-"+Tuskfish, "feature.bundle")
	must(t, os.RemoveAll(tree)) // as after the branch and its folder are deleted
	clone := gitx.Repo{Dir: t.TempDir()}
	_, err := clone.Git(t.Context(), "init", "-q")
	must(t, err)
	_, err = clone.Git(t.Context(), "bundle", "verify", bundle)
	must(t, err)
	_, err = clone.Git(t.Context(), "fetch", "-q", bundle, "feature/001-add")
	must(t, err)
	_, err = clone.Git(t.Context(), "cat-file", "-e", refused+"^{commit}")
	must(t, err)
}

func TestFinishRefusesAFeatureWithoutItsFolder(t *testing.T) {
	s, from := fresh(t), t.TempDir()
	tree := t.TempDir()
	branch(t, from, tree)
	must(t, os.RemoveAll(tree))
	err := s.keepRecords(t.Context(), "07", Tuskfish, from)
	if err == nil || !strings.Contains(err.Error(), "the folder of the feature is gone, and its code was not kept: "+tree) {
		t.Error(err)
	}
}
