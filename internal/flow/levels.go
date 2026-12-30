package flow

import (
	"fmt"

	"github.com/lbcosta/tuskfish/internal/feature"
)

// note is what a reader noticed and does not block, with what they advise.
type note struct {
	Text       string `json:"text" doc:"What was noticed, in one plain sentence."`
	Level      string `json:"level" enum:"recommended,optional"`
	IfLeftAsIs string `json:"if_left_as_is" doc:"What happens if nobody does anything, in one plain sentence."`
	Rule       string `json:"rule" doc:"The exact words of constitution.md or AGENTS.md that the work does not follow here. Empty if the note is not about a rule."`
}

// broken says whether the note quotes a rule that the project really has. dir is
// what the reader saw.
func (n note) broken(dir string) bool {
	return quoted(dir, "constitution.md", n.Rule) || quoted(dir, "AGENTS.md", n.Rule)
}

// leftAsIs separates a note from what happens if nobody acts on it.
const leftAsIs = " If left as is: "

// sorted splits the notes by level. A rule of the project is never optional,
// whatever level the reader gave.
func sorted(dir string, notes []note) feature.Review {
	var r feature.Review
	for _, n := range notes {
		text := oneLine(n.Text) + leftAsIs + oneLine(n.IfLeftAsIs)
		broken := n.broken(dir)
		if broken {
			text += fmt.Sprintf(" The project's rule: %q", oneLine(n.Rule))
		}
		if broken || n.Level == "recommended" {
			r.Recommended = append(r.Recommended, text)
		} else {
			r.Optional = append(r.Optional, text)
		}
	}
	return r
}
