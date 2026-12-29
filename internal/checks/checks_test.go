package checks

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/sandbox"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

// here runs the commands on this computer, without a container.
type here struct{ boxes *[]sandbox.Box }

func (here) Image(_ context.Context, name string) (string, error) { return name, nil }

func (h here) Run(ctx context.Context, b sandbox.Box) error {
	*h.boxes = append(*h.boxes, b)
	cmd := exec.CommandContext(ctx, b.Command[0], b.Command[1:]...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = b.Mounts[0].Host, b.Stdout, b.Stderr
	cmd.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off")
	return cmd.Run()
}

func project(t *testing.T, files map[string]string) (Checker, string, *[]sandbox.Box) {
	t.Helper()
	dir, boxes := t.TempDir(), &[]sandbox.Box{}
	for f, text := range files {
		if err := workspace.Write(dir, f, text); err != nil {
			t.Fatal(err)
		}
	}
	return Checker{Containers: here{boxes}, Modules: t.TempDir()}, dir, boxes
}

const header = "import \"testing\"\n\n"

func TestResultsOfARun(t *testing.T) {
	c, dir, boxes := project(t, map[string]string{
		"go.mod":        "module example.com/app\n\ngo 1.27\n",
		"a_test.go":     "package app\n" + header + "func TestOK(t *testing.T) { t.Run(\"one\", func(t *testing.T) { t.Skip() }) }\nfunc TestBad(t *testing.T) { t.Run(\"two\", func(t *testing.T) { t.Error(\"wrong total\") }) }\n",
		"b/b_test.go":   "package b\n" + header + "func TestB(t *testing.T) { missing() }\n",
		"c/c_test.go":   "package c\n" + header + "func TestMain(m *testing.M) { panic(\"early\") }\nfunc TestC(t *testing.T) {}\n",
		"d/d.go":        "package d\n\nvar x int = \"text\"\n",
		"e/e/e_test.go": "package e\n" + header + "func TestE(t *testing.T) {}\n",
	})
	r, err := c.Tests(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(r.Status); got != "map[TestBad:fail TestBad/two:fail TestOK:pass TestOK/one:skip e/e: TestE:pass]" {
		t.Error(got)
	}
	if fmt.Sprint(r.Failed()) != "[TestBad]" || !strings.Contains(r.Log(Test{".", "TestBad"}), "wrong total") {
		t.Error(r.Failed(), r.Log(Test{".", "TestBad"}))
	}
	if len(r.Broken) != 3 || !strings.Contains(r.Broken["b"], "undefined: missing") || !strings.Contains(r.Broken["c"], "early") || !strings.Contains(r.Broken["d"], "cannot use") {
		t.Errorf("%q", r.Broken)
	}
	if b := (*boxes)[0]; b.Net != sandbox.Offline || !b.Mounts[0].ReadOnly || !b.Mounts[1].ReadOnly {
		t.Errorf("the project's code must run without network and without writing: %+v", b)
	}
}

func TestBrokenModuleIsNotAPass(t *testing.T) {
	c, dir, _ := project(t, map[string]string{"go.mod": "module app\n\ngo 1.27\n\nnonsense\n"})
	if r, err := c.Tests(t.Context(), dir); err != nil || len(r.Broken) == 0 {
		t.Error(r, err)
	}
	if _, err := c.Tests(t.Context(), t.TempDir()); err == nil {
		t.Error("a project without go.mod must be refused")
	}
}

func TestDockerFailureIsNotATestFailure(t *testing.T) {
	err := exec.Command("sh", "-c", "exit 125").Run()
	if _, _, got := exitCode(err, "go", "no such image"); got == nil || !strings.Contains(got.Error(), "no such image") {
		t.Error(got)
	}
	if code, _, got := exitCode(exec.Command("sh", "-c", "exit 1").Run(), "go", ""); got != nil || code != 1 {
		t.Error(code, got)
	}
}

func TestNothingToDownload(t *testing.T) {
	c, _, boxes := project(t, nil)
	mod, sum, err := c.Download(t.Context(), "module app\n", "")
	if err != nil || mod != "module app\n" || sum != "" || len(*boxes) > 0 {
		t.Error(mod, sum, err, *boxes)
	}
}

func TestDirect(t *testing.T) {
	in := "module app\n\nrequire (\n\ta.com/b v1.0.0 // indirect\n\tc.com/d v1.0.0 // indirect\n)\n"
	if got := direct(in, []string{"a.com/b@v1.0.0"}); got != strings.Replace(in, " // indirect", "", 1) {
		t.Error(got)
	}
	if got := direct("require a.com/b v1.0.0 // indirect", []string{"a.com/b@v1.0.0"}); got != "require a.com/b v1.0.0" {
		t.Error(got)
	}
}

func TestFreshIgnoresLines(t *testing.T) {
	a, b := Finding{File: "a.go", Line: 1, Rule: "r", Text: "x"}, Finding{File: "a.go", Line: 9, Rule: "r", Text: "x"}
	if got := Fresh([]Finding{a}, []Finding{b}); len(got) != 0 {
		t.Error(got)
	}
	if got := Fresh([]Finding{a}, []Finding{a, b}); len(got) != 1 || got[0] != b {
		t.Error(got)
	}
}

func TestVulnerabilities(t *testing.T) {
	stream := `{"config":{}}
{"osv":{"id":"GO-1","summary":"Bad parser"}}
{"osv":{"id":"GO-2","summary":"Unused flaw"}}
{"finding":{"osv":"GO-1","fixed_version":"v1.2.0","trace":[{"module":"a.b/c","version":"v1.0.0"}]}}
{"finding":{"osv":"GO-1","fixed_version":"v1.2.0","trace":[{"module":"a.b/c","version":"v1.0.0","function":"Parse"}]}}
{"finding":{"osv":"GO-2","trace":[{"module":"a.b/d","version":"v1.0.0"}]}}`
	got, err := vulnerabilities(strings.NewReader(stream))
	if err != nil || len(got) != 2 || !got[0].Serious || got[1].Serious || got[0].String() != "a.b/c v1.0.0: Bad parser. Fixed in v1.2.0 (GO-1)" {
		t.Error(got, err)
	}
	if _, err := vulnerabilities(strings.NewReader("oops")); err == nil {
		t.Error("an answer nobody understands is not a clean one")
	}
}
