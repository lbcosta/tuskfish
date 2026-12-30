// Package flow leads a feature through its steps.
package flow

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"strings"

	"github.com/lbcosta/tuskfish/internal/agent"
	"github.com/lbcosta/tuskfish/internal/ask"
	"github.com/lbcosta/tuskfish/internal/checks"
	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/github"
	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/spec"
	"github.com/lbcosta/tuskfish/internal/workspace"
	"github.com/lbcosta/tuskfish/templates"
)

// Flow works on one feature.
type Flow struct {
	Feature *feature.Feature
	Config  config.Config
	Agents  *agent.Runner
	Checks  checks.Checker
	GitHub  github.Client
	Ask     *ask.Terminal
	Out     io.Writer
	// Reopen goes back to the interview of the spec with a first message. It may
	// be nil, and then nothing is asked.
	Reopen  func(ctx context.Context, say string) error
	Version string    // of tuskfish, for the telemetry
	Main    gitx.Repo // the maintainer's own folder, for the cleanup
	// MeterDir holds the measurements, for the cleanup of a measured feature.
	MeterDir string
	Step     bool     // wait for the maintainer after each step
	ready    []string // tasks that needed no work, not told yet
}

// Stop is a pause that waits for the maintainer. It is not a defect.
type Stop struct {
	Reason, Next string
	ByHand       bool // the maintainer chose to stop, so they need no notice
	Shown        bool // the screen already said why, so it is not said again
}

func (s Stop) Error() string {
	return s.Reason + "\nTo go on: " + s.Next
}

// Closing is the last line of a command that ended without finishing.
func Closing(err error) string {
	word := "ERROR"
	if stop, ok := errors.AsType[Stop](err); ok {
		word = "STOPPED"
		if stop.Shown {
			return word
		}
	}
	return word + ": " + err.Error()
}

func (f *Flow) say(format string, args ...any) { _, _ = fmt.Fprintf(f.Out, format+"\n", args...) }

func (f *Flow) stop(next, format string, args ...any) error {
	return Stop{Reason: fmt.Sprintf(format, args...), Next: f.command(next)}
}

// spec reads and hashes the spec, the expected diagrams and the glossary, which
// are approved together. Work without a spec is described by its request, and
// has no hash.
func (f *Flow) spec() (spec.Spec, string, error) {
	if !f.Feature.HasSpec() {
		request := f.Feature.Request
		return spec.Spec{Title: cmp.Or(f.Feature.Subject, request), Goal: request, ForUser: request}, "", nil
	}
	text, err := workspace.Read(f.Feature.Tree, f.Feature.Spec())
	if errors.Is(err, fs.ErrNotExist) {
		return spec.Spec{}, "", f.stop("chat", "The spec does not exist yet.")
	}
	if err != nil {
		return spec.Spec{}, "", err
	}
	files, err := f.specFiles()
	if err != nil {
		return spec.Spec{}, "", err
	}
	hash, err := workspace.Hash(f.Feature.Tree, files)
	return spec.Parse(text), hash, err
}

func (f *Flow) specFiles() ([]string, error) {
	files := []string{f.Feature.Spec()}
	for _, name := range []string{f.Feature.Folder() + "/diagrams.md", glossary} {
		_, err := workspace.Read(f.Feature.Tree, name)
		if err == nil {
			files = append(files, name)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	return files, nil
}

// path shows a file of the feature the way the maintainer can open it.
func (f *Flow) path(name string) string {
	return "file://" + filepath.Join(f.Feature.Tree, filepath.FromSlash(name))
}

// session fills what every session of this project shares.
func (f *Flow) session(name, step, dir, prompt string) agent.Session {
	return agent.Session{
		Agent: name, Step: step, Prompt: prompt, Dir: dir, Model: f.Config.Models[name],
		Minutes: f.Config.Session.MaxMinutes, Turns: f.Config.Session.MaxTurns,
	}
}

// glossary holds the project's names. It may not exist in an older project.
const glossary = "GLOSSARY.md"

// rules returns the constitution, AGENTS.md and the glossary. Claude Code does not load
// AGENTS.md when --agent is used, so they go in the request itself.
func rules(dir string) (string, error) {
	var b strings.Builder
	for _, name := range []string{"constitution.md", "AGENTS.md", glossary} {
		text, err := workspace.Read(dir, name)
		if name == glossary && errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("could not read %s: %w", name, err)
		}
		_, _ = fmt.Fprintf(&b, "<file name=%q>\n%s\n</file>\n", name, strings.TrimSpace(text))
	}
	return b.String(), nil
}

// sees decides what each agent finds in its copy of the project.
type sees func(name string) bool

// code is everything except the documents of the workflow and other features.
func (f *Flow) code(extra ...string) sees {
	return func(name string) bool {
		for _, e := range extra {
			if name == f.Feature.Folder()+"/"+e || strings.HasPrefix(name, f.Feature.Folder()+"/"+e+"/") {
				return true
			}
		}
		top, _, _ := strings.Cut(name, "/")
		return top != "specs" && top != "docs"
	}
}

// goldfishSees is code without what only instructs or configures Claude.
func (f *Flow) goldfishSees(extra ...string) sees {
	code := f.code(extra...)
	return func(name string) bool {
		top, _, _ := strings.Cut(name, "/")
		return code(name) && top != ".claude" && top != ".github" && path.Base(name) != ".gitignore"
	}
}

func prompt(name string) string {
	b, err := fs.ReadFile(templates.Files, "prompts/"+name)
	if err != nil {
		panic(err) // the file is part of the program
	}
	return strings.TrimSpace(string(b))
}

// copy makes a throwaway copy of the last commit.
func (f *Flow) copy(ctx context.Context, keep sees) (dir string, remove func(), err error) {
	return f.export(ctx, "HEAD", keep)
}

// export makes a throwaway copy of a commit or tree.
func (f *Flow) export(ctx context.Context, rev string, keep sees) (dir string, remove func(), err error) {
	dir, remove, err = tempDir()
	if err != nil {
		return "", nil, err
	}
	if err := workspace.Export(ctx, f.Feature.Repo(), rev, dir, keep); err != nil {
		remove()
		return "", nil, err
	}
	return dir, remove, nil
}
