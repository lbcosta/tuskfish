package ask

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAnswers(t *testing.T) {
	a := New(strings.NewReader("\n  hi \none\ntwo\n\n7\n2\nYES\n"), io.Discard)
	if s, err := a.Text("?"); s != "hi" || err != nil {
		t.Errorf("Text = %q, %v", s, err)
	}
	if s, err := a.Paragraph("?"); s != "one\ntwo" || err != nil {
		t.Errorf("Paragraph = %q, %v", s, err)
	}
	if i, err := a.Choice("?", "a", "b"); i != 1 || err != nil {
		t.Errorf("Choice = %d, %v", i, err)
	}
	if ok, err := a.Yes("?"); !ok || err != nil {
		t.Errorf("Yes = %v, %v", ok, err)
	}
	if ok, err := a.Yes("?"); ok || !errors.Is(err, ErrClosed) {
		t.Errorf("closed input gave %v, %v", ok, err)
	}
}

func TestDefaults(t *testing.T) {
	type question func(*Terminal, string) (bool, error)
	for _, c := range []struct {
		name  string
		ask   question
		input string
		want  bool
	}{
		{"Enter approves", (*Terminal).Yes, "\n", true},
		{"no is no", (*Terminal).Yes, "n\n", false},
		{"another word asks again", (*Terminal).Yes, "maybe\nno\n", false},
		{"Enter does not ignore a warning", (*Terminal).Sure, "\n", false},
		{"yes ignores it", (*Terminal).Sure, "y\n", true},
		{"without a default, Enter asks again", (*Terminal).YesOrNo, "\nyes\n", true},
	} {
		var out strings.Builder
		if got, err := c.ask(New(strings.NewReader(c.input), &out), "Go on?"); got != c.want || err != nil {
			t.Errorf("%s: %v, %v\n%s", c.name, got, err, out.String())
		}
	}
	for _, ask := range []question{(*Terminal).Yes, (*Terminal).Sure, (*Terminal).YesOrNo} {
		if ok, err := ask(New(strings.NewReader(""), io.Discard), "?"); ok || !errors.Is(err, ErrClosed) {
			t.Errorf("a closed input gave %v, %v", ok, err)
		}
	}
}

func TestAFileIsNotInteractive(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "in"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close() //nolint:errcheck // nothing was written
	if New(file, io.Discard).Interactive() || !New(strings.NewReader(""), io.Discard).Interactive() {
		t.Error("only a file that is not a terminal has nobody to answer")
	}
}
