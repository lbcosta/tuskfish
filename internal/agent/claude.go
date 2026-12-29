package agent

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/lbcosta/tuskfish/internal/sandbox"
)

func prepareClaude(r *Runner, s Session, id, schema, _ string, b *sandbox.Box) error {
	token, err := r.Logins.Claude()
	if err != nil {
		return err
	}
	b.Secrets["CLAUDE_CODE_OAUTH_TOKEN"] = token
	b.Stdin = strings.NewReader(s.Prompt)
	tools := strings.Join(s.Tools, ",")
	b.Command = []string{
		"claude", "--print", "--output-format", "stream-json", "--verbose",
		"--model", s.Model.Model, "--effort", s.Model.Effort, "--max-turns", strconv.Itoa(s.Turns),
		"--permission-mode", "dontAsk", "--tools", tools, "--allowedTools", tools,
		// Only the project's settings, no MCP server and no skill.
		"--setting-sources", "project", "--strict-mcp-config", "--disable-slash-commands",
		"--json-schema", schema,
		// Without it the reasoning comes empty. It is billed the same.
		"--thinking-display", "summarized",
	}
	if s.Agent != "" {
		b.Command = append(b.Command, "--agent", s.Agent)
	}
	if s.Resume != "" {
		b.Command = append(b.Command, "--resume", id)
	} else {
		b.Command = append(b.Command, "--session-id", id)
	}
	return nil
}

type claudeEvent struct {
	Type       string            `json:"type"`
	Subtype    string            `json:"subtype"`
	MCPServers []json.RawMessage `json:"mcp_servers"`
	IsError    bool              `json:"is_error"`
	Result     string            `json:"result"`
	Turns      int               `json:"num_turns"`
	Cost       float64           `json:"total_cost_usd"`
	Structured json.RawMessage   `json:"structured_output"`
	Models     map[string]any    `json:"modelUsage"`
	Denials    []struct {
		Tool  string          `json:"tool_name"`
		Input json.RawMessage `json:"tool_input"`
	} `json:"permission_denials"`
	Limit struct {
		Status  string `json:"status"`
		Resets  int64  `json:"resetsAt"`
		Windows map[string]struct {
			Used float64 `json:"utilization"`
		} `json:"unifiedWindows"`
	} `json:"rate_limit_info"`
}

func readClaude(stream io.Reader, s Session, out *Outcome) error {
	var problems []string
	finished := false
	for e := range events[claudeEvent](stream) {
		switch e.Type {
		case "system":
			if e.Subtype == "init" && len(e.MCPServers) > 0 {
				problems = append(problems, fmt.Sprintf("%d MCPs loaded without permission", len(e.MCPServers)))
			}
		case "rate_limit_event":
			w := e.Limit.Windows
			out.Quota = &Quota{w["five_hour"].Used, w["seven_day"].Used}
			if e.Limit.Status == "rejected" {
				return QuotaError{s.Agent, time.Unix(e.Limit.Resets, 0)}
			}
		case "result":
			finished = true
			problems = append(problems, e.result(s, out)...)
		}
	}
	if !finished {
		problems = append(problems, "the session ended without a result")
	}
	out.Problem = strings.Join(problems, "; ")
	return nil
}

func (e claudeEvent) result(s Session, out *Outcome) []string {
	var p []string
	out.Turns, out.text = e.Turns, string(e.Structured)
	// Claude Code reports the cost of the whole conversation. A total below what
	// was already spent can only be of a new one.
	out.Total, out.CostUSD = e.Cost, e.Cost
	if e.Cost >= s.Spent {
		out.CostUSD = e.Cost - s.Spent
	}
	if out.text == "" || out.text == "null" {
		out.text = e.Result
	}
	if e.IsError || e.Subtype != "success" {
		p = append(p, "ended with an error: "+e.Subtype+" "+short(e.Result))
	}
	for _, d := range e.Denials {
		out.Denied = append(out.Denied, d.Tool+" "+short(string(d.Input)))
	}
	if len(out.Denied) > 0 {
		p = append(p, "action denied: "+strings.Join(out.Denied, ", "))
	}
	if !e.IsError {
		p = append(p, e.otherModel(s.Model.Model)...)
	}
	return p
}

// otherModel complains when the model asked for did not answer.
func (e claudeEvent) otherModel(asked string) []string {
	var used []string
	for m := range e.Models {
		if m == asked || strings.HasPrefix(m, asked+"[") {
			return nil
		}
		used = append(used, m)
	}
	return []string{fmt.Sprintf("asked for the model %s, and the session used: %s", asked, strings.Join(used, ", "))}
}

// events yields each line that is a JSON object of the expected shape.
func events[T any](r io.Reader) func(func(T) bool) {
	return func(yield func(T) bool) {
		sc := bufio.NewScanner(r)
		sc.Buffer(nil, 64<<20)
		for sc.Scan() {
			var e T
			if json.Unmarshal(sc.Bytes(), &e) == nil && !yield(e) {
				return
			}
		}
	}
}
