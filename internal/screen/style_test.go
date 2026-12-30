package screen

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWrapKeepsWordsAndIndent(t *testing.T) {
	text := "  " + strings.TrimSpace(strings.Repeat("abcd ", 40))
	lines := strings.Split(Wrap(text, "    ", 90), "\n")
	var words []string
	for i, line := range lines {
		if Columns(line) > 90 || i > 0 && !strings.HasPrefix(line, "    abcd") {
			t.Errorf("line %d: %q", i, line)
		}
		words = append(words, strings.Fields(line)...)
	}
	if len(lines) < 3 || strings.Join(words, " ") != strings.TrimSpace(text) {
		t.Errorf("no word may be cut:\n%s", strings.Join(lines, "\n"))
	}
	long := strings.Repeat("x", 120)
	if got := Wrap("a "+long+" b", "  ", 90); got != "a\n  "+long+"\n  b" {
		t.Errorf("%q", got)
	}
}

func TestNoColorOutsideATerminal(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	for _, s := range []Style{Of(&bytes.Buffer{}), Of(Links(f))} {
		if s.Terminal || s.Color || s.Width != widest || s.Green("x") != "x" {
			t.Errorf("%+v", s)
		}
	}
}

func TestNoColorWhenAsked(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	if s := Of(linker{&bytes.Buffer{}}); !s.Terminal || !s.Color {
		t.Errorf("an empty NO_COLOR asks for nothing: %+v", s)
	}
	t.Setenv("NO_COLOR", "1")
	if s := Of(linker{&bytes.Buffer{}}); !s.Terminal || s.Color || s.Red("x") != "x" {
		t.Errorf("%+v", s)
	}
}

func TestColors(t *testing.T) {
	s := Style{Color: true}
	for got, want := range map[string]string{
		s.Bold("x"): "\x1b[1mx\x1b[0m", s.Dim("x"): "\x1b[2mx\x1b[0m", s.Red("x"): "\x1b[31mx\x1b[0m",
		s.Green("x"): "\x1b[32mx\x1b[0m", s.Yellow("x"): "\x1b[33mx\x1b[0m",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestLevelsHaveColors(t *testing.T) {
	on := Style{Color: true}
	for text, want := range map[string]string{
		"Recommended":             "\x1b[33mRecommended\x1b[0m",
		"Optional":                "\x1b[2mOptional\x1b[0m",
		"Code Reviewer, optional": "Code Reviewer, \x1b[2moptional\x1b[0m",
	} {
		if got := on.Level(text); got != want {
			t.Errorf("%q: %q", text, got)
		}
		if got := (Style{}).Level(text); got != text {
			t.Errorf("no color: %q", got)
		}
	}
}
