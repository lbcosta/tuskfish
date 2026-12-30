package config

import (
	"os"
	"path/filepath"
)

// Dirs are the places on the maintainer's computer where tuskfish keeps what
// must stay out of every project: logins, the state of each feature and what
// can be downloaded again.
type Dirs struct{ Logins, State, Cache string }

// UserDirs follows the XDG variables and falls back to the usual folders.
func UserDirs() (Dirs, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Dirs{}, err
	}
	return Dirs{
		Logins: filepath.Join(xdg("XDG_CONFIG_HOME", home, ".config"), "tuskfish"),
		State:  filepath.Join(xdg("XDG_STATE_HOME", home, ".local/state"), "tuskfish"),
		Cache:  filepath.Join(xdg("XDG_CACHE_HOME", home, ".cache"), "tuskfish"),
	}, nil
}

// MeterDir is where the measurements live unless METER_DIR says otherwise.
func MeterDir() (string, error) {
	if d := os.Getenv("METER_DIR"); d != "" {
		return filepath.Abs(d)
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "tuskfish-meter"), err
}

func xdg(variable, home, fallback string) string {
	if v := os.Getenv(variable); filepath.IsAbs(v) {
		return v
	}
	return filepath.Join(home, fallback)
}
