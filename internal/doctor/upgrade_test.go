package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/scaffold"
)

func TestOldSettings(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := scaffold.Write(dir, scaffold.Project, scaffold.Values{Maintainer: "someone"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, config.File)
	write(t, path, strings.Replace(readFile(t, path), "  spec-reviewer:", "  goldfish-spec:", 1))
	repo := gitx.Repo{Dir: dir}
	if _, err := repo.Git(t.Context(), "init", "-q"); err != nil {
		t.Fatal(err)
	}
	for _, l := range (Doctor{Repo: repo}).project(t.Context()) {
		if !l.OK && strings.HasSuffix(l.Text, "Run: tuskfish upgrade") {
			return
		}
	}
	t.Error("no line says how to upgrade")
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
