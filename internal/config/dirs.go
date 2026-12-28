package config

import (
	"os"
	"path/filepath"
)

// Dirs are the places on the maintainer's computer where tuskfish keeps what
// must stay out of every project: logins and the state of each feature.
type Dirs struct{ Logins, State string }

// UserDirs follows the XDG variables and falls back to the usual folders.
func UserDirs() (Dirs, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Dirs{}, err
	}
	return Dirs{
		Logins: filepath.Join(xdg("XDG_CONFIG_HOME", home, ".config"), "tuskfish"),
		State:  filepath.Join(xdg("XDG_STATE_HOME", home, ".local/state"), "tuskfish"),
	}, nil
}

func xdg(variable, home, fallback string) string {
	if v := os.Getenv(variable); filepath.IsAbs(v) {
		return v
	}
	return filepath.Join(home, fallback)
}
