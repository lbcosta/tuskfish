// Package plan checks the plan an agent proposed and turns it into files and tasks.
package plan

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/lbcosta/tuskfish/internal/sites"
	"github.com/lbcosta/tuskfish/internal/spec"
)

// Plan is what the plan agent answers.
type Plan struct {
	Approach  string     `json:"approach" doc:"Technical approach, in English, as Markdown without a title: what each module gains, how the parts talk to each other and how to test at each seam."`
	Summary   string     `json:"summary" doc:"In English. Summary for the maintainer, at most 8 short plain lines: what will be built, what data or API changes, what is hard to undo."`
	Seams     []Seam     `json:"seams" doc:"Points of the code where the tests plug in."`
	Designs   []Design   `json:"designs" doc:"One entry for each new interface or data structure, with the two designs you compared. Empty if everything already exists."`
	Notes     []Answer   `json:"notes" doc:"One answer for each technical note of the maintainer in the request. Empty if there is none."`
	Criteria  []Row      `json:"criteria" doc:"One row per acceptance criterion."`
	Upkeep    []Upkeep   `json:"upkeep" doc:"Refactors and chores needed before the criteria. Usually empty."`
	Packages  []Package  `json:"packages" doc:"Packages the project does not use yet. Usually empty."`
	MCPs      []string   `json:"mcps" doc:"MCP servers the agents would need. Usually empty."`
	TieBreaks []TieBreak `json:"tie_breaks" doc:"Choices between two good options, and the tenet that decided each one."`
	DataModel string     `json:"data_model" doc:"Entities, fields, relations and migrations, in English, as Markdown. Empty if stored data does not change."`
	// OldVersionReads is empty in plans written before the question.
	OldVersionReads string   `json:"old_version_reads" enum:"no data change,yes,no,not sure" doc:"After this change writes data, does the version that is in main today still open it without losing anything? Say yes only if you checked the code that reads the data. Say no data change when data_model is empty."`
	Contracts       []File   `json:"contracts" doc:"API contracts in the API's standard format. Empty if no API changes."`
	ADRs            []ADR    `json:"adrs" doc:"Only decisions that are hard to undo, that would surprise whoever reads the code, and that had a real alternative. Usually empty."`
	HardToUndo      []string `json:"hard_to_undo" doc:"In English. Decisions that are hard to undo and have no ADR. Usually empty."`
	WideChange      string   `json:"wide_change" doc:"In English. One mechanical change across the whole code that must reach main in a pull request of its own before this feature. Almost always empty."`
	ExistingDefects []string `json:"existing_defects" doc:"In English. Defects that the code already has today and that this feature does not fix, one sentence each, with the file. Only what you saw in the code. Usually empty."`
	LeftOut         []string `json:"left_out" doc:"In English. What the spec or the plan postpones on purpose and someone must remember, one sentence each. Usually empty."`
	Research        string   `json:"research" doc:"What you read on the sites, in English, as Markdown, with the address of the source beside each claim. Empty if you opened no site."`
	Lookups         []Lookup `json:"lookups" doc:"Only when the plan depends on a site that the request does not list. Then leave every other field empty. Usually empty."`
}

// Seam is an interface with its own ID.
type Seam struct {
	ID        string   `json:"id" doc:"SEAM-01, SEAM-02..."`
	Interface string   `json:"interface" doc:"Public function, endpoint or component."`
	Files     []string `json:"files" doc:"Files where the Builder should work."`
	New       bool     `json:"new" doc:"True if the interface does not exist in the code yet."`
}

// Design records the two ways the Planner compared for something new.
type Design struct {
	For    string `json:"for" doc:"ID of the seam, or the name of the data structure."`
	First  string `json:"first" doc:"In English, one or two sentences."`
	Second string `json:"second" doc:"In English. A really different design, not a variation."`
	Choice string `json:"choice" doc:"In English. Which one, and why."`
}

// Answer is what the Planner did with a technical note of the maintainer.
type Answer struct {
	Note     string `json:"note" doc:"ID, such as NOTE-01."`
	Followed bool   `json:"followed"`
	Reason   string `json:"reason" doc:"In English. How the plan follows it or, if refused, the concrete reason."`
	Text     string `json:"text" doc:"The note, word for word."`
}

// Lookup is a question that only a site can answer.
type Lookup struct {
	Question string `json:"question" doc:"In English, one sentence."`
	Sites    []Site `json:"sites" doc:"The sites that own the answer, each as an exact host: go.dev."`
}

// Site is a proposal for the list of allowed sites.
type Site struct {
	Host string `json:"host"`
	Why  string `json:"why" doc:"In English. What the site is and why it is the primary source."`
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
	Path    string `json:"path" doc:"Go module path."`
	Version string `json:"version" doc:"Exact version, such as v1.2.3."`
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
	version  = regexp.MustCompile(`^v\d+\.\d+\.\d+[\w.+-]*$`)
	pkgPath  = regexp.MustCompile(`^[A-Za-z0-9][\w.-]*\.[\w-]+(/[\w.~-]+)+$`)
	fileName = regexp.MustCompile(`^[A-Za-z0-9][\w.-]*$`)
)

// Given is what the plan answers to.
type Given struct {
	Spec    spec.Spec
	Notes   []spec.Note
	Sites   []string // allowed
	Refused []string // sites the maintainer refused
}

// Problems lists what the plan agent must fix. A plan that asks for sites is
// not a plan yet, so only the request is checked.
func (p Plan) Problems(g Given) []string {
	if len(p.Lookups) > 0 {
		return p.lookupProblems(g)
	}
	return slices.Concat(p.textProblems(), p.dataProblems(), p.seamProblems(), p.designProblems(), p.noteProblems(g.Notes), p.tableProblems(g.Spec), p.cycle(), p.researchProblems(g.Sites))
}

func (p Plan) lookupProblems(g Given) []string {
	var out []string
	missing := false
	for _, l := range p.Lookups {
		for _, s := range l.Sites {
			switch {
			case !sites.Valid(s.Host):
				out = append(out, fmt.Sprintf("%q in lookups must be one exact host, such as go.dev", s.Host))
			case slices.Contains(g.Refused, s.Host):
				out = append(out, s.Host+" was refused by the maintainer. Plan without it, or propose another site")
			case !slices.Contains(g.Sites, s.Host):
				missing = true
			}
		}
	}
	if !missing && len(out) == 0 {
		out = append(out, "every site in lookups is already allowed. Read them and write the plan")
	}
	return out
}

func (p Plan) designProblems() []string {
	var out []string
	compared := map[string]bool{}
	for _, d := range p.Designs {
		if blank(d.For, d.First, d.Second, d.Choice) {
			out = append(out, fmt.Sprintf("the design of %q lacks one of the two options or the choice", d.For))
		}
		compared[d.For] = true
	}
	for _, s := range p.Seams {
		if s.New && !compared[s.ID] {
			out = append(out, s.ID+" is new and has no entry in designs with two options compared")
		}
	}
	return out
}

func (p Plan) noteProblems(notes []spec.Note) []string {
	var out []string
	answered := map[string]int{}
	for _, a := range p.Notes {
		answered[a.Note]++
		if blank(a.Reason) {
			out = append(out, "the answer to "+a.Note+" has no reason")
		}
		if !slices.ContainsFunc(notes, func(n spec.Note) bool { return n.ID == a.Note }) {
			out = append(out, a.Note+" is not a note of the maintainer")
		}
	}
	for _, n := range notes {
		if answered[n.ID] != 1 {
			out = append(out, fmt.Sprintf("%s needs one answer in notes, and has %d", n.ID, answered[n.ID]))
		}
	}
	return out
}

func (p Plan) researchProblems(allowed []string) []string {
	if blank(p.Research) {
		return nil
	}
	linked := sites.Linked(p.Research)
	if len(linked) == 0 {
		return []string{"research gives no address of a source"}
	}
	var out []string
	for _, h := range linked {
		if !slices.Contains(allowed, h) {
			out = append(out, "research cites "+h+", which is not in the list of allowed sites")
		}
	}
	return out
}

func blank(texts ...string) bool {
	return slices.ContainsFunc(texts, func(s string) bool { return strings.TrimSpace(s) == "" })
}

func (p Plan) textProblems() []string {
	var out []string
	for name, v := range map[string]string{"approach": p.Approach, "summary": p.Summary} {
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
	for _, k := range p.Packages {
		if !pkgPath.MatchString(k.Path) || !version.MatchString(k.Version) {
			out = append(out, fmt.Sprintf("package %q needs a Go module path and an exact version such as v1.2.3, not %q", k.Path, k.Version))
		}
	}
	return out
}

func (p Plan) dataProblems() []string {
	if p.changesData() && p.OldVersionReads == "no data change" {
		return []string{"data_model without old_version_reads: say if the previous version still opens the new data"}
	}
	return nil
}

func (p Plan) changesData() bool { return !blank(p.DataModel) }

// OldVersionOpensNewData tells if the plan changes the stored data in a way
// that the previous version still opens.
func (p Plan) OldVersionOpensNewData() bool { return p.changesData() && p.OldVersionReads == "yes" }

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
	// A change of the stored data needs approval even when a revert is safe.
	out := p.lasting(p.changesData())
	for _, m := range p.MCPs {
		if !slices.Contains(allowedMCPs, m) {
			out = append(out, "asks for an MCP outside the project's list: "+m)
		}
	}
	return out
}

// HardToRevert lists what stays behind if the pull request is reverted.
func (p Plan) HardToRevert() []string {
	return p.lasting(p.changesData() && !p.OldVersionOpensNewData())
}

func (p Plan) lasting(data bool) []string {
	var out []string
	if data {
		out = append(out, "changes the stored data")
	}
	if len(p.Contracts) > 0 {
		out = append(out, "changes the API contract")
	}
	for _, a := range p.ADRs {
		out = append(out, "records a decision that is hard to undo: "+a.Title)
	}
	for _, d := range p.HardToUndo {
		out = append(out, "makes a decision that is hard to undo: "+d)
	}
	for _, k := range p.Packages {
		out = append(out, "brings a new package: "+k.Path)
	}
	return out
}

// Quote puts the maintainer's own words in the answers, whatever the agent wrote.
func (p Plan) Quote(notes []spec.Note) {
	for i, a := range p.Notes {
		for _, n := range notes {
			if n.ID == a.Note {
				p.Notes[i].Text = n.Text
			}
		}
	}
}

// RefusedNotes lists the notes that the plan does not follow, and why.
func (p Plan) RefusedNotes() []string {
	var out []string
	for _, a := range p.Notes {
		if !a.Followed {
			out = append(out, fmt.Sprintf("%s: %s Reason: %s", a.Note, a.Text, a.Reason))
		}
	}
	return out
}
