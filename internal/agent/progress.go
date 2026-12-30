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
	"github.com/lbcosta/tuskfish/internal/screen"
)

// quiet is how long an agent may say nothing before the watcher says that it
// is still there.
const quiet = 30 * time.Second

// While it is quiet, the time of that notice goes on in a terminal.
const tick = time.Second

// The last thought of the agent stays in the last lines of a terminal, up to
// this many.
const thoughtLines = 4

// act is one thing that the agent did or thought.
type act struct {
	text    string
	thought bool
	whole   bool // it names a file, which is never cut
	command bool // two with the same words are two actions
}

// watcher tells, one line for each action, what the agent is doing. It reads
// the session's output as it comes and never fails: it only informs. It is the
// only one that writes to the screen while a session runs.
type watcher struct {
	out     io.Writer
	style   func() screen.Style // asked every time: the terminal may be resized
	acts    func(line []byte) []act
	said    string // the last action told
	thought string // the last thought
	below   int    // lines of the terminal that the next writing replaces
	mind    int    // tokens of the reasoning in progress, when the agent counts them
	waiting bool   // the notice of a silence is at the bottom of the terminal
	start   time.Time
	done    chan struct{}
	gone    sync.WaitGroup

	mu   sync.Mutex
	last time.Time
	rest []byte // the line that is not complete yet
}

func watch(out io.Writer, acts func([]byte) []act) *watcher {
	return watchAs(out, func() screen.Style { return screen.Of(out) }, acts)
}

func watchAs(out io.Writer, style func() screen.Style, acts func([]byte) []act) *watcher {
	w := &watcher{out: out, style: style, acts: acts, start: time.Now(), last: time.Now(), done: make(chan struct{})}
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
		for _, a := range w.acts(line) {
			w.tell(a)
		}
	}
}

func (w *watcher) tell(a act) {
	if a.thought {
		w.think(a.text)
		return
	}
	// The program of the reviewers repeats what it is doing.
	if a.text == w.said && !a.command {
		return
	}
	w.said, w.mind, w.last, w.waiting = a.text, 0, time.Now(), false
	s := w.style()
	text := a.text
	if !a.whole {
		text = cut(text, s.Width-len(w.margin()))
	}
	w.erase()
	_, _ = fmt.Fprintf(w.out, "%s%s\n", strings.Replace(w.margin(), w.clock(), s.Dim(w.clock()), 1), text)
	if s.Terminal && w.thought != "" {
		w.draw(w.bubble(s))
	}
}

// think puts the new thought in the place of the one before. Outside a
// terminal nothing can be erased, so it is a line like the others.
func (w *watcher) think(thought string) {
	if thought == w.thought {
		return
	}
	w.thought, w.mind, w.last, w.waiting = thought, 0, time.Now(), false
	s := w.style()
	if !s.Terminal {
		_, _ = fmt.Fprintf(w.out, "%s%s\n", bubbleStart, thought)
		return
	}
	screen.Note(w.out, bubbleStart+thought) // whole, and once: the bubble is redrawn
	w.erase()
	w.draw(w.bubble(s))
}

const bubbleStart = "  ╰ thinking: "

func (w *watcher) bubble(s screen.Style) []string {
	return fit(bubbleStart+w.thought, "    ", s.Width)
}

func (w *watcher) clock() string {
	return fmt.Sprintf("%5s", time.Since(w.start).Round(time.Second))
}

// margin is what comes before the text of an action.
func (w *watcher) margin() string { return "  " + w.clock() + "   " }

// draw writes what a later line may erase, so it is not recorded.
func (w *watcher) draw(lines []string) {
	_, _ = fmt.Fprintf(screen.Passing(w.out), "%s\n", strings.Join(lines, "\n"))
	w.below = len(lines)
}

// erase takes away the lines at the bottom, moving the cursor up to them.
func (w *watcher) erase() {
	if w.below > 0 {
		_, _ = fmt.Fprintf(screen.Passing(w.out), "\x1b[%dA\r\x1b[J", w.below)
		w.below = 0
	}
}

// fit wraps a text in the lines of a terminal. Each line that it returns takes
// one line there: the count is what erase relies on.
func fit(text, indent string, width int) []string {
	var lines []string
	for line := range strings.SplitSeq(screen.Wrap(text, indent, width), "\n") {
		for screen.Columns(line) > width { // a word too long for any line
			head := prefix(line, width)
			lines, line = append(lines, head), indent+line[len(head):]
		}
		lines = append(lines, line)
	}
	if len(lines) > thoughtLines {
		lines = lines[:thoughtLines]
		lines[thoughtLines-1] = prefix(lines[thoughtLines-1], width-1) + "…"
	}
	return lines
}

// prefix is the start of a text that takes at most that many columns.
func prefix(text string, columns int) string {
	for i, r := range text {
		if columns -= screen.Columns(string(r)); columns < 0 {
			return text[:i]
		}
	}
	return text
}

// cut shortens an action between words. The first two stay, however long.
func cut(text string, room int) string {
	words := strings.Fields(text)
	if screen.Columns(text) <= room || len(words) < 3 {
		return text
	}
	out := words[0] + " " + words[1]
	for _, word := range words[2:] {
		if screen.Columns(out+" "+word)+1 > room {
			break
		}
		out += " " + word
	}
	return out + "…"
}

// beat shows that a long silence is thinking, not a hang.
func (w *watcher) beat(every time.Duration) {
	ticks := time.NewTicker(tick)
	defer ticks.Stop()
	for {
		select {
		case <-w.done:
			return
		case <-ticks.C:
			w.mu.Lock()
			switch {
			case time.Since(w.last) >= every:
				w.still()
			case w.waiting:
				w.redrawStill(w.style())
			}
			w.mu.Unlock()
		}
	}
}

// still says that the agent is there. In a terminal it takes the place of the
// thought, which comes back with the next action.
func (w *watcher) still() {
	w.last = time.Now()
	s := w.style()
	text := w.margin() + w.alive()
	if !s.Terminal {
		_, _ = fmt.Fprintln(w.out, text)
		return
	}
	w.erase()
	screen.Note(w.out, text) // for the record, once each time
	w.waiting = true
	w.redrawStill(s)
}

// redrawStill writes the notice again, with the time of now.
func (w *watcher) redrawStill(s screen.Style) {
	w.erase()
	lines := fit(w.margin()+w.alive(), strings.Repeat(" ", len(w.margin())), s.Width)
	lines[0] = strings.Replace(lines[0], w.clock(), s.Dim(w.clock()), 1)
	w.draw(lines)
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

// stop waits for the last line, so that nothing is written after the session,
// and takes the thought off the screen.
func (w *watcher) stop() {
	close(w.done)
	w.gone.Wait()
	w.mu.Lock()
	defer w.mu.Unlock()
	w.erase()
}

type claudeAct struct {
	Type    string `json:"type"`
	Message struct {
		Content []struct {
			Type string `json:"type"`
			Name string `json:"name"`
			// A summary of the reasoning, made by the API: see --thinking-display.
			Thinking string    `json:"thinking"`
			Input    toolInput `json:"input"`
		} `json:"content"`
	} `json:"message"`
}

// toolInput leaves the command of Bash out on purpose: the screen shows the
// description, and the record of the session keeps the command.
type toolInput struct {
	File        string `json:"file_path"`
	Pattern     string `json:"pattern"`
	Query       string `json:"query"`
	URL         string `json:"url"`
	Description string `json:"description"`
}

var verbs = map[string]string{
	"Read": "reads", "Write": "writes", "Edit": "edits", "Glob": "looks for files", "Grep": "searches for",
	"WebSearch": "searches the web for", "WebFetch": "opens", "StructuredOutput": "hands in the answer",
	"read_file": "reads", // Gemini
}

func claudeActs(line []byte) []act {
	var e claudeAct
	if json.Unmarshal(line, &e) != nil || e.Type != "assistant" {
		return nil
	}
	var acts []act
	for _, c := range e.Message.Content {
		if thought := plain(c.Thinking); thought != "" {
			acts = append(acts, act{text: thought, thought: true})
		}
		if c.Type != "tool_use" {
			continue
		}
		if c.Name == "Bash" {
			acts = append(acts, command(c.Input.Description))
			continue
		}
		i := c.Input
		a := action(c.Name, cmp.Or(i.File, i.Pattern, i.Query, i.URL))
		a.whole = i.File != ""
		acts = append(acts, a)
	}
	return acts
}

func command(description string) act {
	if d := plain(description); d != "" {
		return act{text: d, command: true}
	}
	return act{text: "runs a command", command: true}
}

func action(tool, what string) act {
	return act{text: plain(cmp.Or(verbs[tool], tool) + " " + strings.TrimPrefix(what, sandbox.Work+"/"))}
}

// plain makes one line of a text written by an agent, without the control
// characters that could change what the terminal shows.
func plain(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}
