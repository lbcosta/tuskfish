package agent

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/lbcosta/tuskfish/internal/sandbox"
)

// quiet is how long an agent may say nothing before the watcher says that it
// is still there.
const quiet = 30 * time.Second

// longest is where a line is cut, in letters.
const longest = 200

// watcher tells, one line for each action, what the agent is doing. It reads
// the session's output as it comes and never fails: it only informs.
type watcher struct {
	out   io.Writer
	acts  func(line []byte) []string
	said  string // the last thing told
	mind  int    // tokens of the reasoning in progress, when the agent counts them
	start time.Time
	done  chan struct{}
	gone  sync.WaitGroup

	mu   sync.Mutex
	last time.Time
	rest []byte // the line that is not complete yet
}

func watch(out io.Writer, acts func([]byte) []string) *watcher {
	w := &watcher{out: out, acts: acts, start: time.Now(), last: time.Now(), done: make(chan struct{})}
	w.gone.Go(func() { w.beat(quiet) })
	return w
}

func (w *watcher) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.rest = append(w.rest, p...)
	for {
		line, rest, found := bytes.Cut(w.rest, []byte("\n"))
		if !found {
			return len(p), nil
		}
		w.rest = rest
		if n := thinking(line); n > 0 {
			w.mind = n
		}
		for _, act := range w.acts(line) {
			if act != w.said {
				w.said, w.mind = act, 0
				w.say(act)
			}
		}
	}
}

func (w *watcher) say(what string) {
	w.last = time.Now()
	_, _ = fmt.Fprintf(w.out, "  %6s  %s\n", time.Since(w.start).Round(time.Second), what)
}

// beat shows that a long silence is thinking, not a hang.
func (w *watcher) beat(every time.Duration) {
	tick := time.NewTicker(every / 4)
	defer tick.Stop()
	for {
		select {
		case <-w.done:
			return
		case <-tick.C:
			w.mu.Lock()
			if time.Since(w.last) >= every {
				w.say(w.alive())
			}
			w.mu.Unlock()
		}
	}
}

func (w *watcher) alive() string {
	doing := "still working"
	if w.mind > 0 {
		doing = fmt.Sprintf("still thinking, about %d tokens so far", w.mind)
	}
	return doing + ". The last thing seen: " + cmp.Or(w.said, "the session started")
}

// thinking reads the counter that Claude sends while it reasons.
func thinking(line []byte) int {
	var e struct {
		Subtype string `json:"subtype"`
		Tokens  int    `json:"estimated_tokens"`
	}
	if json.Unmarshal(line, &e) != nil || e.Subtype != "thinking_tokens" {
		return 0
	}
	return e.Tokens
}

// stop waits for the last line, so that nothing is written after the session.
func (w *watcher) stop() {
	close(w.done)
	w.gone.Wait()
}

type claudeAct struct {
	Type    string `json:"type"`
	Message struct {
		Content []struct {
			Type string `json:"type"`
			Name string `json:"name"`
			// A summary of the reasoning, made by the API: see --thinking-display.
			Thinking string `json:"thinking"`
			Input    struct {
				File    string `json:"file_path"`
				Pattern string `json:"pattern"`
				Query   string `json:"query"`
				URL     string `json:"url"`
				Command string `json:"command"`
			} `json:"input"`
		} `json:"content"`
	} `json:"message"`
}

var verbs = map[string]string{
	"Read": "reads", "Write": "writes", "Edit": "edits", "Glob": "looks for files", "Grep": "searches for",
	"WebSearch": "searches the web for", "WebFetch": "opens", "Bash": "runs", "StructuredOutput": "hands in the answer",
	"read_file": "reads", // Gemini
}

func claudeActs(line []byte) []string {
	var e claudeAct
	if json.Unmarshal(line, &e) != nil || e.Type != "assistant" {
		return nil
	}
	var acts []string
	for _, c := range e.Message.Content {
		for thought := range strings.Lines(c.Thinking) {
			if strings.TrimSpace(thought) != "" {
				acts = append(acts, plain("thinks: "+thought))
			}
		}
		if c.Type != "tool_use" {
			continue
		}
		i := c.Input
		what := cmp.Or(i.File, i.Pattern, i.Query, i.URL, i.Command)
		acts = append(acts, act(c.Name, what))
	}
	return acts
}

func act(tool, what string) string {
	return plain(cmp.Or(verbs[tool], tool) + " " + strings.TrimPrefix(what, sandbox.Work+"/"))
}

// plain makes one short line of a text written by an agent, without the
// control characters that could change what the terminal shows.
func plain(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, s)
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > longest {
		return string(r[:longest]) + "…"
	}
	return string(r)
}
