// Package config reads workflow.yaml, the values the maintainer sets for a project.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// File is the name of the settings file at the project's root.
const File = "workflow.yaml"

// Unchosen marks a model the maintainer still has to pick.
const Unchosen = "choose-one"

// ClaudeAgents and GeminiAgents are the agents of the feature path.
// None may be called "plan": Claude Code has an agent with that name and
// ignores ours.
var (
	ClaudeAgents = []string{"planner", "tester", "builder"}
	GeminiAgents = []string{"spec-reviewer", "plan-reviewer", "code-reviewer", "standards-reviewer"}
	efforts      = []string{"low", "medium", "high", "xhigh", "max"}
)

// titles are the names the maintainer sees. The program behind each agent is a
// setting, so the screens never mention it.
var titles = map[string]string{
	"planner":            "Planner",
	"tester":             "Tester",
	"builder":            "Builder",
	"spec-reviewer":      "Spec Reviewer",
	"plan-reviewer":      "Plan Reviewer",
	"code-reviewer":      "Code Reviewer",
	"standards-reviewer": "Standards Reviewer",
}

// Title is how the screens call an agent.
func Title(agent string) string {
	if t := titles[agent]; t != "" {
		return t
	}
	return strings.TrimSpace("agent " + agent)
}

// Model is the exact model of one agent. Effort applies to Claude only.
type Model struct {
	Model  string `yaml:"model" json:"model"`
	Effort string `yaml:"effort" json:"effort"`
}

// Config mirrors workflow.yaml. Every key is required, so a value never comes
// from a default the maintainer cannot see.
type Config struct {
	Maintainer string `yaml:"maintainer"`
	Spec       struct {
		MaxCriteria int `yaml:"max_criteria"`
	} `yaml:"spec"`
	Tasks struct {
		MaxCriteria int `yaml:"max_criteria"`
	} `yaml:"tasks"`
	Goldfish struct {
		MaxRounds int `yaml:"max_rounds"`
	} `yaml:"goldfish"`
	Builder struct {
		MaxAttempts        int `yaml:"max_attempts"`
		MaxSessions        int `yaml:"max_sessions"`
		MaxTasksPerSession int `yaml:"max_tasks_per_session"`
	} `yaml:"builder"`
	Verify struct {
		MaxLoops      int `yaml:"max_loops"`
		MaxComplexity int `yaml:"max_complexity"`
	} `yaml:"verify"`
	PR struct {
		MaxLines int `yaml:"max_lines"`
	} `yaml:"pr"`
	CI struct {
		MaxMinutes  int `yaml:"max_minutes"`
		MaxFailures int `yaml:"max_failures"`
	} `yaml:"ci"`
	Context struct {
		MaxLines int `yaml:"max_lines"`
	} `yaml:"context"`
	Session struct {
		MaxMinutes int `yaml:"max_minutes"`
		MaxTurns   int `yaml:"max_turns"`
	} `yaml:"session"`
	Sensitive struct {
		Paths []string `yaml:"paths"`
	} `yaml:"sensitive"`
	MCP struct {
		Allowed []string `yaml:"allowed"`
	} `yaml:"mcp"`
	Models map[string]Model `yaml:"models"`
}

// Load reads and checks a workflow.yaml.
func Load(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("%s is missing. Run: tuskfish init", File)
	}
	if err != nil {
		return Config{}, err
	}
	c, err := Parse(b)
	if err != nil && outdated(b) {
		return Config{}, ErrOld
	}
	return c, err
}

// LoadUpgraded is Load for whoever only reads: a file of an older tuskfish is
// brought up to date in memory, and nothing is written.
func LoadUpgraded(path string) (Config, error) {
	c, err := Load(path)
	if !errors.Is(err, ErrOld) {
		return c, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	text, _ := Upgrade(string(b))
	return Parse([]byte(text))
}

// Parse decodes the file. An unknown key is an error: a misspelled limit would
// otherwise be ignored in silence.
func Parse(b []byte) (Config, error) {
	var c Config
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	if err := d.Decode(&c); err != nil {
		return Config{}, fmt.Errorf("invalid %s: %w", File, err)
	}
	if p := c.problems(); len(p) > 0 {
		return Config{}, fmt.Errorf("invalid %s:\n- %s", File, strings.Join(p, "\n- "))
	}
	return c, nil
}

func (c Config) problems() []string {
	var p []string
	if c.Maintainer == "" {
		p = append(p, "maintainer is empty")
	}
	for _, l := range c.limits() {
		if l.value < 1 {
			p = append(p, l.key+" must be a number above zero")
		}
	}
	if len(c.Sensitive.Paths) == 0 {
		p = append(p, "sensitive.paths is empty")
	}
	return append(p, c.modelProblems()...)
}

type limit struct {
	key   string
	value int
}

func (c Config) limits() []limit {
	return []limit{
		{"spec.max_criteria", c.Spec.MaxCriteria},
		{"tasks.max_criteria", c.Tasks.MaxCriteria},
		{"goldfish.max_rounds", c.Goldfish.MaxRounds},
		{"builder.max_attempts", c.Builder.MaxAttempts},
		{"builder.max_sessions", c.Builder.MaxSessions},
		{"builder.max_tasks_per_session", c.Builder.MaxTasksPerSession},
		{"verify.max_loops", c.Verify.MaxLoops},
		{"verify.max_complexity", c.Verify.MaxComplexity},
		{"pr.max_lines", c.PR.MaxLines},
		{"ci.max_minutes", c.CI.MaxMinutes},
		{"ci.max_failures", c.CI.MaxFailures},
		{"context.max_lines", c.Context.MaxLines},
		{"session.max_minutes", c.Session.MaxMinutes},
		{"session.max_turns", c.Session.MaxTurns},
	}
}

func (c Config) modelProblems() []string {
	var p []string
	for _, a := range slices.Concat(ClaudeAgents, GeminiAgents) {
		if c.Models[a].Model == "" {
			p = append(p, "models."+a+" without a model")
		}
	}
	for _, a := range ClaudeAgents {
		if !slices.Contains(efforts, c.Models[a].Effort) {
			p = append(p, "models."+a+".effort must be one of: "+strings.Join(efforts, ", "))
		}
	}
	for a := range c.Models {
		if !slices.Contains(ClaudeAgents, a) && !slices.Contains(GeminiAgents, a) {
			p = append(p, "models."+a+" is not an agent")
		}
	}
	slices.Sort(p)
	return p
}

// Pending returns the agents whose model was not chosen yet.
func (c Config) Pending() []string {
	var out []string
	for _, a := range slices.Concat(ClaudeAgents, GeminiAgents) {
		if c.Models[a].Model == Unchosen {
			out = append(out, a)
		}
	}
	return out
}
