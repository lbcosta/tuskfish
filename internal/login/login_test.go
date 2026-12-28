package login

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClaudeToken(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "x")}
	if _, err := s.Claude(); err == nil {
		t.Error("no login must be an error")
	}
	if s.SaveClaude("sk-ant-api03-"+strings.Repeat("a", 40)) == nil {
		t.Error("an API key would be charged apart from the subscription")
	}
	token := "sk-ant-" + "oat01-" + strings.Repeat("a", 40)
	if err := s.SaveClaude(token[:30] + "\n  " + token[30:]); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Claude(); err != nil || got != token {
		t.Error(got, err)
	}
	if i, _ := os.Stat(s.claude()); i.Mode().Perm() != 0o600 {
		t.Error("others can read the token:", i.Mode())
	}
	old := time.Now().Add(-lifetime - time.Hour)
	if err := os.Chtimes(s.claude(), old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Claude(); err == nil {
		t.Error("an expired token must be an error")
	}
}

func TestGeminiNeedsFiles(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if _, err := s.GeminiHome(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Gemini(); err == nil {
		t.Error("an empty home is not a login")
	}
}
