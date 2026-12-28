//go:build e2e

// Package e2e runs the whole flow with real agents on a sample project. It
// needs a logged in `claude` on this computer and spends its quota, so it is
// built only with `-tags e2e` and never runs in CI.
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/lbcosta/tuskfish/internal/sandbox"
)

// host runs agents without containers. A small Claude model plays Gemini,
// which cannot be reached from every place where the test runs.
type host struct {
	sandbox.Docker
	stand string // model that plays Gemini
}

func (h host) Image(ctx context.Context, name string) (string, error) {
	if name == sandbox.Claude || name == sandbox.Gemini {
		return name, nil
	}
	return h.Docker.Image(ctx, name)
}

func (h host) EnsureNetwork(context.Context) error { return nil }

func (h host) Run(ctx context.Context, b sandbox.Box) error {
	switch b.Image {
	case sandbox.Claude:
		return h.claude(ctx, b)
	case sandbox.Gemini:
		return h.gemini(ctx, b)
	}
	return h.Docker.Run(ctx, b)
}

func (h host) claude(ctx context.Context, b sandbox.Box) error {
	ctx, cancel := context.WithTimeout(ctx, b.Timeout)
	defer cancel()
	args := append([]string{}, b.Command[1:]...)
	cmd := exec.CommandContext(ctx, "claude", args...)
	cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = b.Mounts[0].Host, b.Stdin, b.Stdout, b.Stderr
	cmd.Env = append(os.Environ(), "CLAUDE_CODE_DISABLE_MODEL_ACCESS_FALLBACK=1")
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return sandbox.ErrTimeout
	}
	return err
}

var frontMatter = regexp.MustCompile(`(?s)\A---\n.*?\n---\n`)

func (h host) gemini(ctx context.Context, b sandbox.Box) error {
	flag := func(name string) string {
		for i, a := range b.Command {
			if a == name {
				return b.Command[i+1]
			}
		}
		return ""
	}
	dir := b.Mounts[0].Host
	role, err := os.ReadFile(fmt.Sprintf("%s/.agents/agents/%s.md", dir, flag("--agent")))
	if err != nil {
		return err
	}
	prompt := strings.ReplaceAll(frontMatter.ReplaceAllString(string(role), "")+"\n\n"+flag("--print"), sandbox.Work+"/", "./")
	cmd := exec.CommandContext(ctx, "claude", "--print", "--output-format", "json", "--model", h.stand, "--effort", "medium",
		"--tools", "Read", "--allowedTools", "Read", "--permission-mode", "dontAsk", "--setting-sources", "project", "--strict-mcp-config", "--disable-slash-commands")
	cmd.Dir, cmd.Stdin, cmd.Stderr = dir, strings.NewReader(prompt), b.Stderr
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return err
	}
	var r struct {
		Result string `json:"result"`
		Turns  int    `json:"num_turns"`
	}
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		return err
	}
	line, err := json.Marshal(map[string]any{"type": "result", "status": "SUCCESS", "response": r.Result, "num_turns": r.Turns, "usage": map[string]int{"total_tokens": 0}})
	if err != nil {
		return err
	}
	_, err = b.Stdout.Write(append(line, '\n'))
	return err
}
