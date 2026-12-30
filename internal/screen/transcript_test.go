package screen

import (
	"bytes"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"
)

var at = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }

func TestTheTranscriptHasEachLineOnce(t *testing.T) {
	var shown, kept bytes.Buffer
	w := Record(&shown, &kept, at)
	written := "\x1b[32mpassed\x1b[0m\n\nsee \x1b]8;;file:///a\x1b\\file:///a\x1b]8;;\x1b\\\nGo "
	for _, part := range []string{written[:3], written[3:], "on? [Y/n] "} {
		if n, err := w.Write([]byte(part)); n != len(part) || err != nil {
			t.Fatalf("Write = %d, %v", n, err)
		}
	}
	Flush(w)
	if shown.String() != written+"on? [Y/n] " {
		t.Errorf("the screen must get the text as it is: %q", shown.String())
	}
	const stamp = "2026-01-02T03:04:05Z "
	want := stamp + "passed\n" + stamp + "\n" + stamp + "see file:///a\n" + stamp + "Go on? [Y/n] \n"
	if kept.String() != want {
		t.Errorf("got %q\nwant %q", kept.String(), want)
	}
	if strings.ContainsRune(kept.String(), '\x1b') {
		t.Error("terminal marks in the file")
	}
	if !regexp.MustCompile(`^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(Z|[+-]\d\d:\d\d) .*\n)+$`).MatchString(kept.String()) {
		t.Errorf("every line begins with its time: %q", kept.String())
	}
}

func TestOnlyWhatIsKeptReachesTheFile(t *testing.T) {
	var shown, kept bytes.Buffer
	w := Record(&shown, &kept, at)
	_, _ = Passing(w).Write([]byte("drawn and erased\n"))
	Note(w, "kept and not shown")
	if shown.String() != "drawn and erased\n" || kept.String() != "2026-01-02T03:04:05Z kept and not shown\n" {
		t.Errorf("%q %q", shown.String(), kept.String())
	}
	Note(&shown, "nothing to keep")
	if Passing(&shown) != &shown {
		t.Error("a writer that records nothing is used as it is")
	}
}

func TestARecordingKeepsTheStyle(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	if s := Of(Record(linker{&bytes.Buffer{}}, &bytes.Buffer{}, at)); !s.Terminal || !s.Color {
		t.Errorf("%+v", s)
	}
}

type full struct{}

func (full) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestAFileThatStopsTakingLines(t *testing.T) {
	var shown bytes.Buffer
	w := Record(&shown, full{}, at)
	for range 2 {
		if _, err := w.Write([]byte("line\n")); err != nil {
			t.Fatal(err)
		}
	}
	if got := shown.String(); got != "line\nWARNING: the screen is not being recorded: disk full\nline\n" {
		t.Errorf("one warning, and the screen goes on: %q", got)
	}
}
