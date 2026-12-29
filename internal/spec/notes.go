package spec

import (
	"regexp"
	"strings"
)

// Note is a technical choice that the maintainer made during the interview.
type Note struct{ ID, Text string }

var note = regexp.MustCompile(`^[-*] (NOTE-\d+): (.+)$`)

// Notes reads the technical notes. Every line that is not a title must be a
// note, because the Planner answers them by ID.
func Notes(text string) (notes []Note, problems []string) {
	seen := map[string]bool{}
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		m := note.FindStringSubmatch(line)
		switch {
		case m == nil:
			problems = append(problems, `technical note must have the form "- NOTE-01: text": `+line)
		case seen[m[1]]:
			problems = append(problems, m[1]+" appears twice")
		default:
			seen[m[1]] = true
			notes = append(notes, Note{m[1], m[2]})
		}
	}
	return notes, problems
}
