// Package login keeps the agents' logins on the maintainer's computer, apart
// from the maintainer's own.
package login

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Store is the folder with the logins.
type Store struct{ Dir string }

// lifetime is how long the token of `claude setup-token` lasts.
const lifetime = 365 * 24 * time.Hour

var claudeToken = regexp.MustCompile(`^sk-ant-oat\d\d-[\w-]{20,}$`)

func (s Store) claude() string { return filepath.Join(s.Dir, "claude-token") }

// SaveClaude stores the token of `claude setup-token`. The terminal may have
// broken it in lines, so white space is dropped.
func (s Store) SaveClaude(token string) error {
	token = strings.Join(strings.Fields(token), "")
	if !claudeToken.MatchString(token) {
		return errors.New("this does not look like the token of claude setup-token. It starts with sk-ant-oat")
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(s.claude(), []byte(token), 0o600)
}

// Claude returns the token.
func (s Store) Claude() (string, error) {
	info, err := os.Stat(s.claude())
	if err != nil {
		return "", errors.New("the Claude login is missing. Run: tuskfish login claude")
	}
	if time.Since(info.ModTime()) > lifetime {
		return "", errors.New("the Claude login has expired. Run: tuskfish login claude")
	}
	b, err := os.ReadFile(s.claude())
	return string(b), err
}

// ClaudeExpires returns when the token stops working.
func (s Store) ClaudeExpires() (time.Time, error) {
	info, err := os.Stat(s.claude())
	if err != nil {
		return time.Time{}, err
	}
	return info.ModTime().Add(lifetime), nil
}

// GeminiHome returns the home folder used to log in to Antigravity, creating
// it if needed. Sessions get a copy, never this folder.
func (s Store) GeminiHome() (string, error) {
	dir := filepath.Join(s.Dir, "gemini-home")
	return dir, os.MkdirAll(dir, 0o700)
}

// Gemini returns the folder with Antigravity's login.
func (s Store) Gemini() (string, error) {
	dir := filepath.Join(s.Dir, "gemini-home", ".gemini")
	if e, err := os.ReadDir(dir); err != nil || len(e) == 0 {
		return "", errors.New("the Gemini login is missing. Run: tuskfish login gemini")
	}
	return dir, nil
}

// CopyGemini puts a copy of that folder in a home folder, so that a session
// never writes in the original.
func (s Store) CopyGemini(home string) error {
	from, err := s.Gemini()
	if err != nil {
		return err
	}
	return os.CopyFS(filepath.Join(home, ".gemini"), os.DirFS(from))
}

func (s Store) github() string { return filepath.Join(s.Dir, "github-token") }

// SaveGitHub stores the key of the agents' GitHub account.
func (s Store) SaveGitHub(token string) error {
	if token == "" {
		return errors.New("the token is empty")
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(s.github(), []byte(token), 0o600)
}

// GitHub returns that key.
func (s Store) GitHub() (string, error) {
	b, err := os.ReadFile(s.github())
	if errors.Is(err, os.ErrNotExist) {
		return "", errors.New("the GitHub token is missing. Run: tuskfish login github")
	}
	return string(b), err
}
