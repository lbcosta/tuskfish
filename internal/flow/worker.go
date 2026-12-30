package flow

import (
	"context"
	"errors"
	"os"

	"github.com/lbcosta/tuskfish/internal/agent"
	"github.com/lbcosta/tuskfish/internal/sandbox"
)

// worker is an agent that writes: it keeps its copy of the project and its
// conversation from one attempt to the next.
type worker struct {
	name, step string
	dir, home  string
	readOnly   []string
	resume     string  // conversation to continue; empty starts a new one
	spent      float64 // cost that the conversation has reported
	seconds    int     // that its sessions took
	remove     func()
}

// hire gives a writing agent a new copy of the last commit.
func (f *Flow) hire(ctx context.Context, name, step string) (*worker, error) {
	dir, remove, err := f.copy(ctx, f.writers())
	if err != nil {
		return nil, err
	}
	home, err := os.MkdirTemp("", "tuskfish-home-")
	if err != nil {
		remove()
		return nil, err
	}
	w := &worker{name: name, step: step, dir: dir, home: home, remove: func() { remove(); _ = os.RemoveAll(home) }}
	if w.readOnly, err = f.readOnly(dir, name == "builder"); err != nil {
		w.remove()
		return nil, err
	}
	return w, nil
}

// askWorker sends the whole request to a new conversation, and only what is new to
// one that goes on. The text it returns is why the session was useless, which
// counts as an attempt.
func askWorker[T any](ctx context.Context, f *Flow, w *worker, whole, news string) (T, string, error) {
	request := news
	if w.resume == "" {
		text, err := rules(w.dir)
		if err != nil {
			var none T
			return none, "", err
		}
		request = text + "\n" + whole + news
	}
	s := f.session(w.name, w.step, w.dir, request)
	s.ReadOnly, s.Home, s.Resume = w.readOnly, w.home, w.resume
	if w.resume != "" {
		s.Spent = w.spent
	}
	s.Tools = []string{"Bash", "Read", "Edit", "Write", "Glob", "Grep"}
	s.Mounts = []sandbox.Mount{f.Checks.ModulesMount()}
	v, out, err := agent.Once[T](ctx, f.Agents, s)
	w.seconds += out.Seconds
	var invalid agent.InvalidError
	if errors.As(err, &invalid) {
		w.resume, w.spent = "", 0
		return v, "the session ended without a valid answer: " + invalid.Problem, nil
	}
	w.resume, w.spent = out.Session, out.Total
	return v, "", err
}
