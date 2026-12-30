package flow

import (
	"fmt"
	"slices"
	"strings"

	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/feature"
)

// declare keeps what one agent said outside its task, in place of what it
// said before about the same one. The plan has no task.
func (f *Flow) declare(agent, task string, existing, open []string) {
	from := config.Title(agent)
	list := slices.DeleteFunc(slices.Clone(f.Feature.Declared), func(d feature.Declared) bool {
		return d.From == from && d.Task == task
	})
	add := func(kind string, texts []string) {
		for _, text := range texts {
			if text = oneLine(text); text != "" {
				list = append(list, feature.Declared{Kind: kind, From: from, Task: task, Text: text})
			}
		}
	}
	add(feature.ExistingDefect, existing)
	add(feature.LeftOpen, open)
	f.Feature.Declared = list
}

var declaredAs = map[string]string{feature.ExistingDefect: "Existing defect", feature.LeftOpen: "Left open"}

// declared lists what the agents declared, each text once, whatever its case
// and spacing.
func (f *Flow) declared() []string {
	var out []string
	seen := map[string]bool{}
	for _, d := range f.Feature.Declared {
		c, _ := f.choice(d.Text) // a picked one is done, not open
		if key := sameWords(d.Text); !seen[key] && !c.Picked {
			seen[key] = true
			who := d.From
			if d.Task != "" {
				who += ", " + d.Task
			}
			out = append(out, fmt.Sprintf("**%s** (%s): %s", declaredAs[d.Kind], who, d.Text))
		}
	}
	return out
}

// sameWords makes two texts equal when only their case or spacing differ.
func sameWords(text string) string { return strings.ToLower(oneLine(text)) }

// hints gives the last reader what was declared, as something to check.
func (f *Flow) hints() string {
	list := f.declared()
	if len(list) == 0 {
		return ""
	}
	return "\n\nThe agents declared the points below. Check in the code whether each one matters for a criterion. Do not trust them: they are only hints.\n" + bullets(list)
}
