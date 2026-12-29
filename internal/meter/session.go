package meter

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/lbcosta/tuskfish/internal/checks"
	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/sandbox"
	"github.com/lbcosta/tuskfish/internal/telemetry"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

// builderTools are the ones both flows may use without asking. The two flows
// must have the same list.
const builderTools = "Bash,Read,Edit,Write,Glob,Grep,WebSearch"

// settings refuse, without asking the maintainer, what Claude Code would ask
// about. Questions and plans still reach the maintainer. Auto mode is off: it
// would replace the list of allowed actions with the judgment of a classifier.
const settings = `{"autoMemoryEnabled":false,"disableAutoMode":"disable","hooks":{"PermissionRequest":[{"matcher":"^(?!AskUserQuestion$|ExitPlanMode$).*","hooks":[{"type":"command","command":"cat >/dev/null; echo '{\"hookSpecificOutput\":{\"hookEventName\":\"PermissionRequest\",\"decision\":{\"behavior\":\"deny\",\"message\":\"Not on the list of allowed actions.\"}}}'"}]}]}}`

// simpleHome keeps one Claude folder for each feature of the simple flow.
func (s *Store) simpleHome(id string) string { return s.path("homes", id+"-"+Simple) }

// simpleBox describes the container of the simple flow: plan mode with the
// planner's model, and the builder's model after it.
func (s *Store) simpleBox(f *Feature, repo, modules string) (sandbox.Box, error) {
	models, err := s.models()
	if err != nil {
		return sandbox.Box{}, err
	}
	home := s.simpleHome(f.ID)
	command := []string{
		"claude", "--model", "opusplan", "--effort", models["planner"].Effort, "--permission-mode", "plan",
		"--tools", builderTools + ",AskUserQuestion,ExitPlanMode", "--allowedTools", builderTools,
		"--setting-sources", "project", "--strict-mcp-config", "--settings", settings,
	}
	if conversations(home) != nil {
		command = append(command, "--continue")
	} else {
		command = append(command, Message(f))
	}
	env := telemetry.Env(sandbox.Collector, f.ID, Simple, telemetry.ChatStep, "")
	env["ANTHROPIC_DEFAULT_OPUS_MODEL"] = models["planner"].Model
	env["ANTHROPIC_DEFAULT_SONNET_MODEL"] = models["builder"].Model
	return sandbox.Box{
		Net: sandbox.Agents, Terminal: true, Command: command, Env: env,
		Mounts: append(sandbox.Workspace(repo, append([]string{".git"}, sandbox.Protected...)),
			sandbox.Mount{Host: home, Path: sandbox.Home}, checks.Checker{Modules: modules}.ModulesMount()),
	}, nil
}

// modules downloads what the app's go.mod asks for, as tuskfish does between
// sessions: no agent has a network to do it alone.
func modules(ctx context.Context, d sandbox.Docker, repo, dir string) error {
	mod, err := workspace.Read(repo, "go.mod")
	if errors.Is(err, fs.ErrNotExist) {
		return os.MkdirAll(dir, 0o700)
	}
	if err != nil {
		return err
	}
	sum, err := workspace.Read(repo, "go.sum")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	_, newSum, err := checks.Checker{Containers: d, Modules: dir}.Download(ctx, mod, sum)
	if err != nil || newSum == sum {
		return err
	}
	return workspace.Write(repo, "go.sum", newSum)
}

func conversations(home string) []string {
	found, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", "*.jsonl")) // the pattern is valid
	sort.Strings(found)
	return found
}

// keepRecords copies the conversations and the steps of one version, before
// Claude Code or a cleanup deletes them. from is empty for the simple flow.
func (s *Store) keepRecords(ctx context.Context, id, flow, from string) error {
	to := s.path("records", id+"-"+flow)
	home := s.simpleHome(id)
	if from != "" {
		home = filepath.Join(from, "interview")
		for _, name := range []string{"ledger.jsonl", "state.json", "sessions"} {
			if err := copyAny(filepath.Join(from, name), filepath.Join(to, name)); err != nil {
				return err
			}
		}
		if err := keepCode(ctx, from, filepath.Join(to, "feature.bundle")); err != nil {
			return err
		}
	}
	for n, c := range conversations(home) {
		if err := copyAny(c, filepath.Join(to, "conversations", fmt.Sprintf("%02d.jsonl", n))); err != nil {
			return err
		}
	}
	return nil
}

// keepCode saves the whole branch of the feature in one file. It holds the code
// as it was before each fix that Verify asked for, which the branch takes with
// it when it is deleted.
func keepCode(ctx context.Context, from, to string) error {
	b, err := os.ReadFile(filepath.Join(from, "state.json"))
	if err != nil {
		return err
	}
	var f struct {
		Tree   string `json:"tree"`
		Branch string `json:"branch"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return fmt.Errorf("state of the feature: %w", err)
	}
	if _, err := os.Stat(f.Tree); err != nil {
		return fmt.Errorf("the folder of the feature is gone, and its code was not kept: %s", f.Tree)
	}
	// Git runs inside the feature's folder, so the path cannot be relative.
	if to, err = filepath.Abs(to); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	_, err = gitx.Repo{Dir: f.Tree}.Git(ctx, "bundle", "create", to, f.Branch)
	return err
}

func copyAny(from, to string) error {
	info, err := os.Stat(from)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.IsDir() {
		if err := os.RemoveAll(to); err != nil {
			return err
		}
		return os.CopyFS(to, os.DirFS(from))
	}
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	return os.WriteFile(to, b, 0o600) //nolint:gosec // both paths are built by the meter
}

// tuskfishFeature finds where tuskfish keeps the feature built for a request.
func tuskfishFeature(state, id string) (string, error) {
	found, err := filepath.Glob(filepath.Join(state, "*", "*", "state.json"))
	if err != nil {
		return "", err
	}
	for _, p := range found {
		b, err := os.ReadFile(p)
		if err != nil {
			return "", err
		}
		var f struct {
			Meter string `json:"meter"`
		}
		if json.Unmarshal(b, &f) == nil && f.Meter == id {
			return filepath.Dir(p), nil
		}
	}
	return "", fmt.Errorf("no open tuskfish feature with -meter %s was found", id)
}

type talk struct {
	Type    string `json:"type"`
	Meta    bool   `json:"isMeta"`
	Side    bool   `json:"isSidechain"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Result json.RawMessage `json:"toolUseResult"`
}

// answers returns what the maintainer told the agents of one version: typed
// messages and answered questions.
func (s *Store) answers(id, flow string) (string, error) {
	found, err := filepath.Glob(s.path("records", id+"-"+flow, "conversations", "*.jsonl"))
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, p := range found {
		if err := readTalk(p, &b); err != nil {
			return "", err
		}
	}
	return b.String(), nil
}

func readTalk(path string, to *strings.Builder) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close() //nolint:errcheck // read only
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 64<<20)
	for sc.Scan() {
		var t talk
		if json.Unmarshal(sc.Bytes(), &t) != nil || t.Type != "user" || t.Meta || t.Side {
			continue
		}
		to.WriteString(t.said())
	}
	return sc.Err()
}

func (t talk) said() string {
	var typed string
	if json.Unmarshal(t.Message.Content, &typed) == nil {
		return "- " + typed + "\n"
	}
	var asked struct {
		Answers map[string]string `json:"answers"`
	}
	if json.Unmarshal(t.Result, &asked) == nil && len(asked.Answers) > 0 {
		var out []string
		for q, a := range asked.Answers {
			out = append(out, fmt.Sprintf("- Asked %q, the answer was: %s\n", q, a))
		}
		sort.Strings(out)
		return strings.Join(out, "")
	}
	// A plan sent back with a comment arrives as the refusal of a tool.
	var refused string
	if json.Unmarshal(t.Result, &refused) == nil {
		if _, comment, ok := strings.Cut(refused, "the user said:"); ok {
			return "- " + strings.TrimSpace(comment) + "\n"
		}
	}
	return ""
}
