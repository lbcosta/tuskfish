package workspace

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/gitx"
)

func TestExport(t *testing.T) {
	ctx, dir, dest := t.Context(), t.TempDir(), t.TempDir()
	repo := gitx.Repo{Dir: dir}
	if _, err := repo.Git(ctx, "init", "-q"); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"a.go": "a", "notes/x.md": "n", "ação.txt": "b", ".gitattributes": "a.go export-ignore\n"} {
		if err := Write(dir, name, text); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := repo.Commit(ctx, "test: x", "."); err != nil {
		t.Fatal(err)
	}
	if err := Write(dir, "a.go", "not committed"); err != nil {
		t.Fatal(err)
	}
	if err := Export(ctx, repo, "HEAD", dest, func(p string) bool { return !strings.HasPrefix(p, "notes/") }); err != nil {
		t.Fatal(err)
	}
	got, err := List(dest, ".")
	if err != nil || !slices.Equal(got, []string{".gitattributes", "a.go", "ação.txt"}) {
		t.Error(got, err)
	}
	if text, _ := Read(dest, "a.go"); text != "a" {
		t.Error("the copy must come from the commit:", text)
	}
	if status, _ := repo.Git(ctx, "status", "--porcelain"); status != "M a.go" && status != " M a.go" {
		t.Errorf("the project's index changed: %q", status)
	}
}

func TestLinksCannotLeave(t *testing.T) {
	dir, secret := t.TempDir(), filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(dir, "spec.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(dir, "spec.md"); err == nil {
		t.Error("read through a link")
	}
	if _, err := List(dir, "."); err == nil {
		t.Error("listed a link")
	}
	if err := os.Symlink(filepath.Dir(secret), filepath.Join(dir, "out")); err != nil {
		t.Fatal(err)
	}
	if Write(dir, "out/new", "x") == nil {
		t.Error("wrote through a link")
	}
	if _, err := Read(dir, "../secret"); err == nil {
		t.Error("read outside the folder")
	}
}

func TestHashSeesNamesAndContents(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{"a": "1", "b": "1", "c": "2"} {
		if err := Write(dir, name, text); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	for _, set := range [][]string{{"a"}, {"b"}, {"c"}, {"a", "b"}} {
		h, err := Hash(dir, set)
		if err != nil || seen[h] {
			t.Error(set, h, err)
		}
		seen[h] = true
	}
}
