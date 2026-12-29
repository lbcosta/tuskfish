package screen

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestAddressesBecomeLinks(t *testing.T) {
	var out bytes.Buffer
	text := "See: file:///home/a/ação/red\nTried: file:///n.md. No link: /etc/x\n"
	n, err := linker{&out}.Write([]byte(text))
	if err != nil || n != len(text) {
		t.Fatal(n, err)
	}
	want := "See: \x1b]8;;file:///home/a/a%C3%A7%C3%A3o/red\x1b\\file:///home/a/ação/red\x1b]8;;\x1b\\\n" +
		"Tried: \x1b]8;;file:///n.md\x1b\\file:///n.md\x1b]8;;\x1b\\. No link: /etc/x\n"
	if out.String() != want {
		t.Errorf("got  %q\nwant %q", out.String(), want)
	}
}

func TestAFileGetsNoMarks(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if Links(f) != f {
		t.Error("a redirected output must stay plain")
	}
}
