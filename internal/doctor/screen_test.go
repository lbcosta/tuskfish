package doctor

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/screen"
)

func TestDoctorScreen(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("a very long instruction ", 6))
	var out bytes.Buffer
	if report(&out, []Line{
		{OK: true, Text: "the constitution exists"},
		result(help(errors.New("Claude's memory is on"), long+"\nhttps://github.com/someone/app/settings/access"), ""),
		{OK: true, Text: "Gemini login"},
		{Text: "AGENTS.md is missing. Run: tuskfish init"},
	}) {
		t.Error("two checks failed")
	}
	got := out.String()
	want := "FAILED  Claude's memory is on\n        a very long instruction"
	if !strings.HasPrefix(got, want) || !strings.Contains(got, "\nFAILED  AGENTS.md is missing. Run: tuskfish init\n\nPASSED  the constitution exists\nPASSED  Gemini login\n") {
		t.Error("what failed comes first, with its instruction indented:\n" + got)
	}
	if !strings.HasSuffix(got, "\n\n2 things to fix, listed at the top.\n") {
		t.Error(got)
	}
	for line := range strings.Lines(got) {
		line = strings.TrimSuffix(line, "\n")
		if screen.Columns(line) > 90 && strings.Contains(strings.TrimSpace(line), " ") {
			t.Error("too long:", line)
		}
	}
	out.Reset()
	if !report(&out, []Line{{OK: true, Text: "Gemini login"}}) || out.String() != "PASSED  Gemini login\n\nReady.\n" {
		t.Error(out.String())
	}
}
