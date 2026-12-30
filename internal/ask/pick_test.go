package ask

import (
	"errors"
	"github.com/lbcosta/tuskfish/internal/screen"
	"io"
	"slices"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

var twoNotes = []Item{{Text: "Test a failed save", Detail: "Code Reviewer, recommended"}, {Text: "Shorter name", Detail: "Standards Reviewer"}}

// keys types on the keyboard once, when the list first appears, and then does
// what the case asks on the next writes.
type keys struct {
	keyboard io.Writer
	text     string
	writes   int
	shown    strings.Builder
	then     func(write int) error
}

func (k *keys) Write(p []byte) (int, error) {
	k.writes++
	k.shown.Write(p)
	if k.writes == 1 {
		if _, err := io.WriteString(k.keyboard, k.text); err != nil {
			return 0, err
		}
	}
	if k.then != nil {
		if err := k.then(k.writes); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// typed runs Pick on a terminal where someone types text.
func typed(t *testing.T, text string) (picked []int, decided bool, shown string) {
	t.Helper()
	keyboard, input := terminal(t)
	k := &keys{keyboard: keyboard, text: text}
	picked, decided, err := New(input, k).Pick("Notes.", twoNotes)
	if err != nil {
		t.Fatal(err)
	}
	return picked, decided, k.shown.String()
}

func TestPick(t *testing.T) {
	picked, decided, shown := typed(t, "\x1b[B \r") // down, space, Enter
	if !decided || !slices.Equal(picked, []int{1}) {
		t.Errorf("picked %v, decided %v", picked, decided)
	}
	for _, want := range []string{"Notes.", "> [ ] Test a failed save", "      Code Reviewer, recommended", "[x] Shorter name"} {
		if !strings.Contains(shown, want) {
			t.Errorf("the screen lacks %q:\n%q", want, shown)
		}
	}
	// Up from the second goes back to the first, and space twice unmarks.
	if picked, _, _ := typed(t, "\x1b[B\x1b[A  \x1b[B\x1b[A \r"); !slices.Equal(picked, []int{0}) {
		t.Errorf("picked %v", picked)
	}
}

func TestPickStartsEmpty(t *testing.T) {
	picked, decided, shown := typed(t, "\r")
	if !decided || len(picked) != 0 || strings.Contains(shown, "[x]") {
		t.Errorf("picked %v, decided %v:\n%q", picked, decided, shown)
	}
}

func TestPickEscDecidesNothing(t *testing.T) {
	for _, key := range []string{" \x1b", " q"} {
		if picked, decided, _ := typed(t, key); decided || len(picked) != 0 {
			t.Errorf("%q: picked %v, decided %v", key, picked, decided)
		}
	}
}

func TestPickWithoutATerminal(t *testing.T) {
	var out strings.Builder
	a := New(strings.NewReader("9\ntwo\n2 1 2\n\n"), &out)
	picked, decided, err := a.Pick("Notes.", twoNotes)
	if err != nil || !decided || !slices.Equal(picked, []int{0, 1}) {
		t.Errorf("picked %v, %v, %v", picked, decided, err)
	}
	if strings.Count(out.String(), "Answer with the numbers") != 2 {
		t.Error("a number that does not exist must ask again:\n" + out.String())
	}
	if picked, decided, err = a.Pick("Notes.", twoNotes); err != nil || !decided || len(picked) != 0 {
		t.Errorf("Enter: picked %v, %v, %v", picked, decided, err)
	}
	if _, decided, err = a.Pick("Notes.", twoNotes); decided || !errors.Is(err, ErrClosed) {
		t.Errorf("a closed input gave %v, %v", decided, err)
	}
}

func settingsOf(t *testing.T, fd uintptr) syscall.Termios {
	t.Helper()
	var s syscall.Termios
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TCGETS, uintptr(unsafe.Pointer(&s))); e != 0 {
		t.Fatal(e)
	}
	return s
}

func TestPickRestoresTheTerminal(t *testing.T) {
	broken := errors.New("the screen broke")
	stopped := make(chan struct{})
	for _, c := range []struct {
		name, text string
		then       func(int) error
		want       error
	}{
		{"after Enter", "\r", nil, nil},
		{"after an error", " ", func(write int) error {
			if write > 1 {
				return broken
			}
			return nil
		}, broken},
		{"when the command is interrupted", "", func(int) error { close(stopped); return nil }, ErrInterrupted},
	} {
		keyboard, input := terminal(t)
		before := settingsOf(t, input.Fd())
		raw := false
		k := &keys{keyboard: keyboard, text: c.text}
		k.then = func(write int) error {
			if write == 1 {
				raw = settingsOf(t, input.Fd()).Lflag&(syscall.ICANON|syscall.ECHO) == 0
			}
			if c.then != nil {
				return c.then(write)
			}
			return nil
		}
		a := New(input, k)
		if errors.Is(c.want, ErrInterrupted) {
			a.Done = stopped
		}
		if _, _, err := a.Pick("Notes.", twoNotes); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
		if !raw {
			t.Errorf("%s: the keys were echoed", c.name)
		}
		if after := settingsOf(t, input.Fd()); after != before {
			t.Errorf("%s: the terminal stayed changed", c.name)
		}
	}
}

func TestPickShowsWhatFitsAndSaysWhatDoesNot(t *testing.T) {
	l := &list{question: "Notes.", items: slices.Repeat(twoNotes, 4), marked: make([]bool, 8), cursor: 7}
	got := l.view(screen.Style{Width: 80}, 10)
	if strings.Count(got, "\n") >= 10 || !strings.Contains(got, "> [ ] Shorter name") || !strings.Contains(got, "5 more, above or below") {
		t.Errorf("%q", got)
	}
}
