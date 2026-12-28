// Package spec reads spec.md and checks what a script can check.
package spec

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Steps that can measure a criterion that is not functional.
var Steps = []string{"estático", "dependências", "segurança", "convergência", "medição"}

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
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, "\r\n ")
		if m := item.FindStringSubmatch(line); m != nil {
			current = s.add(m[2], m[1], m[3])
			continue
		}
		if line == "" || strings.HasPrefix(line, "#") {
			current = -1
		}
		if current >= 0 {
			s.Criteria[current].Text += "\n" + line
			continue
		}
		s.header(line)
	}
	return s
}

func (s *Spec) header(line string) {
	if t, ok := strings.CutPrefix(line, "# "); ok && s.Title == "" {
		s.Title = strings.TrimSpace(t)
	}
	if t, ok := strings.CutPrefix(line, "Objetivo:"); ok {
		s.Goal = strings.TrimSpace(t)
	}
	if t, ok := strings.CutPrefix(line, "Para o usuário:"); ok {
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
		s.broken = append(s.broken, id+` precisa ter a forma "`+id+` (US-01, funcional): texto"`)
		m = []string{"", "", rest}
	}
	c.Text = strings.TrimSpace(m[2])
	for part := range strings.SplitSeq(m[1], ",") {
		s.mark(&c, strings.TrimSpace(part))
	}
	if m[1] != "" && !c.Functional && c.Step == "" {
		s.broken = append(s.broken, id+" não diz se é funcional ou qual etapa o mede")
	}
	s.Criteria = append(s.Criteria, c)
	return len(s.Criteria) - 1
}

func (s *Spec) mark(c *Criterion, part string) {
	step, other := strings.CutPrefix(part, "não funcional:")
	switch step = strings.TrimSpace(step); {
	case storyID.MatchString(part):
		c.Stories = append(c.Stories, part)
	case part == "funcional":
		c.Functional = true
	case other && slices.Contains(Steps, step):
		c.Step = step
	case part != "":
		s.broken = append(s.broken, fmt.Sprintf("%s tem uma marca que não conheço: %q. Etapas aceitas: %s", c.ID, part, strings.Join(Steps, ", ")))
	}
}

// Problems lists what stops the spec from being reviewed.
func (s Spec) Problems(maxCriteria int) []string {
	p := slices.Clone(s.broken)
	for name, v := range map[string]string{"o título": s.Title, `a linha "Objetivo:"`: s.Goal, `a linha "Para o usuário:"`: s.ForUser} {
		if v == "" {
			p = append(p, "falta "+name)
		}
	}
	slices.Sort(p)
	if len(s.Stories) == 0 {
		p = append(p, "nenhuma história (US-01)")
	}
	if len(s.Criteria) == 0 {
		p = append(p, "nenhum critério de aceite (AC-01)")
	}
	if n := len(s.Criteria); n > maxCriteria {
		p = append(p, fmt.Sprintf("%d critérios de aceite, e o limite é %d. Divida a spec em duas", n, maxCriteria))
	}
	return append(append(p, s.repeated()...), s.links()...)
}

func (s Spec) repeated() []string {
	var p []string
	seen := map[string]bool{}
	for _, id := range slices.Concat(s.Stories, s.Constraints, s.IDs()) {
		if seen[id] {
			p = append(p, id+" aparece duas vezes")
		}
		seen[id] = true
	}
	return p
}

func (s Spec) links() []string {
	var p []string
	for _, c := range s.Criteria {
		if c.Text == "" {
			p = append(p, c.ID+" está vazio")
		}
		if len(c.Stories) == 0 {
			p = append(p, c.ID+" não aponta uma história")
		}
		for _, st := range c.Stories {
			if !slices.Contains(s.Stories, st) {
				p = append(p, c.ID+" aponta "+st+", que não existe")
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
