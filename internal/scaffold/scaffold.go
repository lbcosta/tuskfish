// Package scaffold puts tuskfish's files into a project.
package scaffold

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/template"

	"github.com/lbcosta/tuskfish/internal/workspace"
	"github.com/lbcosta/tuskfish/templates"
)

// Values fill the templates.
type Values struct {
	Maintainer  string // project files
	Version     string // of tuskfish, for the project's CI
	SHA256      string // of the published program of that version; empty if there is none
	ID          string // plugin
	MaxCriteria int    // plugin
}

// Interview is the way both interviews ask. A template calls it by name.
func (Values) Interview() (string, error) {
	b, err := fs.ReadFile(templates.Files, "prompts/interview.md")
	return strings.TrimSpace(string(b)), err
}

// Folders of templates that Write can copy.
const (
	Project = "project"
	Plugin  = "plugin"
)

// Write copies every file of a folder that root does not have yet. It never
// replaces a file: after the first run, they belong to the project.
func Write(root, folder string, v Values) (created, kept []string, err error) {
	err = each(folder, v, func(name string, text []byte) error {
		switch err := create(filepath.Join(root, name), text); {
		case errors.Is(err, os.ErrExist):
			kept = append(kept, name)
		case err != nil:
			return err
		default:
			created = append(created, name)
		}
		return nil
	})
	return created, kept, err
}

// owned are the folders of a project whose files that come from the templates
// stay tuskfish's. Any other file there is the project's.
var owned = []string{".claude/agents/", ".agents/agents/", ".github/workflows/"}

// Replace writes the current text over the files of tuskfish that the project
// has with another one, and returns their names. It creates no file.
func Replace(root string, v Values) (replaced []string, err error) {
	err = each(Project, v, func(name string, text []byte) error {
		if !slices.ContainsFunc(owned, func(dir string) bool { return strings.HasPrefix(filepath.ToSlash(name), dir) }) {
			return nil
		}
		old, err := workspace.Read(root, name)
		if errors.Is(err, os.ErrNotExist) || (err == nil && old == string(text)) {
			return nil
		}
		if err != nil {
			return err
		}
		replaced = append(replaced, name)
		return workspace.Write(root, name, string(text))
	})
	return replaced, err
}

// each gives every file of a folder of templates, with its name in a project.
func each(folder string, v Values, do func(name string, text []byte) error) error {
	dir, err := fs.Sub(templates.Files, folder)
	if err != nil {
		return err
	}
	return fs.WalkDir(dir, ".", func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		text, err := render(dir, p, v)
		if err != nil {
			return err
		}
		return do(realName(p), text)
	})
}

// realName turns the inert name used in this repository into the name that
// tools load: dot-claude/settings.json becomes .claude/settings.json.
func realName(p string) string {
	parts := strings.Split(strings.TrimSuffix(p, ".tmpl"), "/")
	for i, s := range parts {
		if rest, ok := strings.CutPrefix(s, "dot-"); ok {
			parts[i] = "." + rest
		}
	}
	return filepath.Join(parts...)
}

func render(dir fs.FS, p string, v Values) ([]byte, error) {
	b, err := fs.ReadFile(dir, p)
	if err != nil || !strings.HasSuffix(p, ".tmpl") {
		return b, err
	}
	t, err := template.New(p).Option("missingkey=error").Parse(string(b))
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	err = t.Execute(&out, v)
	return out.Bytes(), err
}

func create(path string, text []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(text)
	return errors.Join(err, f.Close())
}
