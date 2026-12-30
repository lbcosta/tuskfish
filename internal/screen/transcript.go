package screen

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"
)

// recorder shows what it is given and keeps it in a file, line by line, each
// with its time and without the marks that only a terminal understands.
type recorder struct {
	out, file io.Writer
	now       func() time.Time

	mu     sync.Mutex
	rest   []byte // the line that is not complete yet
	broken bool   // the file stopped taking lines, and that was said
}

// Record returns a writer that shows on out and keeps in file.
func Record(out, file io.Writer, now func() time.Time) io.Writer {
	return &recorder{out: out, file: file, now: now}
}

func (r *recorder) style() Style { return Of(r.out) }

func (r *recorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n, err := r.out.Write(p); err != nil {
		return n, err
	}
	r.rest = append(r.rest, p...)
	for {
		line, rest, found := bytes.Cut(r.rest, []byte("\n"))
		if !found {
			return len(p), nil
		}
		r.rest = rest
		r.keep(string(line))
	}
}

var marks = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]|\x1b\\][^\x07\x1b]*(\x07|\x1b\\\\)|\x1b|\r")

// keep writes one line to the file. A file that fails is said once: the
// command goes on.
func (r *recorder) keep(line string) {
	if r.broken {
		return
	}
	if _, err := fmt.Fprintf(r.file, "%s %s\n", r.now().Format(time.RFC3339), marks.ReplaceAllString(line, "")); err != nil {
		r.broken = true
		_, _ = fmt.Fprintf(r.out, "WARNING: the screen is not being recorded: %v\n", err)
	}
}

// flush keeps the line that is not complete. The mark that only asks for an
// answer says nothing by itself.
func (r *recorder) flush() {
	if line := string(r.rest); strings.TrimSpace(line) != "" && strings.TrimSpace(line) != ">" {
		r.keep(line)
	}
	r.rest = nil
}

// Passing is where to write what is drawn and then erased: it is shown, and
// not recorded.
func Passing(w io.Writer) io.Writer {
	if r, ok := w.(*recorder); ok {
		return r.out
	}
	return w
}

// Note keeps a line that is not shown here, such as what the maintainer typed.
func Note(w io.Writer, line string) {
	r, ok := w.(*recorder)
	if !ok {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.flush()
	for part := range strings.SplitSeq(line, "\n") {
		r.keep(part)
	}
}

// Flush keeps the line that is not complete yet.
func Flush(w io.Writer) {
	if r, ok := w.(*recorder); ok {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.flush()
	}
}
