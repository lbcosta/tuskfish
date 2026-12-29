package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/login"
	"github.com/lbcosta/tuskfish/internal/sandbox"
)

// fake answers with one prepared output per session.
type fake struct {
	outputs []string
	boxes   []sandbox.Box
	err     error
	look    func(sandbox.Box)
}

func (f *fake) Image(_ context.Context, name string) (string, error) { return name, nil }
func (f *fake) EnsureNetwork(context.Context) error                  { return nil }
func (f *fake) Run(_ context.Context, b sandbox.Box) error {
	if f.look != nil {
		f.look(b)
	}
	_, _ = b.Stdout.Write([]byte(f.outputs[min(len(f.boxes), len(f.outputs)-1)]))
	f.boxes = append(f.boxes, b)
	return f.err
}

type reply struct {
	OK bool `json:"ok"`
}

const token = "sk-ant-" + "oat01-" + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func runner(t *testing.T, f *fake) (*Runner, *[]Outcome) {
	t.Helper()
	store := login.Store{Dir: t.TempDir()}
	if err := store.SaveClaude(token); err != nil {
		t.Fatal(err)
	}
	home, err := store.GeminiHome()
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"login.json": "{}", "GEMINI.md": "personal", "config/mcp_config.json": "{}"} {
		p := filepath.Join(home, ".gemini", name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var seen []Outcome
	return &Runner{Containers: f, Logins: store, LogDir: t.TempDir(), Record: func(_ string, v any) error {
		seen = append(seen, v.(Outcome))
		return nil
	}}, &seen
}

func claude(t *testing.T) Session {
	return Session{Agent: "planner", Step: "plan", Prompt: "hi", Dir: t.TempDir(), ReadOnly: []string{"."}, Tools: []string{"Read"}, Model: config.Model{Model: "m-1", Effort: "low"}, Minutes: 1, Turns: 5}
}

const goodClaude = `{"type":"system","subtype":"init","mcp_servers":[]}
{"type":"result","subtype":"success","num_turns":2,"total_cost_usd":0.5,"structured_output":{"ok":true},"modelUsage":{"m-1[1m]":{}}}
`

func TestClaudeAnswer(t *testing.T) {
	f := &fake{outputs: []string{goodClaude}}
	r, seen := runner(t, f)
	v, out, err := Ask[reply](t.Context(), r, claude(t))
	if err != nil || !v.OK || out.CostUSD != 0.5 || len(*seen) != 1 {
		t.Fatal(v, out, err)
	}
	b := f.boxes[0]
	if strings.Contains(strings.Join(b.Command, " "), token) || b.Secrets["CLAUDE_CODE_OAUTH_TOKEN"] != token {
		t.Error("the token must go only through the environment")
	}
	if len(b.Mounts) != 2 || !b.Mounts[0].ReadOnly {
		t.Errorf("%+v", b.Mounts)
	}
}

func TestClaudeRefusals(t *testing.T) {
	for want, change := range map[string][2]string{
		"action denied":    {`"num_turns":2`, `"permission_denials":[{"tool_name":"Bash","tool_input":{"command":"x"}}]`},
		"MCPs loaded":      {`"mcp_servers":[]`, `"mcp_servers":[{"name":"x"}]`},
		"used: m-2":        {`m-1[1m]`, `m-2`},
		"missing ok":       {`{"ok":true}`, `{}`},
		"with an error":    {`"subtype":"success"`, `"subtype":"error_max_turns","is_error":true`},
		"without a result": {`"type":"result"`, `"type":"other"`},
	} {
		f := &fake{outputs: []string{strings.Replace(goodClaude, change[0], change[1], 1)}}
		r, seen := runner(t, f)
		_, _, err := Ask[reply](t.Context(), r, claude(t))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
		if len(f.boxes) != 2 || len(*seen) != 2 {
			t.Errorf("%s: %d sessions and %d records, want 2 and 2", want, len(f.boxes), len(*seen))
		}
	}
}

func TestSecondChance(t *testing.T) {
	f := &fake{outputs: []string{"", goodClaude}}
	r, _ := runner(t, f)
	if v, _, err := Ask[reply](t.Context(), r, claude(t)); err != nil || !v.OK {
		t.Error(v, err)
	}
}

func TestQuotaStopsAtOnce(t *testing.T) {
	f := &fake{outputs: []string{`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1798507800}}`}}
	r, _ := runner(t, f)
	_, _, err := Ask[reply](t.Context(), r, claude(t))
	var q QuotaError
	if !errors.As(err, &q) || q.Resets.IsZero() || len(f.boxes) != 1 {
		t.Error(err, len(f.boxes))
	}
}

func TestTimeoutIsAnInvalidAnswer(t *testing.T) {
	f := &fake{outputs: []string{goodClaude}, err: sandbox.ErrTimeout}
	r, _ := runner(t, f)
	var invalid InvalidError
	if _, _, err := Ask[reply](t.Context(), r, claude(t)); !errors.As(err, &invalid) {
		t.Error(err)
	}
}

func TestDockerRefusalStopsAtOnce(t *testing.T) {
	f := &fake{outputs: []string{""}, err: sandbox.ErrDocker}
	r, _ := runner(t, f)
	if _, _, err := Ask[reply](t.Context(), r, claude(t)); !errors.Is(err, sandbox.ErrDocker) || len(f.boxes) != 1 {
		t.Error(err, len(f.boxes))
	}
}

func gemini(t *testing.T) Session {
	s := claude(t)
	s.Agent = "goldfish-spec"
	if err := os.WriteFile(filepath.Join(s.Dir, "a.go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return s
}

const goodGemini = `{"event":"init"}
{"event":"result","data":{"status":"SUCCESS","response":"Here: {\"ok\":true}","num_turns":3,"usage":{"total_tokens":10}}}
`

func TestGeminiAnswer(t *testing.T) {
	f := &fake{outputs: []string{goodGemini}}
	f.look = func(b sandbox.Box) {
		home := filepath.Join(b.Mounts[1].Host, ".gemini")
		for name, want := range map[string]bool{"login.json": true, "GEMINI.md": false, "config/mcp_config.json": false, "antigravity-cli/settings.json": true} {
			if _, err := os.Stat(filepath.Join(home, name)); (err == nil) != want {
				t.Errorf("%s in the session's home: %v", name, err)
			}
		}
	}
	r, _ := runner(t, f)
	v, out, err := Ask[reply](t.Context(), r, gemini(t))
	if err != nil || !v.OK || out.Tokens != 10 {
		t.Fatal(v, out, err)
	}
	if b := f.boxes[0]; !strings.Contains(b.Command[2], "- /work/a.go") || len(b.Secrets) > 0 {
		t.Error("files must be listed, and Gemini must not get Claude's token:", b.Command[2])
	}
}

func TestGeminiRefusals(t *testing.T) {
	for want, change := range map[string][2]string{
		"action denied":      {`"num_turns":3`, `"denied_actions":[{"action":"read_file(/x)"}]`},
		"empty answer":       {`Here: {\"ok\":true}`, ``},
		"ended with FAILURE": {`SUCCESS`, `FAILURE`},
		"without a result":   {`"event":"result"`, `"event":"step"`},
	} {
		f := &fake{outputs: []string{strings.Replace(goodGemini, change[0], change[1], 1)}}
		r, _ := runner(t, f)
		if _, _, err := Ask[reply](t.Context(), r, gemini(t)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
	f := &fake{outputs: []string{`{"event":"result","status":"ERROR","response":"","error":"Quota exceeded"}`}}
	r, _ := runner(t, f)
	var q QuotaError
	if _, _, err := Ask[reply](t.Context(), r, gemini(t)); !errors.As(err, &q) {
		t.Error(err)
	}
}

func TestTheQuotaErrorSaysWhichAccount(t *testing.T) {
	for agent, want := range map[string]string{
		"tester":        "the quota of your Claude account ran out, in the session of the Tester",
		"goldfish-spec": "the quota of your Gemini account ran out, in the session of the Spec Reviewer",
	} {
		if got := (QuotaError{Agent: agent}).Error(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
