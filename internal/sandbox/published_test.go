package sandbox

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// fake puts in place of docker a script that writes down what it is asked and
// fails the commands that start with one of those in fail.
func fake(t *testing.T, fail ...string) (calls func() string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	script := "#!/bin/sh\necho \"$*\" >> " + log + "\ncase \"$*\" in\n"
	for _, f := range fail {
		script += "  \"" + f + "\"*) exit 1 ;;\n"
	}
	script += "esac\necho sha256:abc\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o700); err != nil { //nolint:gosec // the test runs it
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return func() string {
		b, err := os.ReadFile(log) //nolint:gosec // written by the script above
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
}

func publishedAs(t *testing.T, list string) {
	t.Helper()
	old := published
	published = list
	t.Cleanup(func() { published = old })
}

func TestAnImageThatDoesNotMatchIsBuilt(t *testing.T) {
	_, tag, err := image(Checks)
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		list        string
		take        bool
		fail        string
		pull, build bool
	}{
		"published":             {list: tag + " sha256:abc", take: true, pull: true},
		"of other files":        {list: "tuskfish-checks:000000000000 sha256:abc", take: true, build: true},
		"nothing published":     {take: true, build: true},
		"the digest is missing": {list: tag + " sha256:abc", take: true, fail: "pull", pull: true, build: true},
		"on this computer":      {list: tag + " sha256:abc", build: true},
	} {
		t.Run(name, func(t *testing.T) {
			publishedAs(t, c.list)
			fails := []string{"image inspect"}
			if c.fail != "" {
				fails = append(fails, c.fail)
			}
			calls := fake(t, fails...)
			got, err := Docker{Log: io.Discard, Published: c.take}.Image(t.Context(), Checks)
			if err != nil || got != tag {
				t.Fatal(got, err)
			}
			asked := calls()
			pulled := strings.Contains(asked, "pull --quiet ghcr.io/lbcosta/tuskfish-checks@sha256:abc\n")
			built := strings.Contains(asked, "build --quiet --tag "+tag+" -\n")
			if pulled != c.pull || built != c.build {
				t.Error(asked)
			}
		})
	}
}

func TestAPublishedImageIsNotOverwritten(t *testing.T) {
	_, tag, err := image(Semgrep)
	if err != nil {
		t.Fatal(err)
	}
	calls := fake(t)
	line, err := Docker{Log: io.Discard}.Publish(t.Context(), Semgrep)
	if err != nil || line != tag+" sha256:abc" || strings.Contains(calls(), "push") {
		t.Error(line, err, calls())
	}
}

func TestAnImageNotYetThereIsPushed(t *testing.T) {
	calls := fake(t, "manifest inspect")
	if _, err := (Docker{Log: io.Discard}).Publish(t.Context(), Semgrep); err != nil || !strings.Contains(calls(), "push --quiet ghcr.io/lbcosta/tuskfish-semgrep:") {
		t.Error(err, calls())
	}
}

func TestPublishedList(t *testing.T) {
	line := regexp.MustCompile(`^(#.*|tuskfish-[a-z]+:[0-9a-f]{12} sha256:[0-9a-f]{64})?$`)
	for _, l := range strings.Split(published, "\n") {
		if !line.MatchString(l) {
			t.Error("a line of published.txt is not an image:", l)
		}
	}
}
