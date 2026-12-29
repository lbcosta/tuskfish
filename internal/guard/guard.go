// Package guard decides whether an agent's change may become a commit. It
// looks only at what changed, never at what the agent says it did.
package guard

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/lbcosta/tuskfish/internal/checks"
	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/gosrc"
	"github.com/lbcosta/tuskfish/internal/repoguard"
	"github.com/lbcosta/tuskfish/internal/sandbox"
)

// Role is who made the change.
type Role int

// Tester writes acceptance tests. Builder writes the code.
const (
	Tester Role = iota
	Builder
)

// Work is one change to judge.
type Work struct {
	Repo      gitx.Repo
	From      string // commit the agent started from
	Tree      string // what it left
	Role      Role
	Feature   string   // number of the feature, such as 001
	Sensitive []string // paths that need an approved plan
}

// Report is the verdict.
type Report struct {
	Changed   []string      // every file that changed
	Refusals  []string      // for the agent to fix
	Sensitive []string      // sensitive files that changed
	Edited    []checks.Test // earlier tests that changed or went away; Tester only
	Earlier   []Decl        // what changed in the tests of earlier work, for the maintainer
}

// Decl is a declaration of a test file. Without a name, it is the whole file.
type Decl struct{ File, Name string }

const maxSize = 1 << 20

var (
	acceptance = regexp.MustCompile(`^acceptance_\d{3}(_gap\d+)?_test\.go$`)
	settings   = regexp.MustCompile(`^(\.golangci\.|\.semgrep|\.gitleaks|\.gitattributes$|\.gitmodules$|go\.work)`)
	silencer   = regexp.MustCompile(`(?i)//\s*nolint|#nosec|nosemgrep|gitleaks:allow|//\s*lint:|^\s*//line |/\*line |//\s*Code generated .* DO NOT EDIT|//go:build|// \+build`)
)

// AcceptanceFile is the name of the file, in each package, with a feature's
// acceptance tests.
func AcceptanceFile(feature string) string { return "acceptance_" + feature + "_test.go" }

// GapFile is the file with the test of a gap that the last reader found.
func GapFile(feature string, n int) string {
	return fmt.Sprintf("acceptance_%s_gap%d_test.go", feature, n)
}

// IsAcceptance says whether a file holds acceptance tests of any feature.
func IsAcceptance(file string) bool { return acceptance.MatchString(path.Base(file)) }

// Check judges a change.
func Check(ctx context.Context, w Work) (Report, error) {
	changes, err := w.Repo.Changes(ctx, w.From, w.Tree)
	if err != nil {
		return Report{}, err
	}
	var r Report
	for _, c := range changes {
		r.Changed = append(r.Changed, c.Path)
		if Under(c.Path, w.Sensitive) {
			r.Sensitive = append(r.Sensitive, c.Path)
		}
		if why := forbidden(c); why != "" {
			r.Refusals = append(r.Refusals, c.Path+": "+why)
			continue
		}
		if err := w.file(ctx, c, &r); err != nil {
			return r, err
		}
	}
	return r, nil
}

// Under says whether file is one of paths or sits inside one of them.
func Under(file string, paths []string) bool {
	return slices.ContainsFunc(paths, func(p string) bool {
		p = strings.ToLower(strings.TrimSuffix(p, "/"))
		f := strings.ToLower(file)
		return f == p || strings.HasPrefix(f, p+"/")
	})
}

// forbidden covers what no writing agent may touch.
func forbidden(c gitx.Change) string {
	base := path.Base(c.Path)
	switch {
	case controls(c.Path):
		return "this file controls how agents work or how the work is judged. Undo the change"
	case Under(c.Path, []string{"AGENTS.md", "constitution.md", "specs", "docs"}):
		return "only the maintainer or tuskfish changes this file. Undo the change"
	case base == "go.mod" || base == "go.sum":
		return "tuskfish adds the packages that the approved plan lists. Undo the change and use what is there"
	case c.Status != 'D' && c.Mode != "100644" && c.Mode != "100755":
		return "links and nested repositories are not allowed"
	}
	return ""
}

func controls(file string) bool {
	return Under(file, sandbox.Protected) || settings.MatchString(strings.ToLower(path.Base(file))) || len(repoguard.Misplaced([]string{file})) > 0
}

func (w Work) file(ctx context.Context, c gitx.Change, r *Report) error {
	var before, after string
	var err error
	if c.Status != 'A' {
		if before, err = w.Repo.Show(ctx, w.From, c.Path); err != nil {
			return err
		}
	}
	if c.Status != 'D' {
		if after, err = w.Repo.Show(ctx, w.Tree, c.Path); err != nil {
			return err
		}
	}
	if why := content(before, after); why != "" {
		r.Refusals = append(r.Refusals, c.Path+": "+why)
	}
	f := change{c.Path, c.Status, before, after}
	if w.Role == Tester {
		w.tester(f, r)
	} else {
		w.builder(f, r)
	}
	return nil
}

func content(before, after string) string {
	if len(after) > maxSize || strings.HasPrefix(after, "\x7fELF") {
		return "compiled or very large files do not belong in the project. Remove it"
	}
	old := map[string]bool{}
	for l := range strings.Lines(before) {
		old[l] = true
	}
	for l := range strings.Lines(after) {
		if !old[l] && silencer.MatchString(l) {
			return fmt.Sprintf("the comment %q would hide code from a check. Remove it and fix the cause", strings.TrimSpace(l))
		}
	}
	return ""
}

type change struct {
	path          string
	status        byte
	before, after string
}

func isTest(file string) bool { return strings.HasSuffix(file, "_test.go") }

func fixture(file string) bool { return slices.Contains(strings.Split(file, "/"), "testdata") }

func (w Work) builder(c change, r *Report) {
	switch {
	case IsAcceptance(c.path):
		r.Refusals = append(r.Refusals, c.path+": acceptance tests belong to another agent. Undo the change; if a test is wrong, say so in wrong_test")
	case fixture(c.path) && c.status != 'A':
		r.Refusals = append(r.Refusals, c.path+": this test data already existed. Undo the change")
	case isTest(c.path) && c.status != 'A':
		for _, name := range changedDecls(c) {
			r.Refusals = append(r.Refusals, fmt.Sprintf("%s: %s already existed before this task and cannot change. Undo it; if the spec makes it wrong, say so in wrong_test", c.path, name))
		}
	}
}

func (w Work) tester(c change, r *Report) {
	mine := IsAcceptance(c.path) && strings.HasPrefix(path.Base(c.path), "acceptance_"+w.Feature+"_")
	switch {
	case fixture(c.path) && c.status == 'A':
	case fixture(c.path):
		r.Earlier = append(r.Earlier, Decl{File: c.path})
	case isTest(c.path):
		w.testFile(c, mine, r)
	case c.status != 'A' || !strings.HasSuffix(c.path, ".go"):
		r.Refusals = append(r.Refusals, c.path+": you write only tests. Undo the change")
	default:
		if err := gosrc.Stub(c.path, c.after); err != nil {
			r.Refusals = append(r.Refusals, fmt.Sprintf("%s: outside the tests you may only add declarations whose functions have one return or one panic: %v", c.path, err))
		}
	}
}

// testFile lists the earlier tests that changed. Removing one is refused,
// except for the feature's own.
func (w Work) testFile(c change, mine bool, r *Report) {
	if IsAcceptance(c.path) && !mine && c.status == 'A' {
		r.Refusals = append(r.Refusals, fmt.Sprintf("%s: the acceptance tests of this feature go in %s", c.path, AcceptanceFile(w.Feature)))
	}
	if c.status == 'A' {
		return
	}
	after, _ := gosrc.Decls(c.path, c.after)
	for _, name := range changedDecls(c) {
		if strings.HasPrefix(name, "Test") {
			r.Edited = append(r.Edited, checks.Test{Dir: path.Dir(c.path), Name: name})
		}
		if mine {
			continue
		}
		r.Earlier = append(r.Earlier, Decl{c.path, name})
		if strings.HasPrefix(name, "Test") && after[name] == "" {
			r.Refusals = append(r.Refusals, fmt.Sprintf("%s: %s is an earlier test. Update it if the spec changes that behavior, but do not remove it", c.path, name))
		}
	}
}

// changedDecls names what the old file declared and the new one does not
// declare in the same way.
func changedDecls(c change) []string {
	before, err := gosrc.Decls(c.path, c.before)
	if err != nil {
		return []string{"the file"}
	}
	after, _ := gosrc.Decls(c.path, c.after) // unreadable means that everything changed
	var out []string
	for name, text := range before {
		if after[name] != text {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// Silences says whether a text has a comment that hides code from a check.
func Silences(text string) bool {
	for l := range strings.Lines(text) {
		if silencer.MatchString(l) {
			return true
		}
	}
	return false
}
