package meter

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/lbcosta/tuskfish/internal/agent"
	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/templates"
)

// Roles of the meter's own sessions, plus the two models of the simple flow.
var roles = []string{"planner", "builder", "writer", "reviewer", "runner"}

const sessionTurns = 300

// models returns the exact model of each role. The first use freezes them.
func (s *Store) models() (map[string]config.Model, error) {
	app, err := s.app()
	if err != nil {
		return nil, err
	}
	for _, r := range roles {
		if m := app.Models[r]; m.Model == "" || m.Effort == "" {
			return nil, fmt.Errorf("config.json needs models.%s with model and effort", r)
		}
	}
	st, err := s.State()
	if err != nil {
		return nil, err
	}
	if st.Models == nil {
		_, err := s.Log.Append("models", "", "", app.Models)
		return app.Models, err
	}
	for _, r := range roles {
		if st.Models[r] != app.Models[r] {
			return nil, fmt.Errorf("the model of %s changed after it was frozen: it was %s %s", r, st.Models[r].Model, st.Models[r].Effort)
		}
	}
	return app.Models, nil
}

// consult asks one role something that needs no tool.
func consult[T any](ctx context.Context, s *Store, role, request string) (T, error) {
	dir, err := os.MkdirTemp("", "tuskfish-meter-")
	if err != nil {
		var none T
		return none, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	return converse[T](ctx, s, role, agent.Session{Prompt: request, Dir: dir, ReadOnly: []string{"."}})
}

func converse[T any](ctx context.Context, s *Store, role string, session agent.Session) (T, error) {
	var none T
	if s.Agents == nil {
		return none, errors.New("there is no way to open Claude sessions here")
	}
	models, err := s.models()
	if err != nil {
		return none, err
	}
	session.Step, session.Model, session.Minutes, session.Turns = "meter-"+role, models[role], 60, sessionTurns
	v, _, err := agent.Ask[T](ctx, s.Agents, session)
	return v, err
}

func prompt(name string) string {
	b, err := fs.ReadFile(templates.Files, "prompts/"+name+".md")
	if err != nil {
		panic(err) // the file is part of the program
	}
	return strings.TrimSpace(string(b)) + "\n"
}
