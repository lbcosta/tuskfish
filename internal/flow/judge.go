package flow

import (
	"context"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/lbcosta/tuskfish/internal/checks"
	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/guard"
	"github.com/lbcosta/tuskfish/internal/sandbox"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

// ours are the folders that only tuskfish writes. What an agent leaves there
// never reaches a commit.
var ours = []string{"specs", "docs"}

// writers is what the agents that write see: the code and this feature's
// documents, without the notes of earlier attempts nor the logs.
func (f *Flow) writers() sees {
	return f.code("spec.md", "plan.md", "data-model.md", "contracts", "diagrams.md")
}

// readOnly lists what a writing agent finds in its copy but cannot change.
func (f *Flow) readOnly(dir string, tests bool) ([]string, error) {
	list := slices.Concat(sandbox.Protected, ours, []string{"constitution.md", "AGENTS.md", "go.mod", "go.sum"})
	if !tests {
		return list, nil
	}
	files, err := workspace.List(dir, ".")
	for _, name := range files {
		if guard.IsAcceptance(name) {
			list = append(list, name)
		}
	}
	return list, err
}

// verdict is what the scripts found in an agent's change.
type verdict struct {
	guard.Report
	tree    string
	results checks.Results
}

// judge turns the agent's copy into a tree and checks that tree, never the
// copy: a file that Git ignores is not part of the work.
func (f *Flow) judge(ctx context.Context, dir string, role guard.Role) (verdict, error) {
	var v verdict
	repo, err := f.Feature.Repo(), error(nil)
	if v.tree, err = repo.Snapshot(ctx, dir, ours...); err != nil {
		return v, err
	}
	v.Report, err = guard.Check(ctx, guard.Work{
		Repo: repo, From: f.Feature.Head, Tree: v.tree, Role: role, Feature: f.Feature.ID, Sensitive: f.Config.Sensitive.Paths,
	})
	if err != nil || len(v.Refusals) > 0 {
		return v, err
	}
	if v.Refusals, err = f.secrets(ctx, v); err != nil || len(v.Refusals) > 0 {
		return v, err
	}
	v.results, err = f.tests(ctx, v.tree)
	return v, err
}

func (f *Flow) secrets(ctx context.Context, v verdict) ([]string, error) {
	dir, remove, err := f.export(ctx, v.tree, func(name string) bool {
		return slices.Contains(v.Changed, name) || name == ".gitleaks.toml"
	})
	if err != nil {
		return nil, err
	}
	defer remove()
	return f.Checks.Secrets(ctx, dir)
}

// tests runs the whole suite on a commit or tree.
func (f *Flow) tests(ctx context.Context, rev string) (checks.Results, error) {
	dir, remove, err := f.export(ctx, rev, func(string) bool { return true })
	if err != nil {
		return checks.Results{}, err
	}
	defer remove()
	f.say("Running the tests...")
	return f.Checks.Tests(ctx, dir)
}

// commitTree commits what was judged, plus files that tuskfish itself wrote.
func (f *Flow) commitTree(ctx context.Context, tree, message string, files map[string]string) error {
	if err := f.intact(ctx); err != nil {
		return err
	}
	if err := f.clean(ctx); err != nil {
		return err
	}
	repo := f.Feature.Repo()
	tree, err := repo.WithFiles(ctx, tree, files)
	if err != nil {
		return err
	}
	head, err := repo.CommitTree(ctx, tree, message)
	if err != nil {
		return err
	}
	f.Feature.Head = head
	return f.Feature.Save()
}

var ownTest = regexp.MustCompile(`^TestF(\d{3})AC(\d+)`)

// criterion returns the ID that an acceptance test of this feature proves, or
// nothing for any other test.
func (f *Flow) criterion(t checks.Test) string {
	m := ownTest.FindStringSubmatch(t.Name)
	if m == nil || m[1] != f.Feature.ID {
		return ""
	}
	return "AC-" + m[2]
}

func testName(featureID, criterion string) string {
	return "TestF" + featureID + strings.ReplaceAll(criterion, "-", "")
}

// broken explains what went wrong outside the tests.
func broken(r checks.Results) []string {
	var out []string
	for _, dir := range slices.Sorted(maps.Keys(r.Broken)) {
		out = append(out, "package "+dir+" does not build or its tests do not run:\n"+r.Broken[dir])
	}
	return out
}

// lost compares two runs and lists the tests that passed and no longer do.
// Tests that ignore covers are left out.
func lost(before, now checks.Results, ignore func(checks.Test) bool) []string {
	var out []string
	for _, t := range before.Sorted() {
		if before.Status[t] != "pass" || now.Status[t] == "pass" || ignore(t) || now.Broken[t.Dir] != "" {
			continue
		}
		switch now.Status[t] {
		case "fail":
			if t == t.Top() {
				out = append(out, t.String()+" passed before and now fails:\n"+now.Log(t))
			}
		case "skip":
			out = append(out, t.String()+" passed before and now is skipped")
		default:
			out = append(out, t.String()+" passed before and now does not run")
		}
	}
	return out
}

// edited says whether the tests agent changed this earlier test.
func (f *Flow) edited(t checks.Test) bool {
	return slices.ContainsFunc(f.Feature.Edited, func(e feature.Edited) bool { return e.Dir == t.Dir && e.Test == t.Top().Name })
}
