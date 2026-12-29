package checks

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/lbcosta/tuskfish/internal/gosrc"
	"github.com/lbcosta/tuskfish/internal/sandbox"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

// Test names one test or subtest.
type Test struct {
	Dir  string // package folder, "." for the root
	Name string // TestX or TestX/case
}

func (t Test) String() string {
	if t.Dir == "." {
		return t.Name
	}
	return t.Dir + ": " + t.Name
}

// Top is the test function that holds a subtest.
func (t Test) Top() Test {
	name, _, _ := strings.Cut(t.Name, "/")
	return Test{t.Dir, name}
}

// Results is one run of the whole test suite.
type Results struct {
	Status map[Test]string   // pass, fail or skip
	Output map[Test]string   // what each test printed
	Broken map[string]string // packages that failed outside a test, such as a build error, and why
}

// Failed lists the test functions that failed, without their subtests.
func (r Results) Failed() []Test {
	var out []Test
	for t, s := range r.Status {
		if s == "fail" && t == t.Top() {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, compare)
	return out
}

func compare(a, b Test) int {
	return cmp.Or(cmp.Compare(a.Dir, b.Dir), cmp.Compare(a.Name, b.Name))
}

// Sorted returns every test in a stable order.
func (r Results) Sorted() []Test { return slices.SortedFunc(maps.Keys(r.Status), compare) }

// Log joins the output of a test function and of its subtests.
func (r Results) Log(top Test) string {
	var b strings.Builder
	for _, t := range r.Sorted() {
		if t.Top() == top {
			b.WriteString(r.Output[t])
		}
	}
	return tail(b.String(), 4000)
}

// Tests runs every test of the project in dir.
func (c Checker) Tests(ctx context.Context, dir string) (Results, error) {
	gomod, err := workspace.Read(dir, "go.mod")
	if err != nil {
		return Results{}, fmt.Errorf("this version only tests Go projects: %w", err)
	}
	module, err := gosrc.Module(gomod)
	if err != nil {
		return Results{}, err
	}
	var out bytes.Buffer
	code, msg, err := c.run(ctx, dir, &out, "go", "test", "-json", "-count=1", "-timeout=5m", "./...")
	if errors.Is(err, sandbox.ErrTimeout) {
		return Results{Broken: map[string]string{"./...": "the tests did not finish in " + limit.String()}}, nil
	}
	if err != nil {
		return Results{}, err
	}
	r := read(out.Bytes(), module)
	if code != 0 && len(r.Broken) == 0 && len(r.Failed()) == 0 {
		r.Broken["./..."] = tail(msg+out.String(), 4000)
	}
	return r, nil
}

type event struct {
	Action, Package, Test, Output, ImportPath, FailedBuild string
}

// reader gathers the events of `go test -json`.
type reader struct {
	Results
	module           string
	builds, packages map[string]string // output outside any test
	failed           []event           // packages
}

func read(stream []byte, module string) Results {
	r := reader{Results{map[Test]string{}, map[Test]string{}, map[string]string{}}, module, map[string]string{}, map[string]string{}, nil}
	sc := bufio.NewScanner(bytes.NewReader(stream))
	sc.Buffer(nil, 64<<20)
	for sc.Scan() {
		var e event
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		if e.Test == "" {
			r.outside(e)
		} else {
			r.inside(e)
		}
	}
	for _, e := range r.failed {
		dir := folder(e.Package, module)
		if !slices.ContainsFunc(r.Failed(), func(t Test) bool { return t.Dir == dir }) {
			r.Broken[dir] = tail(r.builds[e.FailedBuild]+r.packages[e.Package], 4000)
		}
	}
	return r.Results
}

func (r *reader) outside(e event) {
	switch e.Action {
	case "build-output":
		r.builds[e.ImportPath] += e.Output
	case "output":
		r.packages[e.Package] += e.Output
	case "fail":
		r.failed = append(r.failed, e)
	}
}

func (r *reader) inside(e event) {
	t := Test{folder(e.Package, r.module), e.Test}
	switch e.Action {
	case "output":
		r.Output[t] += e.Output
	case "pass", "fail", "skip":
		r.Status[t] = e.Action
	}
}

func folder(pkg, module string) string {
	if pkg == module {
		return "."
	}
	return strings.TrimPrefix(pkg, module+"/")
}
