package flow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/agent"
	"github.com/lbcosta/tuskfish/internal/ask"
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
func (a actors) Run(_ context.Context, b sandbox.Box) error {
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

type bench struct {
	*Flow
	t     *testing.T
	out   *bytes.Buffer
	cast  actors
	store feature.Store
}

const goodSpec = `# Somar

Objetivo: somar números.

Para o usuário: agora dá para somar.

- US-01: Como pessoa, quero somar.

- AC-01 (US-01, funcional): 1 e 2 dão 3.
- AC-02 (US-01, funcional): texto dá "número inválido".
`

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func newBench(t *testing.T) *bench {
	t.Helper()
	ctx, top := t.Context(), t.TempDir()
	origin, main := gitx.Repo{Dir: filepath.Join(top, "origin")}, gitx.Repo{Dir: filepath.Join(top, "app")}
	must(t, os.Mkdir(origin.Dir, 0o700))
	_, _, err := scaffold.Write(origin.Dir, scaffold.Project, scaffold.Values{Maintainer: "someone"})
	must(t, err)
	for name, text := range map[string]string{"constitution.md": "Be simple.\n", "go.mod": "module app\n\ngo 1.27\n", "app.go": "package app\n", "specs/000-old/spec.md": "old\n"} {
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
	b := &bench{t: t, out: &bytes.Buffer{}, cast: actors{}, store: store}
	b.Flow = &Flow{Feature: f, Config: cfg, Out: b.out, Agents: &agent.Runner{Containers: b.cast, Logins: logins, LogDir: filepath.Join(f.Dir, "sessions"), Record: f.Record}}
	b.writeSpec(goodSpec)
	b.cast["goldfish-spec"] = func(string, string) any { return specGaps{Blockers: []specGap{}, Observations: []string{}} }
	return b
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
	b.answers("sim")
	must(b.t, b.Approve(b.t.Context()))
}

func goodPlan() plan.Plan {
	return plan.Plan{
		Approach: "One function.", SummaryPT: "Uma função.",
		Seams:    []plan.Seam{{ID: "SEAM-01", Interface: "func Sum(a, b string) (int, error)", Files: []string{"app.go"}}},
		Criteria: []plan.Row{{Criterion: "AC-01", Seam: "SEAM-01", DependsOn: []string{}}, {Criterion: "AC-02", Seam: "SEAM-01", DependsOn: []string{}}},
		Upkeep:   []plan.Upkeep{}, Packages: []plan.Package{}, MCPs: []string{}, TieBreaks: []plan.TieBreak{}, Contracts: []plan.File{}, ADRs: []plan.ADR{},
	}
}

func TestSpecIsCheckedBeforeAnyAgent(t *testing.T) {
	b := newBench(t)
	b.cast["goldfish-spec"] = func(string, string) any { t.Error("called for a spec the script refused"); return nil }
	b.writeSpec(strings.Replace(goodSpec, "Objetivo:", "Meta:", 1))
	b.wantStop(b.Check(t.Context(), false), "Objetivo", "chat")
	b.wantStop(b.Approve(t.Context()), "não passou", "check")
}

func TestGapsGoBackToTheInterviewUntilTheLimit(t *testing.T) {
	b := newBench(t)
	b.cast["goldfish-spec"] = func(dir, _ string) any {
		for name, want := range map[string]bool{b.Feature.Spec(): true, "app.go": true, "constitution.md": true, "specs/000-old/spec.md": false, ".claude/settings.json": false} {
			if _, err := workspace.Read(dir, name); (err == nil) != want {
				t.Errorf("%s in the reviewer's copy: %v", name, err)
			}
		}
		return specGaps{Blockers: []specGap{{"AC-01", "E números negativos?", "Aceitar."}}, Observations: []string{}}
	}
	b.wantStop(b.Check(t.Context(), false), "negativos", "chat")
	review, err := workspace.Read(ReviewDir(b.Feature), "spec.md")
	if err != nil || !strings.Contains(review, "negativos") {
		t.Error(review, err)
	}
	b.writeSpec(goodSpec + "\nmudou\n")
	must(t, b.Check(t.Context(), false)) // second and last round: now it is the maintainer's call
	b.cast["goldfish-spec"] = nil
	b.writeSpec(goodSpec + "\nmudou de novo\n")
	must(t, b.Check(t.Context(), false))
	b.answers("não")
	b.wantStop(b.Approve(t.Context()), "não aprovada", "chat")
	if !strings.Contains(b.out.String(), "Aprova mesmo assim?") {
		t.Error("open gaps must appear in the question")
	}
}

func TestDrawnFeatureSkipsTheReader(t *testing.T) {
	b := newBench(t)
	b.cast["goldfish-spec"] = nil
	must(t, b.Check(t.Context(), true))
	b.answers("sim")
	must(t, b.Approve(t.Context()))
}

func TestChangedSpecLosesTheApproval(t *testing.T) {
	b := newBench(t)
	b.wantStop(b.Run(t.Context()), "não está aprovada", "check")
	b.approveSpec()
	b.writeSpec(goodSpec + "\nmais\n")
	b.wantStop(b.Run(t.Context()), "mudou", "check")
	b.wantStop(b.Approve(t.Context()), "não passou", "check")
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
	if strings.Count(log, "tuskfish docs:") != 2 {
		t.Error(log)
	}
}

func TestPlanThatNeedsTheMaintainer(t *testing.T) {
	b := newBench(t)
	b.approveSpec()
	b.cast["planner"] = func(_, request string) any {
		p := goodPlan()
		p.DataModel = "A table."
		if strings.Contains(request, "sem banco") {
			p.DataModel, p.ADRs = "", []plan.ADR{{Title: "Keep a file", Content: "Because."}}
		}
		return p
	}
	b.wantStop(b.Run(t.Context()), "muda os dados", "approve")
	b.answers("não", "sem banco", "")
	b.wantStop(b.Approve(t.Context()), "recusado", "run")
	b.wantStop(b.Run(t.Context()), "Keep a file", "approve")
	if _, err := workspace.Read(b.Feature.Tree, b.Feature.Folder()+"/data-model.md"); err == nil {
		t.Error("a file of the refused plan is still there")
	}
	b.answers("sim")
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
	b.wantStop(b.Run(t.Context()), "Há mudança fora", "run")
	_, err := b.Feature.Repo().Git(t.Context(), "-c", "user.name=x", "-c", "user.email=x@localhost", "commit", "-qam", "x")
	must(t, err)
	b.wantStop(b.Run(t.Context()), "não fez", "run")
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
