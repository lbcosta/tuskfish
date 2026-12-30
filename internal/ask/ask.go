// Package ask reads the maintainer's answers from the terminal.
package ask

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
)

// Terminal asks questions on Out and reads answers from In.
type Terminal struct {
	Out  io.Writer
	in   *bufio.Reader
	file *os.File // the input, when it is a file
	// Heard, when set, receives each answer as it was typed.
	Heard func(answer string)
	// Done, when it closes, makes an open list give the terminal back.
	Done <-chan struct{}
}

// New returns a Terminal.
func New(in io.Reader, out io.Writer) *Terminal {
	file, _ := in.(*os.File)
	return &Terminal{Out: out, in: bufio.NewReader(in), file: file}
}

// Interactive says whether someone can answer. A pipe or a file is not a
// terminal; an input that is not a file is taken as one.
func (t *Terminal) Interactive() bool {
	if t.file == nil {
		return true
	}
	var s syscall.Termios
	return termios(t.file.Fd(), syscall.TCGETS, &s) == nil
}

// ErrClosed means the input ended before an answer.
var ErrClosed = errors.New("the input ended before the answer")

func (t *Terminal) line() (string, error) {
	s, err := t.in.ReadString('\n')
	if err != nil && s == "" {
		return "", ErrClosed
	}
	s = strings.TrimSpace(s)
	if t.Heard != nil {
		t.Heard(s)
	}
	return s, nil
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
	t.forget()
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

// Yes asks for a yes or a no. Enter alone means yes.
func (t *Terminal) Yes(question string) (bool, error) { return t.confirm(question, "[Y/n]", "y") }

// Sure is Yes where Enter alone must mean no: the yes ignores a warning, gives
// a permission or deletes something.
func (t *Terminal) Sure(question string) (bool, error) { return t.confirm(question, "[y/N]", "n") }

// YesOrNo has no default: the answer has to be typed.
func (t *Terminal) YesOrNo(question string) (bool, error) { return t.confirm(question, "[y/n]", "") }

func (t *Terminal) confirm(question, options, enter string) (bool, error) {
	t.forget()
	for {
		_, _ = fmt.Fprintf(t.Out, "%s %s ", question, options)
		s, err := t.line()
		if err != nil {
			return false, err
		}
		if s == "" {
			s = enter
		}
		switch strings.ToLower(s) {
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		}
		_, _ = fmt.Fprintln(t.Out, "Answer y or n.")
	}
}

// forget drops what was typed before the question appeared: an Enter pressed
// while an agent worked must not approve what comes next. It does nothing when
// the input is not a terminal.
func (t *Terminal) forget() {
	if t.file == nil {
		return
	}
	const flush, input = 0x540B, 0 // TCFLSH and TCIFLUSH of Linux
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, t.file.Fd(), flush, input); e == 0 {
		_, _ = t.in.Discard(t.in.Buffered())
	}
}
