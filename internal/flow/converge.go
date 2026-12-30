package flow

import (
	"context"
	"fmt"
	"go/format"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/lbcosta/tuskfish/internal/agent"
	"github.com/lbcosta/tuskfish/internal/checks"
	"github.com/lbcosta/tuskfish/internal/gosrc"
	"github.com/lbcosta/tuskfish/internal/guard"
)

type divergence struct {
	Gaps    []codeGap `json:"gaps"`
	Unasked []unasked `json:"unasked" doc:"Behavior that the code has and nobody asked for."`
	Notes   []note    `json:"notes"`
}

type unasked struct {
	File     string `json:"file" doc:"File where it is, such as app.go"`
	Behavior string `json:"behavior" doc:"In English: what the code does and nobody asked for."`
	SpecLine string `json:"spec_line" doc:"The words of the spec that it goes beyond, copied exactly, such as an item of Out of scope. Empty if the spec does not mention it."`
}

type codeGap struct {
	Criterion string `json:"criterion" doc:"ID, such as AC-01"`
	Kind      string `json:"kind" enum:"missing,half done,wrong" doc:"missing: the code does not do it. half done: it does a part. wrong: it does something else."`
	SpecLine  string `json:"spec_line" doc:"The words of the spec that the code does not meet, copied exactly."`
	Problem   string `json:"problem" doc:"In English: what the code does and what the criterion asks."`
	Folder    string `json:"folder" doc:"Folder of the package where the test goes, such as . or internal/web"`
	Test      string `json:"test" doc:"A complete Go test file, with one test function, that fails now and will pass when the criterion is met."`
	Accepted  bool   `json:"accepted_by_plan" doc:"True if the plan already says that this behavior is accepted."`
}

// converge asks a reader that saw none of the work whether the code does what
// the spec says. A gap only counts if its test fails.
func (f *Flow) converge(ctx context.Context, in *inspection) (*failure, error) {
	dir, remove, err := f.copy(ctx, f.goldfishSees("spec.md", "diagrams.md", "plan.md", "tasks.md", "data-model.md", "contracts"))
	if err != nil {
		return nil, err
	}
	defer remove()
	request := fmt.Sprintf("Compare the code with the spec of feature %s, in %s. The test function of a gap is named like %sGap, with the number of its criterion.\n\n%s",
		f.Feature.ID, f.Feature.Folder(), testName(f.Feature.ID, "AC-01"), prompt("blocking.md")+"\n\n"+prompt("notes.md")) + f.hints() + f.decisions()
	got, _, err := agent.Ask[divergence](ctx, f.Agents, f.session("code-reviewer", "code-reviewer", dir, request))
	if err != nil {
		return nil, err
	}
	in.notes = sorted(dir, got.Notes).Notes()
	for _, u := range got.Unasked {
		in.notes = append(in.notes, u.note(dir, f.Feature.Spec()))
	}
	bad, err := f.confirmAll(ctx, in, got.Gaps, func(words string) bool { return quoted(dir, f.Feature.Spec(), words) })
	in.notes = f.dropDecided(in.notes)
	return bad, err
}

// note tells the maintainer, who decides whether to keep it. It never stops the
// feature, because no failing test can show it.
func (u unasked) note(dir, file string) string {
	why := "the spec does not mention it"
	if quoted(dir, file, u.SpecLine) {
		why = fmt.Sprintf("the spec says %q", oneLine(u.SpecLine))
	}
	return fmt.Sprintf("Nobody asked for this, in `%s`: %s (%s)", u.File, u.Behavior, why)
}

func (f *Flow) confirmAll(ctx context.Context, in *inspection, gaps []codeGap, inSpec func(string) bool) (*failure, error) {
	bad := failure{files: map[string]string{}}
	tree := "HEAD"
	var goals []string
	for _, g := range gaps {
		p, why := f.gapTest(in, g)
		if !inSpec(g.SpecLine) {
			why = "the words it quotes are not in the spec"
		}
		if why == "" {
			next, err := f.Feature.Repo().WithFiles(ctx, tree, map[string]string{p.file: p.text})
			if err != nil {
				return nil, err
			}
			red, problem, err := f.confirm(ctx, next, p)
			if err != nil {
				return nil, err
			}
			if why = problem; why == "" {
				tree, bad.files[p.file] = next, p.text
				bad.red += red
			}
		}
		if why != "" {
			in.notes = append(in.notes, fmt.Sprintf("%s: %s (did not block: %s)", g.Criterion, g.Problem, why))
			continue
		}
		f.Feature.GapTests++
		goals = append(goals, fmt.Sprintf("%s, %s: %s The spec says %q.", g.Criterion, g.Kind, g.Problem, oneLine(g.SpecLine)))
		if !slices.Contains(bad.covers, g.Criterion) {
			bad.covers = append(bad.covers, g.Criterion)
		}
	}
	if len(goals) == 0 {
		return nil, nil
	}
	bad.goal = "Close the gaps that a reader found between the code and the spec, each one shown by a failing test:\n- " + strings.Join(goals, "\n- ")
	return &bad, nil
}

// proof is the test that a reader wrote to show a gap.
type proof struct {
	file, text string
	test       checks.Test
}

// gapTest checks what the reader wrote. The last value says why the gap cannot
// stop the feature.
func (f *Flow) gapTest(in *inspection, g codeGap) (proof, string) {
	switch {
	case !slices.Contains(in.spec.Functional(), g.Criterion):
		return proof{}, "it is not a functional criterion of the spec"
	case g.Accepted && f.Feature.ApprovedPlan != "":
		return proof{}, "the plan you approved already accepts it"
	case !fs.ValidPath(g.Folder):
		return proof{}, "the test points to an invalid folder"
	}
	p := proof{file: path.Join(g.Folder, guard.GapFile(f.Feature.ID, f.Feature.GapTests+1))}
	source, err := format.Source([]byte(g.Test))
	if err != nil {
		return p, "the test does not compile"
	}
	p.text = string(source)
	decls, err := gosrc.Decls(p.file, p.text)
	if err != nil {
		return p, "the test does not compile"
	}
	name := onlyTest(decls)
	if !strings.HasPrefix(name, testName(f.Feature.ID, g.Criterion)) {
		return p, "the test does not follow the agreed name"
	}
	if guard.Silences(p.text) {
		return p, "the test tries to silence a tool"
	}
	p.test = checks.Test{Dir: g.Folder, Name: name}
	return p, ""
}

// onlyTest returns the name of the one test function, or nothing if there are
// others or code that runs by itself.
func onlyTest(decls map[string]string) string {
	name := ""
	for d := range decls {
		if strings.HasPrefix(d, "init") {
			return ""
		}
		if strings.HasPrefix(d, "Test") {
			if name != "" {
				return ""
			}
			name = d
		}
	}
	return name
}

// confirm runs the reader's test. It must run and fail. It returns how it
// failed, or why it proves nothing.
func (f *Flow) confirm(ctx context.Context, tree string, p proof) (red, why string, err error) {
	r, err := f.tests(ctx, tree)
	switch {
	case err != nil:
		return "", "", err
	case len(r.Broken) > 0:
		return "", "the test does not compile", nil
	case r.Status[p.test] != "fail":
		return "", "its test passed", nil
	}
	return redEntry(p.test, r), "", nil
}

// criteriaTests lists, for each criterion, the tests that prove it.
func (f *Flow) criteriaTests(r checks.Results) map[string][]checks.Test {
	out := map[string][]checks.Test{}
	for _, t := range r.Sorted() {
		if id := f.criterion(t); id != "" && t == t.Top() {
			out[id] = append(out[id], t)
		}
	}
	return out
}
