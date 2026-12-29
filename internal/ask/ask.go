// Package ask reads the maintainer's answers from the terminal.
package ask

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Terminal asks questions on Out and reads answers from In.
type Terminal struct {
	Out io.Writer
	in  *bufio.Reader
}

// New returns a Terminal.
func New(in io.Reader, out io.Writer) *Terminal { return &Terminal{Out: out, in: bufio.NewReader(in)} }

// ErrClosed means the input ended before an answer.
var ErrClosed = errors.New("the input ended before the answer")

func (t *Terminal) line() (string, error) {
	s, err := t.in.ReadString('\n')
	if err != nil && s == "" {
		return "", ErrClosed
	}
	return strings.TrimSpace(s), nil
}

// Text asks until it gets a non-empty answer.
func (t *Terminal) Text(question string) (string, error) {
	for {
		_, _ = fmt.Fprintf(t.Out, "%s\n> ", question)
		s, err := t.line()
		if err != nil || s != "" {
			return s, err
		}
		_, _ = fmt.Fprintln(t.Out, `Write something. If you do not know, answer "I don't know".`)
	}
}

// Paragraph accepts several lines and stops at an empty one.
func (t *Terminal) Paragraph(question string) (string, error) {
	first, err := t.Text(question + " (an empty line ends it)")
	if err != nil {
		return "", err
	}
	lines := []string{first}
	for {
		s, err := t.line()
		if errors.Is(err, ErrClosed) || s == "" {
			return strings.Join(lines, "\n"), nil
		}
		lines = append(lines, s)
	}
}

// Choice asks until the answer is one of the options and returns its index.
func (t *Terminal) Choice(question string, options ...string) (int, error) {
	for {
		_, _ = fmt.Fprintln(t.Out, question)
		for i, o := range options {
			_, _ = fmt.Fprintf(t.Out, "  %d. %s\n", i+1, o)
		}
		_, _ = fmt.Fprint(t.Out, "> ")
		s, err := t.line()
		if err != nil {
			return 0, err
		}
		for i, o := range options {
			if s == fmt.Sprint(i+1) || strings.EqualFold(s, o) {
				return i, nil
			}
		}
		_, _ = fmt.Fprintln(t.Out, "Answer with the number of one of the options.")
	}
}

// Yes asks a question that only "yes" confirms.
func (t *Terminal) Yes(question string) (bool, error) {
	i, err := t.Choice(question, "yes", "no")
	return i == 0 && err == nil, err
}
