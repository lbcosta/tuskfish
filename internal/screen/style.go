package screen

import (
	"io"
	"os"
	"regexp"
	"strings"
	"syscall"
	"unsafe"
)

// widest is the most columns that tuskfish uses, and what it assumes when the
// terminal does not say how wide it is.
const widest = 90

// Style is how to write to one output.
type Style struct {
	Terminal, Color bool
	Width           int
}

// Of says how to write to w. Only the writer that Links returns for a terminal
// knows that it is one: anything else gets plain text.
func Of(w io.Writer) Style {
	if s, ok := w.(interface{ style() Style }); ok {
		return s.style()
	}
	return Style{Width: widest}
}

func (l linker) style() Style {
	return Style{Terminal: true, Color: os.Getenv("NO_COLOR") == "", Width: columnsOf(l.to)}
}

// columnsOf asks the terminal for its width, up to the widest.
func columnsOf(w io.Writer) int {
	f, ok := w.(*os.File)
	if !ok {
		return widest
	}
	var size struct{ rows, cols, x, y uint16 }
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), syscall.TIOCGWINSZ, uintptr(unsafe.Pointer(&size))) //nolint:gosec // the call only fills the struct
	if e != 0 || size.cols == 0 {
		return widest
	}
	return min(int(size.cols), widest)
}

func (s Style) paint(code, text string) string {
	if !s.Color {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

// Bold is for titles.
func (s Style) Bold(text string) string { return s.paint("1", text) }

// Dim is for times.
func (s Style) Dim(text string) string { return s.paint("2", text) }

// Red is for what failed or went out.
func (s Style) Red(text string) string { return s.paint("31", text) }

// Green is for what is ready or came in.
func (s Style) Green(text string) string { return s.paint("32", text) }

// Yellow is only for what waits for the maintainer.
func (s Style) Yellow(text string) string { return s.paint("33", text) }

// Columns is how many columns of a terminal a plain text takes. Ideograms and
// emoji take two.
func Columns(text string) int {
	n := 0
	for _, r := range text {
		n++
		if wide(r) {
			n++
		}
	}
	return n
}

// Beside puts value after label, or alone on the next line when the two do not
// fit: a path or an address cut in two does not open.
func Beside(label, value string, width int) string {
	if Columns(label)+Columns(value) <= width {
		return label + value
	}
	return strings.TrimRight(label, " ") + "\n    " + value
}

var doubles = [][2]rune{{0x1100, 0x115F}, {0x2E80, 0xA4CF}, {0xAC00, 0xD7A3}, {0xF900, 0xFAFF}, {0xFF00, 0xFF60}, {0x1F300, 0x1FAFF}, {0x20000, 0x3FFFD}}

func wide(r rune) bool {
	for _, d := range doubles {
		if r >= d[0] && r <= d[1] {
			return true
		}
	}
	return false
}

var spaced = regexp.MustCompile(` *[^ ]+`)

// Wrap breaks one line of text between words. The lines after the first begin
// with indent. A word wider than a line stays whole, alone in its line.
func Wrap(text, indent string, width int) string {
	var b strings.Builder
	at := 0
	for _, word := range spaced.FindAllString(text, -1) {
		if at > 0 && at+Columns(word) > width {
			b.WriteByte('\n')
			word, at = indent+strings.TrimLeft(word, " "), 0
		}
		b.WriteString(word)
		at += Columns(word)
	}
	return b.String()
}

var levels = strings.NewReplacer("Recommended", "\x00R", "recommended", "\x00r", "Optional", "\x00O", "optional", "\x00o")

// Level paints the level words of a note: what waits for a decision in yellow,
// and what can stay as it is in grey.
func (s Style) Level(text string) string {
	if !s.Color {
		return text
	}
	return strings.NewReplacer(
		"\x00R", s.Yellow("Recommended"), "\x00r", s.Yellow("recommended"),
		"\x00O", s.Dim("Optional"), "\x00o", s.Dim("optional"),
	).Replace(levels.Replace(text))
}
