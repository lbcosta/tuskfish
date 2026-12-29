// Package spec reads spec.md and checks what a script can check.
package spec

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Steps that can measure a criterion that is not functional.
var Steps = []string{"static", "dependencies", "security", "convergence", "measurement"}

// Criterion is one acceptance criterion.
type Criterion struct {
	ID         string
	Stories    []string
	Functional bool
	Step       string // who measures it, when not functional
	Text       string
}

// Spec is a parsed spec.md.
type Spec struct {
	Title, Goal, ForUser string
	Stories, Constraints []string // IDs
	OutOfScope           string
	Criteria             []Criterion
	broken               []string
}

var (
	item     = regexp.MustCompile(`^[-*] \**((US|CON|AC)-\d+)\**(.*)$`)
	criteria = regexp.MustCompile(`^\s*\(([^)]*)\)\**\s*:\**\s*(.*)$`)
	storyID  = regexp.MustCompile(`^US-\d+$`)
)

// Parse reads a spec. Lines it cannot understand become problems, not panics.
func Parse(text string) Spec {
	var s Spec
	current := -1 // criterion that continues on the next lines
	section := ""
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, "\r\n ")
		if m := item.FindStringSubmatch(line); m != nil {
			current = s.add(m[2], m[1], m[3])
			continue
		}
		if strings.HasPrefix(line, "#") {
			section = strings.ToLower(strings.TrimSpace(strings.TrimLeft(line, "#")))
		}
		if line == "" || strings.HasPrefix(line, "#") {
			current = -1
			s.header(line)
			continue
		}
		if current >= 0 {
			s.Criteria[current].Text += "\n" + line
			continue
		}
		if section == "out of scope" {
			s.OutOfScope = strings.TrimSpace(s.OutOfScope + "\n" + line)
		}
		s.header(line)
	}
	return s
}

func (s *Spec) header(line string) {
	if t, ok := strings.CutPrefix(line, "# "); ok && s.Title == "" {
		s.Title = strings.TrimSpace(t)
	}
	if t, ok := strings.CutPrefix(line, "Goal:"); ok {
		s.Goal = strings.TrimSpace(t)
	}
	if t, ok := strings.CutPrefix(line, "For the user:"); ok {
		s.ForUser = strings.TrimSpace(t)
	}
}

// add returns the index of the criterion, or -1 for the other kinds.
func (s *Spec) add(kind, id, rest string) int {
	switch kind {
	case "US":
		s.Stories = append(s.Stories, id)
		return -1
	case "CON":
		s.Constraints = append(s.Constraints, id)
		return -1
	}
	c := Criterion{ID: id}
	m := criteria.FindStringSubmatch(rest)
	if m == nil {
		s.broken = append(s.broken, id+` must have the form "`+id+` (US-01, functional): text"`)
		m = []string{"", "", rest}
	}
	c.Text = strings.TrimSpace(m[2])
	for part := range strings.SplitSeq(m[1], ",") {
		s.mark(&c, strings.TrimSpace(part))
	}
	if m[1] != "" && !c.Functional && c.Step == "" {
		s.broken = append(s.broken, id+" does not say whether it is functional or which step measures it")
	}
	s.Criteria = append(s.Criteria, c)
	return len(s.Criteria) - 1
}

func (s *Spec) mark(c *Criterion, part string) {
	step, other := strings.CutPrefix(part, "non-functional:")
	switch step = strings.TrimSpace(step); {
	case storyID.MatchString(part):
		c.Stories = append(c.Stories, part)
	case part == "functional":
		c.Functional = true
	case other && slices.Contains(Steps, step):
		c.Step = step
	case part != "":
		s.broken = append(s.broken, fmt.Sprintf("%s has a mark that is unknown: %q. Accepted steps: %s", c.ID, part, strings.Join(Steps, ", ")))
	}
}

// Problems lists what stops the spec from being reviewed.
func (s Spec) Problems(maxCriteria int) []string {
	p := slices.Clone(s.broken)
	for name, v := range map[string]string{"the title": s.Title, `the line "Goal:"`: s.Goal, `the line "For the user:"`: s.ForUser, `the section "## Out of scope" with its text. If nothing was left out, say so there`: s.OutOfScope} {
		if v == "" {
			p = append(p, "missing "+name)
		}
	}
	slices.Sort(p)
	if len(s.Stories) == 0 {
		p = append(p, "no story (US-01)")
	}
	if len(s.Criteria) == 0 {
		p = append(p, "no acceptance criterion (AC-01)")
	}
	if n := len(s.Criteria); n > maxCriteria {
		p = append(p, fmt.Sprintf("%d acceptance criteria, and the limit is %d. Split the spec in two", n, maxCriteria))
	}
	return append(append(p, s.repeated()...), s.links()...)
}

func (s Spec) repeated() []string {
	var p []string
	seen := map[string]bool{}
	for _, id := range slices.Concat(s.Stories, s.Constraints, s.IDs()) {
		if seen[id] {
			p = append(p, id+" appears twice")
		}
		seen[id] = true
	}
	return p
}

func (s Spec) links() []string {
	var p []string
	for _, c := range s.Criteria {
		if c.Text == "" {
			p = append(p, c.ID+" is empty")
		}
		if len(c.Stories) == 0 {
			p = append(p, c.ID+" does not point to a story")
		}
		for _, st := range c.Stories {
			if !slices.Contains(s.Stories, st) {
				p = append(p, c.ID+" points to "+st+", which does not exist")
			}
		}
	}
	return p
}

// IDs returns the criteria's IDs in order.
func (s Spec) IDs() []string {
	var out []string
	for _, c := range s.Criteria {
		out = append(out, c.ID)
	}
	return out
}

// Functional returns the IDs that need an acceptance test.
func (s Spec) Functional() []string {
	var out []string
	for _, c := range s.Criteria {
		if c.Functional {
			out = append(out, c.ID)
		}
	}
	return out
}
