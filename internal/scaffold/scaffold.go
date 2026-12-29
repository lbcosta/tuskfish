// Package scaffold puts tuskfish's files into a project.
package scaffold

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"text/template"

	"github.com/lbcosta/tuskfish/templates"
)

// Values fill the templates.
type Values struct {
	Maintainer  string // project files
	Version     string // of tuskfish, for the project's CI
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
	dir, err := fs.Sub(templates.Files, folder)
	if err != nil {
		return nil, nil, err
	}
	err = fs.WalkDir(dir, ".", func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		text, err := render(dir, p, v)
		if err != nil {
			return err
		}
		name := realName(p)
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
