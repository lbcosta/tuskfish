package flow

import (
	"github.com/lbcosta/tuskfish/internal/feature"
)

// note is what a reader noticed and does not block, with what they advise.
type note struct {
	Text       string `json:"text" doc:"What was noticed, in one plain sentence."`
	Level      string `json:"level" enum:"recommended,optional"`
	IfLeftAsIs string `json:"if_left_as_is" doc:"What happens if nobody does anything, in one plain sentence."`
}

// sorted splits the notes by level.
func sorted(notes []note) feature.Review {
	var r feature.Review
	for _, n := range notes {
		text := n.Text + " If left as is: " + n.IfLeftAsIs
		if n.Level == "recommended" {
			r.Recommended = append(r.Recommended, text)
		} else {
			r.Optional = append(r.Optional, text)
		}
	}
	return r
}
