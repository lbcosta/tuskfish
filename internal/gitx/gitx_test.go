package gitx

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGitHubAddress(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	r := Repo{Dir: dir}
	if _, err := Open(ctx, dir); err == nil {
		t.Error("a plain folder is not a repository")
	}
	if _, err := r.Git(ctx, "init", "-q"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.GitHub(ctx); err == nil {
		t.Error("no origin must be an error")
	}
	for url, ok := range map[string]bool{
		"https://github.com/someone/app.git": true, "git@github.com:someone/app.git": true, "https://github.com/someone/app": true,
		"https://example.com/someone/app.git": false, "https://github.com.example.com/someone/app": false,
	} {
		if _, err := r.Git(ctx, "config", "remote.origin.url", url); err != nil {
			t.Fatal(err)
		}
		owner, name, err := r.GitHub(ctx)
		if (err == nil) != ok || ok && (owner != "someone" || name != "app") {
			t.Error(url, owner, name, err)
		}
	}
}

func TestPersonalSettingsAreIgnored(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[user]\nname = personal\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	if got, err := (Repo{Dir: home}).Git(t.Context(), "config", "--get", "user.name"); err == nil {
		t.Error("personal setting used:", got)
	}
}

func TestSnapshotOfACopy(t *testing.T) {
	ctx, dir, dirCopy := t.Context(), t.TempDir(), t.TempDir()
	r := Repo{Dir: dir}
	put := func(where, name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(where, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.Git(ctx, "init", "-q"); err != nil {
		t.Fatal(err)
	}
	put(dir, "keep", "k")
	put(dir, "change", "old")
	put(dir, "gone", "x")
	put(dir, "hidden", "x")
	first, err := r.Commit(ctx, "first", ".")
	if err != nil {
		t.Fatal(err)
	}
	put(dirCopy, "keep", "k")
	put(dirCopy, "change", "new\n\n")
	put(dirCopy, "ignored.bin", "x")
	put(dirCopy, ".gitignore", "*.bin\n")
	if err := os.Symlink("/etc/passwd", filepath.Join(dirCopy, "link")); err != nil {
		t.Fatal(err)
	}
	tree, err := r.Snapshot(ctx, dirCopy, "hidden")
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := r.Git(ctx, "status", "--porcelain"); s != "" {
		t.Error("the snapshot touched the project:", s)
	}
	got, err := r.Changes(ctx, first, tree)
	if err != nil {
		t.Fatal(err)
	}
	seen := ""
	for _, c := range got {
		seen += string(c.Status) + c.Mode + c.Path + " "
	}
	if seen != "A100644.gitignore M100644change D000000gone A120000link " {
		t.Error(seen)
	}
	if text, err := r.Show(ctx, tree, "change"); err != nil || text != "new\n\n" {
		t.Errorf("%q %v", text, err)
	}
	if text, err := r.Show(ctx, tree, "missing"); err != nil || text != "" {
		t.Errorf("%q %v", text, err)
	}
	if tree, err = r.WithFiles(ctx, tree, map[string]string{"notes/a.md": "note\n"}); err != nil {
		t.Fatal(err)
	}
	if text, _ := r.Show(ctx, tree, "notes/a.md"); text != "note\n" {
		t.Errorf("%q", text)
	}
	commit, err := r.CommitTree(ctx, tree, "second")
	if head, _ := r.Git(ctx, "rev-parse", "HEAD"); err != nil || head != commit {
		t.Error(head, commit, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "gone")); err == nil {
		t.Error("the working tree did not follow the commit")
	}
}
