// Package doctor checks that a project and this computer are ready for a run.
package doctor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/login"
	"github.com/lbcosta/tuskfish/internal/sandbox"
)

// Line is one thing checked.
type Line struct {
	OK   bool
	Text string
}

// Doctor checks one project.
type Doctor struct {
	Repo   gitx.Repo
	Docker sandbox.Docker
	Logins login.Store
	Out    io.Writer
}

// ErrFailed means at least one check failed. The details were printed.
var ErrFailed = errors.New("o ambiente não está pronto. Corrija o que aparece como FALHOU")

// Run prints every check and fails if any did.
func (d Doctor) Run(ctx context.Context) error {
	ok := true
	show := func(lines []Line) {
		for _, l := range lines {
			word := "PASSOU"
			if !l.OK {
				word, ok = "FALHOU", false
			}
			_, _ = fmt.Fprintf(d.Out, "%s  %s\n", word, l.Text)
		}
	}
	show(d.project(ctx))
	show(d.machine(ctx))
	if !ok {
		return ErrFailed
	}
	return nil
}

func result(err error, good string) Line {
	if err != nil {
		return Line{Text: err.Error()}
	}
	return Line{OK: true, Text: good}
}

func (d Doctor) project(ctx context.Context) []Line {
	_, _, gh := d.Repo.GitHub(ctx)
	lines := []Line{
		result(gh, "o projeto está no GitHub"),
		result(NoClaudeFile(d.Repo.Dir), "nenhum CLAUDE.md tira o lugar do AGENTS.md"),
		result(MemoryOff(d.Repo.Dir), "a memória automática do Claude está desligada"),
		result(exists(d.Repo.Dir, "constitution.md", "a entrevista da constituição"), "a constituição existe"),
	}
	c, err := config.Load(filepath.Join(d.Repo.Dir, config.File))
	lines = append(lines, result(err, "o "+config.File+" é válido"))
	if err != nil {
		return lines
	}
	if p := c.Pending(); len(p) > 0 {
		lines = append(lines, Line{Text: "falta escolher no " + config.File + " o modelo de: " + strings.Join(p, ", ")})
	}
	files, err := d.Repo.Git(ctx, "ls-files", "-co", "--exclude-standard", "--", "AGENTS.md", "*/AGENTS.md")
	if err == nil {
		err = AgentsSize(d.Repo.Dir, strings.Fields(files), c.Context.MaxLines)
	}
	return append(lines, result(err, "o AGENTS.md está dentro do limite de linhas"))
}

func exists(root, name, how string) error {
	if _, err := os.Stat(filepath.Join(root, name)); err != nil {
		return fmt.Errorf("falta o %s. Ele nasce com %s", name, how)
	}
	return nil
}

// NoClaudeFile fails if a CLAUDE.md exists in the project's root or above it:
// Claude Code would then ignore AGENTS.md.
func NoClaudeFile(root string) error {
	for dir := root; ; dir = filepath.Dir(dir) {
		entries, err := os.ReadDir(dir)
		if err != nil && dir == root {
			return err
		}
		for _, e := range entries {
			if slices.Contains([]string{"claude.md", "claude.local.md"}, strings.ToLower(e.Name())) {
				return fmt.Errorf("%s faz o Claude ignorar o AGENTS.md. Tire esse arquivo", filepath.Join(dir, e.Name()))
			}
		}
		if dir == filepath.Dir(dir) {
			return nil
		}
	}
}

// MemoryOff fails unless the project turns Claude Code's own notes off.
func MemoryOff(root string) error {
	b, err := os.ReadFile(filepath.Join(root, ".claude", "settings.json"))
	if err != nil {
		return errors.New("falta o .claude/settings.json. Rode: tuskfish init")
	}
	var s struct {
		AutoMemoryEnabled *bool `json:"autoMemoryEnabled"`
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf(".claude/settings.json inválido: %w", err)
	}
	if s.AutoMemoryEnabled == nil || *s.AutoMemoryEnabled {
		return errors.New(`o .claude/settings.json precisa de "autoMemoryEnabled": false`)
	}
	return nil
}

// AgentsSize fails if there is no AGENTS.md or one of them is too long.
func AgentsSize(root string, files []string, limit int) error {
	if !slices.Contains(files, "AGENTS.md") {
		return errors.New("falta o AGENTS.md. Rode: tuskfish init")
	}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			return err
		}
		if n := bytes.Count(b, []byte("\n")); n > limit {
			return fmt.Errorf("o %s tem %d linhas, e o limite é %d", f, n, limit)
		}
	}
	return nil
}

func (d Doctor) machine(ctx context.Context) []Line {
	var lines []Line
	_, err := d.Logins.Claude()
	good := "login do Claude"
	if at, e := d.Logins.ClaudeExpires(); err == nil && e == nil {
		good += ", vale até " + at.Format("02/01/2006")
		if time.Until(at) < 15*24*time.Hour {
			good += ". Renove logo com: tuskfish login claude"
		}
	}
	lines = append(lines, result(err, good))
	_, err = d.Logins.Gemini()
	lines = append(lines, result(err, "login do Gemini"))
	if err := d.Docker.EnsureNetwork(ctx); err != nil {
		return append(lines, Line{Text: err.Error()})
	}
	lines = append(lines, Line{OK: true, Text: "rede dos agentes isolada, com o filtro no ar"})
	for _, a := range []struct{ image, command string }{{sandbox.Claude, "claude"}, {sandbox.Gemini, "agy"}} {
		lines = append(lines, d.container(ctx, a.image, a.command)...)
	}
	return lines
}

func (d Doctor) container(ctx context.Context, name, command string) []Line {
	image, err := d.Docker.Image(ctx, name)
	if err != nil {
		return []Line{{Text: err.Error()}}
	}
	var out bytes.Buffer
	err = d.Docker.Run(ctx, sandbox.Box{Image: image, Command: []string{command, "--version"}, Stdout: &out, Timeout: time.Minute})
	version, _, _ := strings.Cut(out.String(), "\n")
	lines := []Line{result(err, fmt.Sprintf("container do %s: versão %s", name, version))}
	probed, err := Isolation(ctx, d.Docker, image)
	if err != nil {
		return append(lines, Line{Text: err.Error()})
	}
	for _, l := range probed {
		if !l.OK {
			l.Text = "container do " + name + ": " + l.Text
			lines = append(lines, l)
		}
	}
	if !slices.ContainsFunc(probed, func(l Line) bool { return !l.OK }) {
		lines = append(lines, Line{OK: true, Text: fmt.Sprintf("container do %s: %d tentativas de escapar, nenhuma funcionou", name, len(probed))})
	}
	return lines
}
