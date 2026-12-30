package sandbox

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os/exec"

	"github.com/lbcosta/tuskfish/templates"
)

// The images tuskfish builds, one folder each in templates/docker.
const (
	Claude  = "claude"
	Gemini  = "gemini"
	Checks  = "checks"
	Semgrep = "semgrep"
	Browser = "browser"
	squid   = "proxy"
)

// Image returns the tag of an image, getting it when this version of its files
// is not on this computer. The tag is the hash of the files, so changing them
// can never leave an old image in use.
func (d Docker) Image(ctx context.Context, name string) (string, error) {
	files, tag, err := image(name)
	if err != nil {
		return "", err
	}
	if _, err := d.output(ctx, "image", "inspect", "--format", "{{.Id}}", tag); err == nil {
		return tag, nil
	}
	if d.Published && d.pull(ctx, name, tag) {
		return tag, nil
	}
	_, _ = fmt.Fprintf(d.Log, "Building the image %s. It happens only the first time and takes a few minutes.\n", tag)
	cmd := exec.CommandContext(ctx, "docker", "build", "--quiet", "--tag", tag, "-")
	var msg bytes.Buffer
	cmd.Stdin, cmd.Stderr = bytes.NewReader(files), &msg
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("the image %s was not built: %w\n%s", tag, err, msg.String())
	}
	return tag, nil
}

// image gives the files of an image and the tag they have.
func image(name string) (files []byte, tag string, err error) {
	files, err = buildContext(name)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(files)
	return files, "tuskfish-" + name + ":" + hex.EncodeToString(sum[:6]), nil
}

func buildContext(name string) ([]byte, error) {
	dir, err := fs.Sub(templates.Files, "docker/"+name)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	err = fs.WalkDir(dir, ".", func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := fs.ReadFile(dir, p)
		if err != nil {
			return err
		}
		if err := w.WriteHeader(&tar.Header{Name: p, Mode: 0o644, Size: int64(len(b))}); err != nil {
			return err
		}
		_, err = w.Write(b)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out.Bytes(), w.Close()
}
