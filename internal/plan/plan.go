// Package plan checks the plan an agent proposed and turns it into files and tasks.
package plan

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/lbcosta/tuskfish/internal/spec"
)

// Plan is what the plan agent answers.
type Plan struct {
	Approach  string     `json:"approach" doc:"Technical approach, in English, as Markdown without a title."`
	SummaryPT string     `json:"summary_pt" doc:"Summary for the maintainer, in Brazilian Portuguese, at most 8 short plain lines: what will be built, what data or API changes, what is hard to undo."`
	Seams     []Seam     `json:"seams" doc:"Points of the code where the tests plug in."`
	Criteria  []Row      `json:"criteria" doc:"One row per acceptance criterion."`
	Upkeep    []Upkeep   `json:"upkeep" doc:"Refactors and chores needed before the criteria. Usually empty."`
	Packages  []Package  `json:"packages" doc:"Packages the project does not use yet. Usually empty."`
	MCPs      []string   `json:"mcps" doc:"MCP servers the agents would need. Usually empty."`
	TieBreaks []TieBreak `json:"tie_breaks" doc:"Choices between two good options, and the tenet that decided each one."`
	DataModel string     `json:"data_model" doc:"Entities, fields, relations and migrations, in English, as Markdown. Empty if stored data does not change."`
	Contracts []File     `json:"contracts" doc:"API contracts in the API's standard format. Empty if no API changes."`
	ADRs      []ADR      `json:"adrs" doc:"Only decisions that are hard to reverse. Usually empty."`
	Research  string     `json:"research" doc:"Alternatives, sources and conclusion, in English, as Markdown. Empty if nothing was researched."`
}

// Seam is an interface with its own ID.
type Seam struct {
	ID        string   `json:"id" doc:"SEAM-01, SEAM-02..."`
	Interface string   `json:"interface" doc:"Public function, endpoint or component."`
	Files     []string `json:"files" doc:"Files where the Builder should work."`
}

// Row links a criterion to its seam.
type Row struct {
	Criterion string   `json:"criterion"`
	Seam      string   `json:"seam"`
	DependsOn []string `json:"depends_on" doc:"Criteria that must be ready first."`
}

// Upkeep is work without a criterion.
type Upkeep struct {
	Type string `json:"type" enum:"refactor,chore"`
	Goal string `json:"goal" doc:"In English."`
	Seam string `json:"seam"`
}

// Package is a new dependency.
type Package struct {
	Path    string `json:"path"`
	Version string `json:"version"`
	Reason  string `json:"reason"`
}

// TieBreak records which tenet decided.
type TieBreak struct {
	Choice string `json:"choice"`
	Tenet  string `json:"tenet"`
	Reason string `json:"reason"`
}

// File is a named text.
type File struct {
	Name    string `json:"name" doc:"File name without folders."`
	Content string `json:"content"`
}

// ADR is an architecture decision record.
type ADR struct {
	Title   string `json:"title" doc:"In English, a few words."`
	Content string `json:"content" doc:"Context, decision, alternatives and consequences, in English, as Markdown without a title."`
}

var (
	seamID   = regexp.MustCompile(`^SEAM-\d+$`)
	fileName = regexp.MustCompile(`^[A-Za-z0-9][\w.-]*$`)
)

// Problems lists what the plan agent must fix.
func (p Plan) Problems(s spec.Spec) []string {
	var out []string
	for name, v := range map[string]string{"approach": p.Approach, "summary_pt": p.SummaryPT} {
		if strings.TrimSpace(v) == "" {
			out = append(out, name+" is empty")
		}
	}
	slices.Sort(out)
	for _, c := range p.Contracts {
		if !fileName.MatchString(c.Name) {
			out = append(out, fmt.Sprintf("contract name %q must be a plain file name", c.Name))
		}
	}
	return append(append(append(out, p.seamProblems()...), p.tableProblems(s)...), p.cycle()...)
}

func (p Plan) seamProblems() []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range p.Seams {
		if !seamID.MatchString(s.ID) || seen[s.ID] {
			out = append(out, fmt.Sprintf("seam ID %q is repeated or not like SEAM-01", s.ID))
		}
		seen[s.ID] = true
	}
	for _, r := range p.Criteria {
		if !seen[r.Seam] {
			out = append(out, fmt.Sprintf("%s points to %q, which is not a seam of this plan", r.Criterion, r.Seam))
		}
	}
	for _, u := range p.Upkeep {
		if !seen[u.Seam] {
			out = append(out, fmt.Sprintf("the %s %q points to %q, which is not a seam of this plan", u.Type, u.Goal, u.Seam))
		}
	}
	return out
}

func (p Plan) tableProblems(s spec.Spec) []string {
	var out []string
	rows := map[string]int{}
	for _, r := range p.Criteria {
		rows[r.Criterion]++
		if !slices.Contains(s.IDs(), r.Criterion) {
			out = append(out, r.Criterion+" is not in the spec")
		}
	}
	for _, id := range s.Functional() {
		if rows[id] == 0 {
			out = append(out, id+" has no row in criteria")
		}
	}
	for _, id := range s.IDs() {
		if rows[id] > 1 {
			out = append(out, id+" has more than one row in criteria")
		}
	}
	return out
}

func (p Plan) cycle() []string {
	done := map[string]bool{}
	for range p.Criteria {
		for _, r := range p.Criteria {
			if !slices.ContainsFunc(r.DependsOn, func(d string) bool { return !done[d] }) {
				done[r.Criterion] = true
			}
		}
	}
	var out []string
	for _, r := range p.Criteria {
		if !done[r.Criterion] {
			out = append(out, r.Criterion+" depends on itself or on a criterion without a row")
		}
	}
	return out
}

// NeedsApproval says why the maintainer must approve this plan. An empty list
// means it goes on by itself.
func (p Plan) NeedsApproval(allowedMCPs []string) []string {
	var out []string
	if strings.TrimSpace(p.DataModel) != "" {
		out = append(out, "muda os dados guardados")
	}
	if len(p.Contracts) > 0 {
		out = append(out, "muda o contrato da API")
	}
	for _, a := range p.ADRs {
		out = append(out, "registra uma decisão difícil de desfazer: "+a.Title)
	}
	for _, k := range p.Packages {
		out = append(out, "traz um pacote novo: "+k.Path)
	}
	for _, m := range p.MCPs {
		if !slices.Contains(allowedMCPs, m) {
			out = append(out, "pede um MCP fora da lista do projeto: "+m)
		}
	}
	return out
}
