package plan

import (
	"fmt"
	"regexp"
	"strings"
)

// Files returns the documents of the plan by path, relative to the project.
// dir is the feature's folder in specs/ and firstADR the next free number.
func (p Plan) Files(title, dir string, firstADR int) map[string]string {
	out := map[string]string{dir + "/plan.md": p.document(title)}
	if s := strings.TrimSpace(p.DataModel); s != "" {
		if p.OldVersionReads != "" {
			s += "\n\nDoes the previous version still open the new data? " + p.OldVersionReads
		}
		out[dir+"/data-model.md"] = "# Data model\n\n" + s + "\n"
	}
	if s := strings.TrimSpace(p.Research); s != "" {
		out[dir+"/research.md"] = "# Research\n\n" + s + "\n"
	}
	for _, c := range p.Contracts {
		out[dir+"/contracts/"+c.Name] = strings.TrimSpace(c.Content) + "\n"
	}
	for i, a := range p.ADRs {
		name := fmt.Sprintf("docs/adr/%04d-%s.md", firstADR+i, slug(a.Title))
		out[name] = fmt.Sprintf("# %d. %s\n\n%s\n", firstADR+i, oneLine(a.Title), strings.TrimSpace(a.Content))
	}
	return out
}

func (p Plan) document(title string) string {
	var b strings.Builder
	add := func(format string, args ...any) { _, _ = fmt.Fprintf(&b, format, args...) }
	add("# Plan: %s\n\n%s\n\n## Code seams\n\n", title, strings.TrimSpace(p.Approach))
	for _, s := range p.Seams {
		add("- %s: `%s`, in %s\n", s.ID, oneLine(s.Interface), list(s.Files))
	}
	add("\n## Criteria\n\n| Criterion | Seam | Depends on |\n| --- | --- | --- |\n")
	for _, r := range p.Criteria {
		add("| %s | %s | %s |\n", r.Criterion, r.Seam, list(r.DependsOn))
	}
	section := func(name string, lines []string) {
		add("\n## %s\n\n", name)
		if len(lines) == 0 {
			add("None.\n")
		}
		for _, l := range lines {
			add("- %s\n", oneLine(l))
		}
	}
	section("Wide change needed first", nonEmpty(strings.TrimSpace(p.WideChange)))
	section("New interfaces and structures", each(p.Designs, func(d Design) string {
		return d.For + ". One way: " + d.First + " Another way: " + d.Second + " Choice: " + d.Choice
	}))
	section("Technical notes of the maintainer", each(p.Notes, func(a Answer) string {
		verdict := "refused"
		if a.Followed {
			verdict = "followed"
		}
		return a.Note + " (" + verdict + "): " + a.Text + " Answer: " + a.Reason
	}))
	section("Hard to undo, without an ADR", p.HardToUndo)
	section("Refactors and chores", each(p.Upkeep, func(u Upkeep) string { return u.Type + " (" + u.Seam + "): " + u.Goal }))
	section("New packages", each(p.Packages, func(k Package) string { return k.Path + " " + k.Version + ": " + k.Reason }))
	section("MCP servers", p.MCPs)
	section("Tie-breaks", each(p.TieBreaks, func(t TieBreak) string {
		return strings.TrimRight(t.Choice, ".") + ". Tenet: " + strings.TrimRight(t.Tenet, ".") + ". " + t.Reason
	}))
	return b.String()
}

func each[T any](v []T, f func(T) string) []string {
	var out []string
	for _, x := range v {
		out = append(out, f(x))
	}
	return out
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s string) string {
	s = strings.Trim(notSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > 50 {
		s = strings.Trim(s[:50], "-")
	}
	if s == "" {
		return "decision"
	}
	return s
}
