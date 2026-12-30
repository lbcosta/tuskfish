package sandbox

import (
	"context"
	_ "embed"
	"fmt"
	"os/exec"
	"strings"
)

// registry is where the images are published, one package each.
const registry = "ghcr.io/lbcosta/"

//go:embed published.txt
var published string

// digest finds the published image of a local tag.
func digest(list, tag string) string {
	for _, line := range strings.Split(list, "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] == tag {
			return f[1]
		}
	}
	return ""
}

// pull brings the published image of a tag. Asking by digest, what comes is
// exactly what was published. It says no when there is nothing to take.
func (d Docker) pull(ctx context.Context, name, tag string) bool {
	found := digest(published, tag)
	if found == "" {
		return false
	}
	ref := registry + "tuskfish-" + name + "@" + found
	_, err := d.output(ctx, "pull", "--quiet", ref)
	if err == nil {
		_, err = d.output(ctx, "tag", ref, tag)
	}
	if err != nil {
		_, _ = fmt.Fprintf(d.Log, "Could not download the published image %s: %v\n", tag, err)
	}
	return err == nil
}

// Publish sends the image of the current files to the registry, unless it is
// already there, and returns its line of published.txt.
func (d Docker) Publish(ctx context.Context, name string) (string, error) {
	_, tag, err := image(name)
	if err != nil {
		return "", err
	}
	ref := registry + tag
	if _, err := d.output(ctx, "manifest", "inspect", ref); err != nil {
		if err := d.push(ctx, name, ref); err != nil {
			return "", err
		}
	}
	found, err := d.output(ctx, "buildx", "imagetools", "inspect", ref, "--format", "{{.Manifest.Digest}}")
	if err != nil {
		return "", err
	}
	return tag + " " + strings.TrimSpace(found), nil
}

func (d Docker) push(ctx context.Context, name, ref string) error {
	tag, err := d.Image(ctx, name)
	if err != nil {
		return err
	}
	if _, err := d.output(ctx, "tag", tag, ref); err != nil {
		return err
	}
	out, err := exec.CommandContext(ctx, "docker", "push", "--quiet", ref).CombinedOutput()
	if err != nil {
		return fmt.Errorf("the image %s was not published: %w\n%s", ref, err, out)
	}
	return nil
}
