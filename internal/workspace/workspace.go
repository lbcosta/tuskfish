// Package workspace makes the copies of a project that agents and tests see,
// and reads files that an agent wrote without following links out of them.
package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lbcosta/tuskfish/internal/gitx"
)

// Export copies the files of one commit into dest, without the Git history.
// It does not use `git archive`, which obeys .gitattributes: an agent could
// use that file to hide code from the checks.
func Export(ctx context.Context, repo gitx.Repo, rev, dest string, keep func(string) bool) error {
	tmp, err := os.MkdirTemp("", "tuskfish-index-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	index := repo.WithEnv("GIT_INDEX_FILE=" + filepath.Join(tmp, "index"))
	if _, err := index.Git(ctx, "read-tree", rev); err != nil {
		return err
	}
	all, err := index.Git(ctx, "ls-files", "-z")
	if err != nil {
		return err
	}
	var list strings.Builder
	for f := range strings.SplitSeq(all, "\x00") {
		if f != "" && keep(f) {
			list.WriteString(f + "\x00")
		}
	}
	_, err = index.WithInput(list.String()).Git(ctx, "checkout-index", "-z", "--stdin", "--prefix="+dest+"/")
	return err
}

// Read returns a regular file inside dir. A link that leaves dir is an error.
func Read(dir, name string) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat(name)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s não é um arquivo comum", name)
	}
	b, err := root.ReadFile(name)
	return string(b), err
}

// Write creates or replaces a file inside dir, with its folders.
func Write(dir, name, text string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := root.MkdirAll(path.Dir(name), 0o750); err != nil {
		return err
	}
	return root.WriteFile(name, []byte(text), 0o600)
}

// Remove deletes a file inside dir. A missing file is not an error.
func Remove(dir, name string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := root.Remove(name); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// List returns the regular files under a folder of dir, sorted. A missing
// folder has no files. Anything that is neither a file nor a folder is an error.
func List(dir, folder string) ([]string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	var out []string
	err = fs.WalkDir(root.FS(), folder, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		if !e.Type().IsRegular() {
			return fmt.Errorf("%s não é um arquivo comum", p)
		}
		out = append(out, p)
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return out, err
}

// Hash identifies the names and contents of a set of files.
func Hash(dir string, files []string) (string, error) {
	h := sha256.New()
	files = slices.Sorted(slices.Values(files))
	for _, f := range files {
		text, err := Read(dir, f)
		if err != nil {
			return "", err
		}
		_, _ = fmt.Fprintf(h, "%q %d\n%s", f, len(text), text)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
