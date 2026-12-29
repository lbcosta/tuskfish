// Package screen adapts what tuskfish writes to the terminal that shows it.
package screen

import (
	"io"
	"net/url"
	"os"
	"regexp"
	"strings"
)

// Links returns f, or a writer that turns each file:// address into a link to
// click when f is a terminal. A terminal that does not know links ignores the
// marks, and the address stays readable.
func Links(f *os.File) io.Writer {
	info, err := f.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 || os.Getenv("TERM") == "dumb" {
		return f
	}
	return linker{f}
}

type linker struct{ to io.Writer }

var address = regexp.MustCompile(`file://[^\s\x00-\x1f\x7f]*[^\s\x00-\x1f\x7f.,;:)]`)

func (l linker) Write(p []byte) (int, error) {
	if _, err := io.WriteString(l.to, address.ReplaceAllStringFunc(string(p), link)); err != nil {
		return 0, err
	}
	return len(p), nil // what the caller handed over, not what was added
}

// link uses OSC 8, the escape sequence that terminals share for links.
func link(text string) string {
	to := url.URL{Scheme: "file", Path: strings.TrimPrefix(text, "file://")}
	return "\x1b]8;;" + to.String() + "\x1b\\" + text + "\x1b]8;;\x1b\\"
}
