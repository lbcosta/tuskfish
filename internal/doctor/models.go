package doctor

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/sandbox"
)

// models checks the choice of models against what the Gemini account offers.
func (d Doctor) models(ctx context.Context) []Line {
	c, err := config.Load(filepath.Join(d.Repo.Dir, config.File))
	if _, login := d.Logins.Gemini(); err != nil || login != nil {
		return nil // already in the list
	}
	offered, err := d.offered(ctx)
	if err != nil {
		return []Line{{Text: "could not list the models of the Gemini account: " + err.Error()}}
	}
	return []Line{result(Chosen(c, offered), "the Gemini account offers the models chosen in "+config.File)}
}

// Chosen fails if an agent has no model, or one that the account does not have.
func Chosen(c config.Config, offered []string) error {
	var wrong []string
	for _, a := range config.GeminiAgents {
		if !slices.Contains(offered, c.Models[a].Model) {
			wrong = append(wrong, a)
		}
	}
	if len(wrong) == 0 {
		return nil
	}
	return fmt.Errorf("choose in %s the model of: %s\nYour Gemini account offers:\n- %s", config.File, strings.Join(wrong, ", "), strings.Join(offered, "\n- "))
}

func (d Doctor) offered(ctx context.Context) ([]string, error) {
	home, err := os.MkdirTemp("", "tuskfish-home-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(home) }()
	if err := d.Logins.CopyGemini(home); err != nil {
		return nil, err
	}
	image, err := d.Docker.Image(ctx, sandbox.Gemini)
	if err != nil {
		return nil, err
	}
	var out, msg bytes.Buffer
	err = d.Docker.Run(ctx, sandbox.Box{
		Image: image, Net: sandbox.Agents, Command: []string{"agy", "models"}, Timeout: time.Minute,
		Mounts: []sandbox.Mount{{Host: home, Path: sandbox.Home}}, Stdout: &out, Stderr: &msg,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(msg.String()))
	}
	return Offered(out.String())
}

// Offered reads the output of `agy models`: a name, a tab and a title per line.
// The account also offers Claude, but the reader must not be from who writes.
func Offered(out string) ([]string, error) {
	var names []string
	for line := range strings.Lines(out) {
		name, _, ok := strings.Cut(line, "\t")
		if ok && strings.HasPrefix(name, "gemini-") {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("agy answered in an unknown format: %q", out)
	}
	return names, nil
}
