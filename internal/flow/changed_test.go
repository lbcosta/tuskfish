package flow

import (
	"slices"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/screen"
)

func TestTheFilesThatAStepChanged(t *testing.T) {
	got := changedFiles(
		[]string{"M\tapp.go", "A\tdelete_test.go", "D\told.go", "A\ticon.png", "A\tspecs/001-x/red/a.log", "A\t\"specs/001-x/red/\\033.log\""},
		[]string{"12\t3\tapp.go", "120\t0\tdelete_test.go", "0\t40\told.go", "-\t-\ticon.png", "9\t0\tspecs/001-x/red/a.log", "1\t0\t\"specs/001-x/red/\\033.log\""},
		"specs/001-x/", screen.Style{})
	want := `  changed  app.go          +12 -3
  new      delete_test.go  +120
  deleted  old.go          -40
  new      icon.png        binary
  and 2 file(s) of tuskfish's records in specs/001-x/
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestThePauseListsTheFiles(t *testing.T) {
	b := approved(t)
	b.Step = true
	b.answers(slices.Repeat([]string{"yes"}, 12)...)
	must(t, b.Run(t.Context()))
	out := b.out.String()
	_, after, _ := strings.Cut(out, "=== The acceptance tests are ready")
	screen, _, _ := strings.Cut(after, "Next: ")
	if !strings.Contains(screen, "Files changed:\n  ") || !strings.Contains(screen, ".go  +") || !strings.Contains(screen, "git show ") {
		t.Errorf("the tests must list their files:\n%s", screen)
	}
	_, after, _ = strings.Cut(out, "✓ Ready in ")
	if screen, _, _ = strings.Cut(after, "Next   "); !strings.Contains(screen, "    changed  app.go  +") {
		t.Errorf("the task must list its files:\n%s", screen)
	}
}
