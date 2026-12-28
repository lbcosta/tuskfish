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
