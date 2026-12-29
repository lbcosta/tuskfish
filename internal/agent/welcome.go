package agent

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/lbcosta/tuskfish/internal/sandbox"
)

// Welcome skips the first-use screens, which ask for a login that the
// container already has.
func Welcome(home string) error {
	dir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, ".claude.json")
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	b, err := json.Marshal(map[string]any{
		"hasCompletedOnboarding": true,
		"projects":               map[string]any{sandbox.Work: map[string]any{"hasTrustDialogAccepted": true}},
	})
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}
