package flow

import (
	"slices"
	"testing"

	"github.com/lbcosta/tuskfish/internal/workspace"
)

func TestABrokenRuleIsNeverOptional(t *testing.T) {
	dir := t.TempDir()
	must(t, workspace.Write(dir, "constitution.md", "# Rules\n\nEvery new behavior\ncomes with a test.\n"))
	r := sorted(dir, []note{
		{Text: "No test.", Level: "optional", IfLeftAsIs: "Nothing.", Rule: "Every new behavior comes with a test."},
		{Text: "Invented.", Level: "optional", IfLeftAsIs: "Nothing.", Rule: "Every name is short."},
		{Text: "Wording.", Level: "optional", IfLeftAsIs: "Nothing."},
	})
	if want := []string{`No test. If left as is: Nothing. The project's rule: "Every new behavior comes with a test."`}; !slices.Equal(r.Recommended, want) {
		t.Errorf("recommended: %q", r.Recommended)
	}
	if len(r.Optional) != 2 {
		t.Errorf("optional: %q", r.Optional)
	}
}
