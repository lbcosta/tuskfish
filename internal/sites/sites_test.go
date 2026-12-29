package sites

import (
	"slices"
	"testing"
)

func TestList(t *testing.T) {
	text := "# Sites\n\nOne per line.\n"
	text = Add(text, "go.dev", "the language's\nown docs")
	text = Add(text, "docs.python.org", "x")
	if text != "# Sites\n\nOne per line.\n\n- go.dev: the language's own docs\n- docs.python.org: x\n" {
		t.Errorf("%q", text)
	}
	got, err := Parse(text + "- pkg.go.dev\n")
	if err != nil || !slices.Equal(got, []string{"docs.python.org", "go.dev", "pkg.go.dev"}) {
		t.Error(got, err)
	}
}

func TestBadHostsAreRefused(t *testing.T) {
	for _, bad := range []string{"*.dev", ".go.dev", "https://go.dev", "go.dev/doc", "go.dev:443", "10.0.0.1", "localhost", "GO.dev", "go.dev other.dev"} {
		if Valid(bad) {
			t.Error("accepted", bad)
		}
		if got, err := Parse("- " + bad + ": x\n"); err == nil {
			t.Error("parsed", bad, got)
		}
	}
}

func TestLinked(t *testing.T) {
	got := Linked("See [x](https://go.dev/ref/spec), <http://Example.com>, https://a.b.c. and `https://user@evil.com/x`.")
	if !slices.Equal(got, []string{"a.b.c", "example.com", "go.dev", "user@evil.com"}) {
		t.Error(got)
	}
}
