// Package agent opens one agent session at a time and decides whether its
// answer can be trusted.
package agent

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lbcosta/tuskfish/internal/answer"
	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/login"
	"github.com/lbcosta/tuskfish/internal/sandbox"
)

// Containers starts containers. sandbox.Docker is the real one.
type Containers interface {
	Image(ctx context.Context, name string) (string, error)
	EnsureNetwork(ctx context.Context) error
	Run(ctx context.Context, b sandbox.Box) error
}

// Runner opens sessions.
type Runner struct {
	Containers Containers
	Logins     login.Store
	LogDir     string                              // raw output of every session
	Env        func(step string) map[string]string // telemetry settings, may be nil
	Record     func(kind string, data any) error
	Progress   io.Writer // where to tell what the agent is doing, may be nil
}

// Session is one request to one agent.
type Session struct {
	Agent    string // file name of the agent's definition, without .md; empty for none
	Image    string // when it is not the usual one for the agent
	Step     string // name used in the records
	Prompt   string
	Dir      string   // copy of the project that the agent sees
	ReadOnly []string // paths the agent cannot change; "." means all of them
	Tools    []string // Claude only
	Model    config.Model
	Minutes  int
	Turns    int      // Claude only
	Home     string   // kept between sessions when set; needed to resume
	Resume   string   // session to continue
	Spent    float64  // cost that the resumed conversation had already reported
	Sites    []string // hosts the agent may open, besides the ones it needs to work
	Mounts   []sandbox.Mount
	Direct   []string // hosts of the agents' network, reached without the proxy
}

// Outcome is what a session left behind, valid or not.
type Outcome struct {
	Session string   `json:"session"`
	Agent   string   `json:"agent"`
	Step    string   `json:"step"`
	Model   string   `json:"model"`
	Effort  string   `json:"effort,omitempty"`
	Seconds int      `json:"seconds"`
	Turns   int      `json:"turns"`
	CostUSD float64  `json:"cost_usd,omitempty"`
	Total   float64  `json:"total_usd,omitempty"` // cost of the whole conversation so far
	Tokens  int      `json:"tokens,omitempty"`
	Quota   *Quota   `json:"quota,omitempty"`
	Denied  []string `json:"denied,omitempty"`
	Problem string   `json:"problem,omitempty"`
	text    string
}

// Quota is how much of the subscription's limits was in use, from 0 to 1.
type Quota struct {
	FiveHours float64 `json:"five_hours"`
	SevenDays float64 `json:"seven_days"`
}

// QuotaError means the subscription's limit was reached: trying again now is useless.
type QuotaError struct {
	Agent  string
	Resets time.Time // zero when unknown
}

func (e QuotaError) Error() string {
	account := "Claude" // here the account matters: the limit is of the login
	if kindOf(e.Agent).image == sandbox.Gemini {
		account = "Gemini"
	}
	when := ""
	if !e.Resets.IsZero() {
		when = ". It comes back on " + e.Resets.Local().Format("Jan 2 at 15:04")
	}
	return "the quota of your " + account + " account ran out, in the session of the " + config.Title(e.Agent) + when
}

// InvalidError means the session ran but its answer cannot be used.
type InvalidError struct{ Agent, Problem string }

func (e InvalidError) Error() string {
	return fmt.Sprintf("the answer of the %s is not valid: %s", config.Title(e.Agent), e.Problem)
}

// Ask opens a session and reads its answer as T. An invalid answer gets one
// second chance, in a new session.
func Ask[T any](ctx context.Context, r *Runner, s Session) (T, Outcome, error) {
	v, out, err := Once[T](ctx, r, s)
	var invalid InvalidError
	if errors.As(err, &invalid) {
		v, out, err = Once[T](ctx, r, s)
	}
	return v, out, err
}

// Once is Ask without the second chance.
func Once[T any](ctx context.Context, r *Runner, s Session) (T, Outcome, error) {
	var v T
	out, err := r.run(ctx, s, answer.Schema[T]())
	if err == nil && out.Problem == "" {
		if v, err = answer.Parse[T](out.text); err != nil {
			out.Problem, err = err.Error(), nil
		}
	}
	if e := r.Record("session", out); e != nil {
		return v, out, e
	}
	if err == nil && out.Problem != "" {
		err = InvalidError{s.Agent, out.Problem}
	}
	return v, out, err
}

func (r *Runner) run(ctx context.Context, s Session, schema string) (Outcome, error) {
	out := Outcome{Session: s.Resume, Agent: s.Agent, Step: s.Step, Model: s.Model.Model, Effort: s.Model.Effort}
	if out.Session == "" {
		out.Session = newID()
	}
	home, clean, err := s.home()
	if err != nil {
		return out, err
	}
	defer clean()
	kind := kindOf(s.Agent)
	box, err := r.box(ctx, kind, s, home)
	if err != nil {
		return out, err
	}
	if err := kind.prepare(r, s, out.Session, schema, home, &box); err != nil {
		return out, err
	}
	stream, failure, err := r.execute(ctx, box, s.Step, kind.acts, &out)
	if err != nil {
		return out, err
	}
	if err := kind.read(stream, s, &out); err != nil {
		return out, err
	}
	if failure != nil {
		out.Problem = strings.TrimSuffix(failure.Error()+"; "+out.Problem, "; ")
	}
	return out, nil
}

func (r *Runner) box(ctx context.Context, kind agentKind, s Session, home string) (sandbox.Box, error) {
	if err := r.Containers.EnsureNetwork(ctx); err != nil {
		return sandbox.Box{}, err
	}
	image, err := r.Containers.Image(ctx, cmp.Or(s.Image, kind.image))
	b := sandbox.Box{
		Name: s.Agent, Image: image, Net: sandbox.Agents, Sites: s.Sites, Timeout: time.Duration(s.Minutes) * time.Minute,
		Mounts:  append(append(s.workspace(), sandbox.Mount{Host: home, Path: sandbox.Home}), s.Mounts...),
		Secrets: map[string]string{},
	}
	if r.Env != nil {
		b.Env = r.Env(s.Step)
	}
	if len(s.Direct) > 0 {
		hosts := strings.Join(s.Direct, ",")
		b.Env = map[string]string{"NO_PROXY": hosts, "no_proxy": hosts}
	}
	return b, err
}

// execute returns the session's output and why its program failed, if it did.
// The error is for what makes the session meaningless, such as a cancellation.
func (r *Runner) execute(ctx context.Context, b sandbox.Box, step string, acts func([]byte) []string, out *Outcome) (io.Reader, error, error) {
	var stream, msg bytes.Buffer
	log, err := r.log(step, out.Session)
	if err != nil {
		return nil, nil, err
	}
	b.Stdout, b.Stderr = io.MultiWriter(&stream, log), io.MultiWriter(&msg, log)
	if r.Progress != nil {
		w := watch(r.Progress, acts)
		defer w.stop()
		b.Stdout = io.MultiWriter(&stream, log, w)
	}
	start := time.Now()
	failure := r.Containers.Run(ctx, b)
	out.Seconds = int(time.Since(start).Seconds())
	if err := errors.Join(ctx.Err(), log.Close()); err != nil {
		return nil, nil, err
	}
	if errors.Is(failure, sandbox.ErrDocker) {
		return nil, nil, fmt.Errorf("%w: %s", failure, short(msg.String()))
	}
	if failure != nil && !errors.Is(failure, sandbox.ErrTimeout) {
		failure = fmt.Errorf("the agent's program ended with an error (%w): %s", failure, short(msg.String()))
	}
	return &stream, failure, nil
}

type agentKind struct {
	image   string
	prepare func(r *Runner, s Session, id, schema, home string, b *sandbox.Box) error
	read    func(stream io.Reader, s Session, out *Outcome) error
	acts    func(line []byte) []string // what the agent did, in plain words
}

func kindOf(agent string) agentKind {
	for _, g := range config.GeminiAgents {
		if g == agent {
			return agentKind{sandbox.Gemini, prepareGemini, readGemini, geminiActs}
		}
	}
	return agentKind{sandbox.Claude, prepareClaude, readClaude, claudeActs}
}

func (s Session) workspace() []sandbox.Mount {
	for _, p := range s.ReadOnly {
		if p == "." {
			return []sandbox.Mount{{Host: s.Dir, Path: sandbox.Work, ReadOnly: true}}
		}
	}
	return sandbox.Workspace(s.Dir, append(append([]string{}, sandbox.Protected...), s.ReadOnly...))
}

// home returns the agent's home folder. A new one for each session keeps one
// session's notes and history away from the next.
func (s Session) home() (string, func(), error) {
	if s.Home != "" {
		return s.Home, func() {}, os.MkdirAll(s.Home, 0o700)
	}
	dir, err := os.MkdirTemp("", "tuskfish-home-")
	return dir, func() { _ = os.RemoveAll(dir) }, err
}

func (r *Runner) log(step, session string) (*os.File, error) {
	if err := os.MkdirAll(r.LogDir, 0o700); err != nil {
		return nil, err
	}
	name := fmt.Sprintf("%s-%s-%s.jsonl", time.Now().Format("20060102-150405"), step, session[:8])
	return os.OpenFile(filepath.Join(r.LogDir, name), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
}

func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // never fails: it crashes the program instead
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	h := hex.EncodeToString(b[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func short(s string) string {
	r := []rune(s)
	if len(r) > 400 {
		return string(r[:400]) + "…"
	}
	return s
}
