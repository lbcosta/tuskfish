package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lbcosta/tuskfish/internal/sandbox"
)

// prepareGemini gives the session a copy of the login, without the files that
// would bring instructions or MCP servers from other places.
func prepareGemini(r *Runner, s Session, _, schema, home string, b *sandbox.Box) error {
	if err := r.Logins.CopyGemini(home); err != nil {
		return err
	}
	to := filepath.Join(home, ".gemini")
	for _, name := range []string{"GEMINI.md", "AGENTS.md", "config/mcp_config.json"} {
		if err := os.Remove(filepath.Join(to, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if err := allowReading(filepath.Join(to, "antigravity-cli", "settings.json")); err != nil {
		return err
	}
	files, err := listFiles(s.Dir)
	if err != nil {
		return err
	}
	// Reading a path that does not exist, or a folder, is denied and ends the
	// session without an answer. The list avoids that. The JSON is asked in the
	// text because --json-schema has no effect together with --agent.
	prompt := s.Prompt + "\n\nThe only files that exist:\n" + files +
		"\n\nAnswer only with one valid JSON object, with no text before or after it, that follows this JSON Schema:\n" + schema
	b.Command = []string{
		"agy", "--print", prompt, "--agent", s.Agent, "--model", s.Model.Model,
		"--output-format", "stream-json", "--print-timeout", fmt.Sprintf("%dm", s.Minutes),
	}
	return nil
}

func allowReading(path string) error {
	settings := map[string]any{}
	b, err := os.ReadFile(path)
	if err == nil && len(b) > 0 {
		err = json.Unmarshal(b, &settings)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	settings["permissions"] = map[string]any{"allow": []string{"read_file(" + sandbox.Work + ")"}}
	if b, err = json.Marshal(settings); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

func listFiles(dir string) (string, error) {
	var lines []string
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if e.Type().IsRegular() && !strings.HasPrefix(rel, ".agents/") {
			lines = append(lines, "- "+sandbox.Work+"/"+filepath.ToSlash(rel))
		}
		return err
	})
	return strings.Join(lines, "\n"), err
}

// The answer comes in the last event, nested at a depth that changed between
// versions, so the object is found by its fields.
func readGemini(stream io.Reader, s Session, out *Outcome) error {
	var last map[string]any
	for e := range events[map[string]any](stream) {
		if e["event"] == "result" || e["type"] == "result" {
			last = e
		}
	}
	r := envelope(last)
	if r == nil {
		out.Problem = "the session ended without a result"
		return nil
	}
	return r.fill(s, out)
}

type geminiResult struct {
	Status   string            `json:"status"`
	Response any               `json:"response"`
	Error    any               `json:"error"`
	Turns    int               `json:"num_turns"`
	Denied   []json.RawMessage `json:"denied_actions"`
	Usage    struct {
		Total int `json:"total_tokens"`
	} `json:"usage"`
}

func envelope(v any) *geminiResult {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	_, status := m["status"]
	_, response := m["response"]
	_, usage := m["usage"]
	if status && (response || usage) {
		b, _ := json.Marshal(m) // it came from JSON
		var r geminiResult
		if json.Unmarshal(b, &r) != nil {
			return nil
		}
		return &r
	}
	for _, x := range m {
		if r := envelope(x); r != nil {
			return r
		}
	}
	return nil
}

func (r geminiResult) fill(s Session, out *Outcome) error {
	out.Turns, out.Tokens = r.Turns, r.Usage.Total
	if t, ok := r.Response.(string); ok {
		out.text = t
	} else if r.Response != nil {
		b, _ := json.Marshal(r.Response) // it came from JSON
		out.text = string(b)
	}
	for _, d := range r.Denied {
		out.Denied = append(out.Denied, short(string(d)))
	}
	failure := ""
	if r.Error != nil {
		failure = fmt.Sprint(r.Error)
	}
	words := []string{"quota", "rate limit", "resource_exhausted"}
	if r.Status != "SUCCESS" && slices.ContainsFunc(words, func(w string) bool { return strings.Contains(strings.ToLower(failure), w) }) {
		return QuotaError{Agent: s.Agent}
	}
	var p []string
	if r.Status != "SUCCESS" {
		p = append(p, "ended with "+r.Status+": "+short(failure))
	}
	if len(out.Denied) > 0 {
		p = append(p, "action denied: "+strings.Join(out.Denied, ", "))
	}
	out.Problem = strings.Join(p, "; ")
	return nil
}

// geminiActs tells each action once, when it starts: its end repeats it. The
// program does not show the reasoning of Gemini.
func geminiActs(line []byte) []act {
	var e struct {
		Step struct {
			State string `json:"state"`
			Type  string `json:"step_type"`
			Tool  string `json:"tool_name"`
			Text  string `json:"text_delta"`
			Info  struct {
				Parameters struct {
					Path string `json:"Path"`
				} `json:"parameters"`
			} `json:"tool_info"`
		} `json:"step_update"`
	}
	switch {
	case json.Unmarshal(line, &e) != nil || e.Step.State != "ACTIVE":
		return nil
	case e.Step.Text != "":
		return []act{{text: "writes the answer"}}
	case e.Step.Type != "tool":
		return nil
	}
	a := action(e.Step.Tool, e.Step.Info.Parameters.Path)
	a.whole = e.Step.Info.Parameters.Path != ""
	return []act{a}
}
