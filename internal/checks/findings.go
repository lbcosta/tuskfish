package checks

import "fmt"

// Finding is something a tool found in the code.
type Finding struct {
	File    string `json:"file"`
	Line    int    `json:"line,omitempty"`
	Rule    string `json:"rule"`
	Text    string `json:"text"`
	Serious bool   `json:"serious"` // it stops the feature
}

func (f Finding) String() string {
	if f.File == "" {
		return f.Text + " (" + f.Rule + ")"
	}
	return fmt.Sprintf("%s:%d: %s (%s)", f.File, f.Line, f.Text, f.Rule)
}

// Fresh returns what was not there before. Lines move by themselves, so they
// do not count; two equal findings where there was one still show the new one.
func Fresh(before, now []Finding) []Finding {
	old := map[Finding]int{}
	for _, f := range before {
		f.Line = 0
		old[f]++
	}
	var out []Finding
	for _, f := range now {
		key := f
		key.Line = 0
		if old[key] > 0 {
			old[key]--
			continue
		}
		out = append(out, f)
	}
	return out
}

// Serious splits the findings that stop the feature from the others.
func Serious(all []Finding) (serious, others []Finding) {
	for _, f := range all {
		if f.Serious {
			serious = append(serious, f)
		} else {
			others = append(others, f)
		}
	}
	return serious, others
}
