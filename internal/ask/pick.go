package ask

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unicode"
	"unsafe"

	"github.com/lbcosta/tuskfish/internal/screen"
)

// Item is one line of a list to pick from, and where it comes from.
type Item struct{ Text, Detail string }

// ErrInterrupted means that the command ended while the list was open.
var ErrInterrupted = errors.New("interrupted before the answer")

// Pick lets the maintainer mark items, none of them marked at first. It
// returns the positions of the marked ones. decided is false when they left
// without deciding.
//
// On a terminal the arrows move, Space marks, Enter confirms, and Esc or q
// leaves. Elsewhere the numbers are typed.
func (t *Terminal) Pick(question string, items []Item) (picked []int, decided bool, err error) {
	t.forget()
	if t.file != nil {
		if restore, err := unbuffered(t.file.Fd()); err == nil {
			defer restore()
			return t.pickByKeys(question, items)
		}
	}
	return t.pickByNumbers(question, items)
}

// unbuffered makes the terminal hand over each key as it is pressed, without
// showing it. Ctrl+C still interrupts.
func unbuffered(fd uintptr) (restore func(), err error) {
	var before syscall.Termios
	if err := termios(fd, syscall.TCGETS, &before); err != nil {
		return nil, err
	}
	raw := before
	raw.Lflag &^= syscall.ICANON | syscall.ECHO
	raw.Cc[syscall.VMIN], raw.Cc[syscall.VTIME] = 1, 0
	if err := termios(fd, syscall.TCSETS, &raw); err != nil {
		return nil, err
	}
	return func() { _ = termios(fd, syscall.TCSETS, &before) }, nil
}

func termios(fd, request uintptr, s *syscall.Termios) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, request, uintptr(unsafe.Pointer(s))); e != 0 { //nolint:gosec // the call only reads or fills the struct
		return e
	}
	return nil
}

// list is what is on the screen while the maintainer chooses.
type list struct {
	question string
	items    []Item
	cursor   int
	marked   []bool
	drawn    int // lines on the screen
}

type key int

const (
	other key = iota
	up
	down
	mark
	confirm
	leave
)

func (t *Terminal) pickByKeys(question string, items []Item) ([]int, bool, error) {
	l := &list{question: question, items: items, marked: make([]bool, len(items))}
	for {
		if err := t.draw(l); err != nil {
			return nil, false, err
		}
		keys, err := t.keys()
		if err != nil {
			return nil, false, err
		}
		for _, k := range keys {
			switch k {
			case confirm:
				return l.picked(), true, t.close(l, true)
			case leave:
				return nil, false, t.close(l, false)
			default:
				l.press(k)
			}
		}
	}
}

func (l *list) press(k key) {
	switch {
	case k == up && l.cursor > 0:
		l.cursor--
	case k == down && l.cursor < len(l.items)-1:
		l.cursor++
	case k == mark && len(l.items) > 0:
		l.marked[l.cursor] = !l.marked[l.cursor]
	}
}

func (l *list) picked() []int {
	var out []int
	for i, m := range l.marked {
		if m {
			out = append(out, i)
		}
	}
	return out
}

// block is one item as it shows, with its source under it.
func (l *list) block(i int, cursor string, style screen.Style) string {
	box := "[ ]"
	if l.marked[i] {
		box = "[x]"
	}
	const indent = "      "
	text := screen.Wrap(cursor+box+" "+plain(l.items[i].Text), indent, style.Width)
	// The colour goes on after the wrap, which counts what is seen.
	return text + "\n" + style.Level(screen.Wrap(indent+plain(l.items[i].Detail), indent, style.Width)) + "\n"
}

// plain keeps what an agent wrote from moving the cursor or adding lines.
func plain(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
}

// view is the question and the items around the cursor that fit in the rows of
// the terminal: a line that scrolled away cannot be drawn again.
func (l *list) view(style screen.Style, rows int) string {
	width := style.Width
	blocks := make([]string, len(l.items))
	for i := range l.items {
		cursor := "  "
		if i == l.cursor {
			cursor = "> "
		}
		blocks[i] = l.block(i, cursor, style)
	}
	head := screen.Wrap(l.question, "", width) + "\n\n"
	room := rows - strings.Count(head, "\n") - 2 // a line to say what is hidden, one for the cursor
	first, last := window(blocks, l.cursor, room)
	text := head + strings.Join(blocks[first:last], "")
	if hidden := len(blocks) - (last - first); hidden > 0 {
		text += fmt.Sprintf("  %d more, above or below\n", hidden)
	}
	return text
}

// window picks the blocks to show, the one of the cursor among them.
func window(blocks []string, cursor, room int) (first, last int) {
	lines := func(a, b int) int { return strings.Count(strings.Join(blocks[a:b], ""), "\n") }
	for first < cursor && lines(first, cursor+1) > room {
		first++
	}
	last = min(cursor+1, len(blocks))
	for last < len(blocks) && lines(first, last+1) <= room {
		last++
	}
	return first, last
}

func (t *Terminal) draw(l *list) error {
	text := l.view(screen.Of(t.Out), t.rows())
	err := t.redraw(l, text)
	l.drawn = strings.Count(text, "\n")
	return err
}

// redraw puts text where the list was. It is not kept in the transcript.
func (t *Terminal) redraw(l *list, text string) error {
	if l.drawn > 0 {
		text = fmt.Sprintf("\x1b[%dA\x1b[J", l.drawn) + text
	}
	_, err := io.WriteString(screen.Passing(t.Out), text)
	return err
}

// close erases the list and keeps in its place what was decided.
func (t *Terminal) close(l *list, decided bool) error {
	if err := t.redraw(l, ""); err != nil {
		return err
	}
	style := screen.Of(t.Out)
	width := style.Width
	var b strings.Builder
	b.WriteString(screen.Wrap(l.question, "", width) + "\n\n")
	for i := range l.items {
		b.WriteString(l.block(i, "  ", style))
	}
	if !decided {
		b.WriteString("\nLeft without deciding.\n")
	}
	_, err := io.WriteString(t.Out, b.String())
	t.heard(l.picked(), decided)
	return err
}

func (t *Terminal) heard(picked []int, decided bool) {
	if t.Heard == nil {
		return
	}
	if !decided {
		t.Heard("left without deciding")
		return
	}
	numbers := []string{}
	for _, i := range picked {
		numbers = append(numbers, strconv.Itoa(i+1))
	}
	t.Heard("marked: " + strings.Join(numbers, " "))
}

// rows is the height of the terminal, or a large number when it does not say.
func (t *Terminal) rows() int {
	var size struct{ rows, cols, x, y uint16 }
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, t.file.Fd(), syscall.TIOCGWINSZ, uintptr(unsafe.Pointer(&size))) //nolint:gosec // the call only fills the struct
	if e != 0 || size.rows == 0 {
		return 1 << 16
	}
	return int(size.rows)
}

// ready waits up to that long for something to read.
func (t *Terminal) ready(microseconds int64) (bool, error) {
	fd := int(t.file.Fd())
	var set syscall.FdSet
	if fd >= len(set.Bits)*64 {
		return false, errors.New("too many open files to read the keys")
	}
	set.Bits[fd/64] |= 1 << (fd % 64)
	wait := syscall.Timeval{Usec: microseconds}
	n, err := syscall.Select(fd+1, &set, nil, nil, &wait)
	if errors.Is(err, syscall.EINTR) {
		return false, nil
	}
	return n > 0, err
}

// keys waits for what is typed next, and gives up when the command ends.
func (t *Terminal) keys() ([]key, error) {
	for {
		select {
		case <-t.Done:
			return nil, ErrInterrupted
		default:
		}
		ok, err := t.ready(100_000)
		if err != nil {
			return nil, err
		}
		if ok {
			return t.typed()
		}
	}
}

func (t *Terminal) typed() ([]key, error) {
	buf := make([]byte, 64)
	n, err := syscall.Read(int(t.file.Fd()), buf)
	if err != nil || n == 0 {
		return nil, ErrClosed
	}
	text := string(buf[:n])
	// An arrow may arrive cut in two. An Esc with nothing after it is Esc.
	for slices.Contains([]string{"\x1b", "\x1b[", "\x1bO"}, text[max(0, len(text)-2):]) || strings.HasSuffix(text, "\x1b") {
		if more, err := t.ready(50_000); err != nil || !more {
			break
		}
		n, err := syscall.Read(int(t.file.Fd()), buf)
		if err != nil || n == 0 {
			break
		}
		text += string(buf[:n])
	}
	return parse(text), nil
}

var sequences = []struct {
	text string
	key  key
}{
	{"\x1b[A", up}, {"\x1bOA", up}, {"\x1b[B", down}, {"\x1bOB", down}, {"\x1b[", other}, {"\x1bO", other},
	{"k", up}, {"j", down}, {" ", mark}, {"\r", confirm}, {"\n", confirm}, {"q", leave}, {"\x04", leave}, {"\x1b", leave},
}

func parse(text string) []key {
	var out []key
	for text != "" {
		i := slices.IndexFunc(sequences, func(s struct {
			text string
			key  key
		}) bool {
			return strings.HasPrefix(text, s.text)
		})
		if i < 0 {
			text = text[1:]
			continue
		}
		s := sequences[i]
		text = text[len(s.text):]
		if s.key == other && text != "" {
			text = text[1:] // the letter that ends an unknown sequence
		}
		out = append(out, s.key)
	}
	return out
}

// pickByNumbers is for an input that is not a terminal.
func (t *Terminal) pickByNumbers(question string, items []Item) ([]int, bool, error) {
	_, _ = fmt.Fprintf(t.Out, "%s\n", question)
	for i, item := range items {
		_, _ = fmt.Fprintf(t.Out, "  %d. %s\n     %s\n", i+1, plain(item.Text), plain(item.Detail))
	}
	for {
		_, _ = fmt.Fprint(t.Out, "Type the numbers to mark, separated by spaces. Enter alone marks none.\n> ")
		s, err := t.line()
		if err != nil {
			return nil, false, err
		}
		if picked, ok := numbers(s, len(items)); ok {
			return picked, true, nil
		}
		_, _ = fmt.Fprintln(t.Out, "Answer with the numbers in the list.")
	}
}

// numbers reads positions from 1 to the last one.
func numbers(s string, last int) ([]int, bool) {
	var out []int
	for _, word := range strings.Fields(s) {
		n, err := strconv.Atoi(word)
		if err != nil || n < 1 || n > last {
			return nil, false
		}
		out = append(out, n-1)
	}
	slices.Sort(out)
	return slices.Compact(out), true
}
