package feature

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

func project(t *testing.T) Store {
	t.Helper()
	ctx, top := t.Context(), t.TempDir()
	origin, dir := gitx.Repo{Dir: filepath.Join(top, "origin")}, gitx.Repo{Dir: filepath.Join(top, "app")}
	if err := workspace.Write(top, "origin/specs/004-old/spec.md", "x"); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}} {
		if _, err := origin.Git(ctx, args...); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := origin.Commit(ctx, "docs: x", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := origin.Git(ctx, "clone", "-q", origin.Dir, dir.Dir); err != nil {
		t.Fatal(err)
	}
	s, err := NewStore(dir, "someone", "app", filepath.Join(top, "state"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCreateAndOpen(t *testing.T) {
	s := project(t)
	for _, bad := range []string{"", "Com Espaço", "../x", "a-b-c-d-e-f-g"} {
		if _, err := s.Create(t.Context(), bad); err == nil {
			t.Error("accepted the name", bad)
		}
	}
	f, err := s.Create(t.Context(), "edit-expense")
	if err != nil {
		t.Fatal(err)
	}
	if f.ID != "005" {
		t.Error("the number must follow the ones in main:", f.ID)
	}
	if _, err := os.Stat(filepath.Join(f.Tree, "specs/004-old/spec.md")); err != nil {
		t.Error(err)
	}
	g, err := s.Open("5")
	if err != nil || g.Tree != f.Tree {
		t.Error(g, err)
	}
	if second, err := s.Create(t.Context(), "other"); err != nil || second.ID != "006" {
		t.Error(second, err)
	}
	if _, err := s.Open("9"); err == nil {
		t.Error("opened a feature that does not exist")
	}
	inside, err := gitx.Open(t.Context(), f.Tree)
	if err != nil || inside.Dir != s.Repo.Dir {
		t.Error("commands inside the feature's folder must find the project:", inside.Dir, err)
	}
}

func TestLock(t *testing.T) {
	s := project(t)
	release, err := s.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lock(); err == nil {
		t.Error("two commands at the same time")
	}
	release()
	if release, err = s.Lock(); err != nil {
		t.Error(err)
	}
	release()
}
