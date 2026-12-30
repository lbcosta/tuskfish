package flow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/agent"
	"github.com/lbcosta/tuskfish/internal/ask"
	"github.com/lbcosta/tuskfish/internal/checks"
	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/login"
	"github.com/lbcosta/tuskfish/internal/plan"
	"github.com/lbcosta/tuskfish/internal/sandbox"
	"github.com/lbcosta/tuskfish/internal/scaffold"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

// actors answers in place of the agents. Each function gets the agent's copy
// of the project and the request.
type actors map[string]func(dir, request string) any

func (actors) Image(_ context.Context, name string) (string, error) { return name, nil }
func (actors) EnsureNetwork(context.Context) error                  { return nil }
func (a actors) Run(ctx context.Context, b sandbox.Box) error {
	seen := map[string]bool{}
	for _, m := range b.Mounts {
		if seen[m.Path] {
			return fmt.Errorf("docker refuses to mount %s twice", m.Path)
		}
		seen[m.Path] = true
	}
	if b.Image == sandbox.Checks || b.Image == sandbox.Semgrep {
		return a.tool(ctx, b)
	}
	if b.Name == "interview" { // the maintainer talks, and nothing answers here
		if watch := a["watch"]; watch != nil {
			watch(strings.Join(b.Command, " "), "")
		}
		return nil
	}
	name, request := "", ""
	for i, arg := range b.Command {
		if arg == "--agent" {
			name = b.Command[i+1]
		}
	}
	if b.Stdin != nil {
		var in bytes.Buffer
		_, _ = in.ReadFrom(b.Stdin)
		request = in.String()
	} else {
		request = b.Command[2]
	}
	act := a[name]
	if watch := a["watch"]; watch != nil {
		watch(strings.Join(b.Command, " "), strings.Join(b.Sites, " "))
	}
	if act == nil {
		return errors.New("nobody plays " + name)
	}
	answer, _ := json.Marshal(act(b.Mounts[0].Host, request))
	out := map[string]any{"type": "result", "subtype": "success", "structured_output": json.RawMessage(answer), "modelUsage": map[string]any{"claude-opus-5-6": 1, "claude-sonnet-5-6": 1}}
	if b.Image == sandbox.Gemini {
		out = map[string]any{"type": "result", "status": "SUCCESS", "response": string(answer), "usage": map[string]int{}}
	}
	line, _ := json.Marshal(out)
	_, _ = b.Stdout.Write(append(line, '\n'))
	return nil
}

// tool runs the tests on this computer. The other tools have their own test,
// and here they answer what the case needs.
func (a actors) tool(ctx context.Context, b sandbox.Box) error {
	if b.Command[0] != "go" {
		if act := a[b.Command[0]]; act != nil {
			_, _ = b.Stdout.Write([]byte(act(b.Mounts[0].Host, "").(string)))
		}
		return nil
	}
	cmd := exec.CommandContext(ctx, "go", b.Command[1:]...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = b.Mounts[0].Host, b.Stdout, b.Stderr
	return cmd.Run()
}

type bench struct {
	*Flow
	pushes gitx.Repo
	calls  *[]string // to GitHub
	origin gitx.Repo
	t      *testing.T
	out    *bytes.Buffer
	cast   actors
	store  feature.Store
}

const goodSpec = `# Add

Goal: add numbers.

For the user: adding now works.

- US-01: As a person, I want to add.

## Out of scope

- Subtracting.

## Acceptance criteria

- AC-01 (US-01, functional): 1 and 2 give 3.
- AC-02 (US-01, functional): text gives "número inválido".
`

// none is an empty list in an agent's answer, where every field must be there.
var none = []string{}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func newBench(t *testing.T) *bench {
	t.Helper()
	t.Parallel()
	ctx, top := t.Context(), t.TempDir()
	origin, main := gitx.Repo{Dir: filepath.Join(top, "origin")}, gitx.Repo{Dir: filepath.Join(top, "app")}
	must(t, os.Mkdir(origin.Dir, 0o700))
	_, _, err := scaffold.Write(origin.Dir, scaffold.Project, scaffold.Values{Maintainer: "someone"})
	must(t, err)
	for name, text := range map[string]string{"constitution.md": "Be simple.\n", "go.mod": "module app\n\ngo 1.27\n", "app.go": stubCode, "app_test.go": oldTest, "specs/000-old/spec.md": "old\n"} {
		must(t, workspace.Write(origin.Dir, name, text))
	}
	_, err = origin.Git(ctx, "init", "-q", "-b", "main")
	must(t, err)
	_, err = origin.Commit(ctx, "chore: start", ".")
	must(t, err)
	_, err = origin.Git(ctx, "clone", "-q", origin.Dir, main.Dir)
	must(t, err)

	store, err := feature.NewStore(main, "someone", "app", filepath.Join(top, "state"))
	must(t, err)
	f, err := store.Create(ctx, "sum")
	must(t, err)
	cfg, err := config.Load(filepath.Join(f.Tree, config.File))
	must(t, err)
	logins := login.Store{Dir: filepath.Join(top, "logins")}
	must(t, logins.SaveClaude("sk-ant-"+"oat01-"+strings.Repeat("a", 30)))
	must(t, workspace.Write(top, "logins/gemini-home/.gemini/login", "x"))
	b := &bench{origin: origin, t: t, out: &bytes.Buffer{}, cast: actors{}, store: store}
	b.Flow = &Flow{Feature: f, Config: cfg, Out: b.out, Checks: checks.Checker{Containers: b.cast, Modules: filepath.Join(top, "modules")}, Agents: &agent.Runner{Containers: b.cast, Logins: logins, LogDir: filepath.Join(f.Dir, "sessions"), Record: f.Record}}
	b.writeSpec(goodSpec)
	b.cast["spec-reviewer"] = func(string, string) any { return specGaps{Blockers: []specGap{}, Notes: []note{}} }
	b.cast[""] = func(string, string) any { return answering() } // the settling session asks about everything
	b.cast["planner"] = func(string, string) any { return goodPlan() }
	b.cast["tester"] = func(dir, _ string) any { b.write(dir, testsFile, goodTests); return testsAnswer{} }
	b.cast["plan-reviewer"] = func(string, string) any { return analysis{[]analysisGap{}, []note{}} }
	b.cast["golangci-lint"] = func(string, string) any { return `{"Issues":[]}` }
	b.cast["semgrep"] = func(string, string) any { return `{"results":[]}` }
	b.cast["code-reviewer"] = func(string, string) any { return divergence{[]codeGap{}, []unasked{}, []note{}} }
	b.cast["standards-reviewer"] = func(string, string) any { return standards{[]point{}} }
	b.hub(filepath.Join(top, "hub"))
	b.cast["builder"] = func(dir, _ string) any {
		b.write(dir, "app.go", goodCode)
		return built{ExistingDefects: none, StillOpen: none, Subject: "feat: add numbers.", Report: "Done."}
	}
	return b
}

const (
	testsFile = "acceptance_001_test.go"
	goodTests = `package app

import "testing"

func TestF001AC01Sum(t *testing.T) {
	if v, _ := Sum("1", "2"); v != 3 {
		t.Error(v)
	}
}

func TestF001AC02Text(t *testing.T) {
	if _, err := Sum("x", "2"); err == nil || err.Error() != "número inválido" {
		t.Error(err)
	}
}
`
	stubCode = "package app\n\nfunc Sum(a, b string) (int, error) { return 0, nil }\n"
	goodCode = `package app

import (
	"errors"
	"strconv"
)

func Sum(a, b string) (int, error) {
	x, err := strconv.Atoi(a)
	y, other := strconv.Atoi(b)
	if err != nil || other != nil {
		return 0, errors.New("número inválido")
	}
	return x + y, nil
}
`
)

func (b *bench) write(dir, name, text string) {
	b.t.Helper()
	must(b.t, workspace.Write(dir, name, text))
}

func (b *bench) log() string {
	b.t.Helper()
	out, err := b.Feature.Repo().Git(b.t.Context(), "log", "--reverse", "--format=%s")
	must(b.t, err)
	return out
}

func (b *bench) writeSpec(text string) {
	b.t.Helper()
	must(b.t, workspace.Write(b.Feature.Tree, b.Feature.Spec(), text))
}

func (b *bench) answers(lines ...string) {
	b.Ask = ask.New(strings.NewReader(strings.Join(lines, "\n")+"\n"), b.out)
}

func (b *bench) wantStop(err error, reason, next string) {
	b.t.Helper()
	var s Stop
	if !errors.As(err, &s) || !strings.Contains(s.Reason, reason) || !strings.Contains(s.Next, next) {
		b.t.Fatalf("want a stop about %q leading to %q, got: %v", reason, next, err)
	}
}

func (b *bench) approveSpec() {
	b.t.Helper()
	must(b.t, b.Check(b.t.Context(), false))
	b.answers("yes")
	must(b.t, b.Approve(b.t.Context()))
}

func goodPlan() plan.Plan {
	return plan.Plan{
		OldVersionReads: "no data change",
		Approach:        "One function.", Summary: "One function.",
		Seams:    []plan.Seam{{ID: "SEAM-01", Interface: "func Sum(a, b string) (int, error)", Files: []string{"app.go"}}},
		Criteria: []plan.Row{{Criterion: "AC-01", Seam: "SEAM-01", DependsOn: []string{}}, {Criterion: "AC-02", Seam: "SEAM-01", DependsOn: []string{}}},
		Upkeep:   []plan.Upkeep{}, Packages: []plan.Package{}, MCPs: []string{}, TieBreaks: []plan.TieBreak{}, Contracts: []plan.File{}, ADRs: []plan.ADR{},
		Designs: []plan.Design{}, Notes: []plan.Answer{}, HardToUndo: []string{}, Lookups: []plan.Lookup{},
		ExistingDefects: none, LeftOut: none,
	}
}

func TestSpecIsCheckedBeforeAnyAgent(t *testing.T) {
	b := newBench(t)
	b.cast["spec-reviewer"] = func(string, string) any { t.Error("called for a spec the script refused"); return nil }
	b.writeSpec(strings.Replace(goodSpec, "Goal:", "Aim:", 1))
	b.wantStop(b.Check(t.Context(), false), "Goal", "chat")
	b.wantStop(b.Approve(t.Context()), "has not passed", "check")
}

func TestGapsGoBackToTheInterviewUntilTheLimit(t *testing.T) {
	b := newBench(t)
	b.cast["spec-reviewer"] = func(dir, request string) any {
		if !strings.Contains(request, "a constraint about what the application does that no acceptance criterion exercises") {
			t.Error("a promise that no test would check must be a blocker")
		}
		for name, want := range map[string]bool{b.Feature.Spec(): true, "app.go": true, "constitution.md": true, "specs/000-old/spec.md": false, ".claude/settings.json": false} {
			if _, err := workspace.Read(dir, name); (err == nil) != want {
				t.Errorf("%s in the reviewer's copy: %v", name, err)
			}
		}
		return specGaps{Blockers: []specGap{{Criterion: "AC-01", Problem: "And negative numbers?", Suggestion: "Accept."}}, Notes: []note{}}
	}
	b.wantStop(b.Check(t.Context(), false), "negative", "chat")
	review, err := workspace.Read(ReviewDir(b.Feature), "spec.md")
	if err != nil || !strings.Contains(review, "negative") {
		t.Error(review, err)
	}
	b.writeSpec(goodSpec + "\nchanged\n")
	must(t, b.Check(t.Context(), false)) // second and last round: now it is the maintainer's call
	b.cast["spec-reviewer"] = nil
	b.writeSpec(goodSpec + "\nchanged again\n")
	must(t, b.Check(t.Context(), false))
	b.answers("no")
	b.wantStop(b.Approve(t.Context()), "not approved", "chat")
	if !strings.Contains(b.out.String(), "Do you approve it anyway?") {
		t.Error("open gaps must appear in the question")
	}
}

func TestDrawnFeatureSkipsTheReader(t *testing.T) {
	b := newBench(t)
	b.cast["spec-reviewer"] = nil
	must(t, b.Check(t.Context(), true))
	b.answers("yes")
	must(t, b.Approve(t.Context()))
}

func TestChangedSpecLosesTheApproval(t *testing.T) {
	b := newBench(t)
	b.wantStop(b.Run(t.Context()), "is not approved", "check")
	b.approveSpec()
	b.writeSpec(goodSpec + "\nmore\n")
	b.wantStop(b.Run(t.Context()), "changed", "check")
	b.wantStop(b.Approve(t.Context()), "has not passed", "check")
}

func TestPlanGoesOnByItself(t *testing.T) {
	b := newBench(t)
	b.approveSpec()
	round := 0
	b.cast["planner"] = func(_, request string) any {
		round++
		p := goodPlan()
		if round == 1 {
			p.Criteria = p.Criteria[:1]
		} else if !strings.Contains(request, "AC-02 has no row") {
			t.Error("the second round must know why the first was refused")
		}
		if !strings.Contains(request, "Be simple.") {
			t.Error("the constitution must be in the request")
		}
		if !strings.Contains(request, `<file name="GLOSSARY.md">`) {
			t.Error("the glossary must be in the request")
		}
		return p
	}
	must(t, b.Run(t.Context()))
	if len(b.Feature.Tasks) != 1 || round != 2 {
		t.Error(b.Feature.Tasks, round)
	}
	if text, err := workspace.Read(b.Feature.Tree, b.Feature.Folder()+"/tasks.md"); err != nil || !strings.Contains(text, "AC-01, AC-02") {
		t.Error(text, err)
	}
	must(t, b.Run(t.Context())) // resumes without a new plan
	if round != 2 {
		t.Error("the plan was asked again")
	}
	log, _ := b.Feature.Repo().Git(t.Context(), "log", "--format=%an %s")
	if strings.Count(log, "tuskfish ") != 5 {
		t.Error(log)
	}
}

func TestPlanThatNeedsTheMaintainer(t *testing.T) {
	b := newBench(t)
	b.approveSpec()
	b.cast["planner"] = func(_, request string) any {
		p := goodPlan()
		p.DataModel, p.OldVersionReads = "A table.", "no"
		if strings.Contains(request, "no database") {
			p.DataModel, p.ADRs = "", []plan.ADR{{Title: "Keep a file", Content: "Because."}}
		}
		return p
	}
	b.wantStop(b.Run(t.Context()), "changes the stored data", "approve")
	b.answers("no", "no database", "")
	b.wantStop(b.Approve(t.Context()), "refused", "run")
	b.wantStop(b.Run(t.Context()), "Keep a file", "approve")
	if _, err := workspace.Read(b.Feature.Tree, b.Feature.Folder()+"/data-model.md"); err == nil {
		t.Error("a file of the refused plan is still there")
	}
	b.answers("yes")
	must(t, b.Approve(t.Context()))
	must(t, b.Run(t.Context()))
	if !strings.Contains(b.out.String(), "file://"+b.Feature.Tree) {
		t.Error("the approval must link to the whole plan")
	}
}

func TestForeignChangesStopTheRun(t *testing.T) {
	b := newBench(t)
	b.approveSpec()
	must(t, workspace.Write(b.Feature.Tree, "app.go", "package other\n"))
	b.wantStop(b.Run(t.Context()), "There are changes made outside", "run")
	_, err := b.Feature.Repo().Git(t.Context(), "-c", "user.name=x", "-c", "user.email=x@localhost", "commit", "-qam", "x")
	must(t, err)
	b.wantStop(b.Run(t.Context()), "did not make", "run")
}

func TestDraftOfTheConstitution(t *testing.T) {
	b := newBench(t)
	d := Draft{Dir: filepath.Join(t.TempDir(), "constitution")}
	repo := b.Feature.Repo()
	args, err := d.begin(t.Context(), repo)
	if err != nil || args[0] != "/tuskfish:constitution" {
		t.Fatal(args, err)
	}
	must(t, workspace.Write(d.Work(), "constitution.md", "draft"))
	must(t, workspace.Write(d.home(), ".claude/projects/work/one.jsonl", "{}"))
	if args, err = d.begin(t.Context(), repo); err != nil || args[0] != "--continue" {
		t.Error(args, err)
	}
	if text, _ := workspace.Read(d.Work(), "constitution.md"); text != "draft" {
		t.Error("going back must keep the text:", text)
	}
	must(t, d.Discard())
	if _, err = d.begin(t.Context(), repo); err != nil {
		t.Error(err)
	}
	if text, _ := workspace.Read(d.Work(), "constitution.md"); text != "Be simple.\n" {
		t.Error("a new interview starts from the project:", text)
	}
}

func TestConstitutionKeepsOnlyItsFiles(t *testing.T) {
	before, after := t.TempDir(), t.TempDir()
	if _, err := constitutionFiles(before, after); err == nil {
		t.Error("an interview without a constitution is not finished")
	}
	for name, text := range map[string]string{"constitution.md": "new", "docs/adr/0001-x.md": "a", "app.go": "sneaky"} {
		must(t, workspace.Write(after, name, text))
	}
	must(t, workspace.Write(before, "constitution.md", "old"))
	got, err := constitutionFiles(before, after)
	if err != nil || strings.Join(got, " ") != "constitution.md docs/adr/0001-x.md" {
		t.Error(got, err)
	}
}
