package flow

import (
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/plan"
	"github.com/lbcosta/tuskfish/internal/sites"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

func (b *bench) file(name, text string) {
	b.t.Helper()
	must(b.t, workspace.Write(b.Feature.Tree, name, text))
}

func (b *bench) missing(name string) {
	b.t.Helper()
	if _, err := workspace.Read(b.Feature.Tree, name); err == nil {
		b.t.Error(name, "is still there")
	}
}

func oneGap(settled string) specGaps {
	return specGaps{Changes: "Two numbers are added.", Blockers: []specGap{{Criterion: "AC-01", Problem: "And negative numbers?", Suggestion: "Accept.", Settled: settled}}, Notes: []note{}}
}

func TestWhatTheReaderUnderstoodIsShown(t *testing.T) {
	b := newBench(t)
	b.cast["spec-reviewer"] = func(string, string) any { return oneGap("") }
	b.wantStop(b.Check(t.Context(), false), "GAP-01 (AC-01)", "chat")
	review, _ := workspace.Read(ReviewDir(b.Feature), "spec.md")
	for who, text := range map[string]string{"the maintainer": b.out.String(), "the interview": review} {
		if !strings.Contains(text, "Two numbers are added.") {
			t.Errorf("%s did not see it:\n%s", who, text)
		}
	}
}

func TestContestNeedsProofTheReaderHad(t *testing.T) {
	b := newBench(t)
	b.cast["spec-reviewer"] = func(string, string) any { return oneGap("") }
	b.wantStop(b.Check(t.Context(), false), "negative", "chat")
	for text, want := range map[string]string{
		`- GAP-01: constitution.md: "Be complex."`:                                       "are not in constitution.md",
		`- GAP-01: .claude/settings.json: "{"`:                                           "did not have that file",
		`- GAP-01: ../../secret: "x"`:                                                    "did not have that file",
		`- GAP-02: constitution.md: "Be simple."`:                                        "not an open gap",
		`- GAP-01: it was intentional`:                                                   "must have the form",
		"- GAP-01: constitution.md: \"Be simple.\"\n- GAP-01: constitution.md: \"Be\"\n": "appears twice",
	} {
		b.file(b.contestedFile(), text)
		b.wantStop(b.Check(t.Context(), false), want, "chat")
	}
}

func TestContestedGapDoesNotComeBack(t *testing.T) {
	b := newBench(t)
	b.Config.Goldfish.MaxRounds = 9
	calls := 0
	b.cast["spec-reviewer"] = func(_, request string) any {
		calls++
		if calls == 1 {
			return oneGap("")
		}
		if !strings.Contains(request, "GAP-01 (AC-01): And negative numbers?") || !strings.Contains(request, `constitution.md: "Be simple."`) {
			t.Error("the reader must know what was settled, and the proof:", request)
		}
		return oneGap("GAP-01")
	}
	b.wantStop(b.Check(t.Context(), false), "negative", "chat")

	b.file(b.contestedFile(), `- GAP-01: constitution.md: "Be   simple."`)
	b.answers("yes")
	b.wantStop(b.Approve(t.Context()), "has not passed", "check")
	b.answers("no")
	b.wantStop(b.Check(t.Context(), false), "already refused a contest", "chat")
	b.missing(b.contestedFile())

	b.file(b.contestedFile(), `- GAP-01: constitution.md: "Be simple."`)
	b.answers("yes")
	must(t, b.Check(t.Context(), false))
	if calls != 1 {
		t.Error("the text did not change, so nobody needs to read it again")
	}
	b.writeSpec(goodSpec + "\nchanged\n")
	must(t, b.Check(t.Context(), false))
	if calls != 2 || len(b.Feature.SpecReview.Blockers) != 0 {
		t.Error(calls, b.Feature.SpecReview.Blockers)
	}
}

func TestSettledFallsWithItsProof(t *testing.T) {
	b := newBench(t)
	b.Config.Goldfish.MaxRounds = 9
	b.cast["spec-reviewer"] = func(string, string) any { return oneGap("GAP-01") }
	b.wantStop(b.Check(t.Context(), false), "negative", "chat")
	b.file(b.contestedFile(), "- GAP-01: "+b.Feature.Spec()+`: "1 and 2 give 3"`)
	b.answers("yes")
	must(t, b.Check(t.Context(), false))
	b.writeSpec(strings.Replace(goodSpec, "1 and 2 give 3", "2 and 2 give 4", 1))
	b.wantStop(b.Check(t.Context(), false), "GAP-02", "chat")
}

func TestGlossaryArrivesWithTheSpec(t *testing.T) {
	b := newBench(t)
	term := "**Sum** (screen: \"Soma\"): Two numbers together.\n"
	b.file(glossary, "# Glossary\n\n"+term)
	b.cast["spec-reviewer"] = func(dir, _ string) any {
		if text, err := workspace.Read(dir, glossary); err != nil || !strings.Contains(text, term) {
			t.Error("the reader needs the new terms:", text, err)
		}
		return specGaps{Blockers: []specGap{}, Notes: []note{}}
	}
	b.approveSpec()
	if !strings.Contains(b.out.String(), "changes the project's glossary") {
		t.Error("the maintainer approves the terms too")
	}
	must(t, b.clean(t.Context()))
	b.file(glossary, "# Glossary\n")
	b.wantStop(b.Run(t.Context()), "changed after the approval", "check")
}

func answered(followed bool) plan.Plan {
	p := goodPlan()
	p.Notes = []plan.Answer{{Note: "NOTE-01", Followed: followed, Reason: "Two files are safer.", Text: ""}}
	return p
}

func TestTechnicalNotesLiveUntilThePlanIsDecided(t *testing.T) {
	b := newBench(t)
	b.file(b.notesPath(), "loose text\n")
	b.wantStop(b.Check(t.Context(), false), "NOTE-01: text", "chat")
	b.file(b.notesPath(), "- NOTE-01: Keep one file.\n")
	b.approveSpec()
	b.cast["planner"] = func(dir, request string) any {
		if _, err := workspace.Read(dir, b.notesPath()); err != nil || !strings.Contains(request, "NOTE-01: Keep one file.") {
			t.Error("the Planner must see the notes:", err)
		}
		p := answered(false)
		if !strings.Contains(request, "keep a table") {
			p.DataModel, p.OldVersionReads = "A table.", "no"
		}
		return p
	}
	b.wantStop(b.Run(t.Context()), "stored data", "approve")
	b.answers("no", "do not keep a table", "")
	b.wantStop(b.Approve(t.Context()), "refused", "run")
	if !strings.Contains(b.out.String(), "Keep one file. Reason: Two files are safer.") {
		t.Error("a refused note must appear in the terminal:", b.out)
	}
	if _, err := workspace.Read(b.Feature.Tree, b.notesPath()); err != nil {
		t.Error("the notes must wait for the next plan:", err)
	}
	must(t, b.Run(t.Context()))
	b.missing(b.notesPath())
	text, err := workspace.Read(b.Feature.Tree, b.Feature.Folder()+"/plan.md")
	if err != nil || !strings.Contains(text, "NOTE-01 (refused): Keep one file.") {
		t.Error(text, err)
	}
	must(t, b.clean(t.Context()))

	// A later interview brings another note: the plan is made again.
	b.file(b.notesPath(), "- NOTE-01: Use two files.\n")
	b.cast["planner"] = func(string, string) any { return answered(true) }
	must(t, b.Run(t.Context()))
	if got := b.Feature.Plan.Notes[0].Text; got != "Use two files." {
		t.Error(got)
	}
}

func TestWideChangeStopsTheFeature(t *testing.T) {
	b := newBench(t)
	b.approveSpec()
	b.cast["planner"] = func(_, request string) any {
		p := goodPlan()
		if !strings.Contains(request, "keep int") {
			p.WideChange = "Replace int by Amount everywhere."
		}
		return p
	}
	b.wantStop(b.Run(t.Context()), "pull request of its own", "approve")
	b.answers("keep int", "")
	b.wantStop(b.Approve(t.Context()), "refused", "run")
	must(t, b.Run(t.Context()))
}

func TestResearchOnlyOnSitesTheMaintainerAllowed(t *testing.T) {
	b := newBench(t)
	b.approveSpec()
	round := 0
	b.cast["planner"] = func(_, request string) any {
		round++
		p := goodPlan()
		switch round {
		case 1:
			if !strings.Contains(request, "Sites you can open: none.") {
				t.Error(request)
			}
			return plan.Plan{
				Seams: []plan.Seam{}, Designs: []plan.Design{}, Notes: []plan.Answer{}, Criteria: []plan.Row{}, Upkeep: []plan.Upkeep{}, Packages: []plan.Package{}, MCPs: []string{},
				TieBreaks: []plan.TieBreak{}, Contracts: []plan.File{}, ADRs: []plan.ADR{}, HardToUndo: []string{}, OldVersionReads: "no data change", ExistingDefects: none, LeftOut: none,
				Lookups: []plan.Lookup{{Question: "How does rounding work?", Sites: []plan.Site{{Host: "go.dev", Why: "the language"}, {Host: "blog.example", Why: "a blog"}}}},
			}
		case 2:
			p.Research = "Rounds to even (https://blog.example/x)."
		case 3:
			if !strings.Contains(request, "blog.example, which is not in the list") {
				t.Error(request)
			}
			p.Research = "Rounds to even (https://go.dev/ref/spec)."
		}
		for _, want := range []string{"Sites you can open: go.dev.", "refused: blog.example", "How does rounding work?"} {
			if !strings.Contains(request, want) {
				t.Errorf("the request lacks %q:\n%s", want, request)
			}
		}
		return p
	}
	command, reach := "", ""
	b.cast["watch"] = func(c, s string) any {
		if strings.Contains(c, "--agent planner") {
			command, reach = c, s
		}
		return nil
	}
	b.wantStop(b.Run(t.Context()), "How does rounding work? (go.dev, blog.example)", "approve")
	b.wantStop(b.Run(t.Context()), "How does rounding work?", "approve")
	if strings.Contains(command, "WebFetch") || strings.Contains(command, "WebSearch") || reach != "" {
		t.Error("without a list there is no web:", command, reach)
	}
	if round != 1 {
		t.Error("nobody should be called while the sites wait for an answer")
	}
	b.answers("yes", "no")
	must(t, b.Approve(t.Context()))
	must(t, b.Run(t.Context()))
	list, err := workspace.Read(b.Feature.Tree, sites.File)
	if err != nil || !strings.HasSuffix(list, "\n- go.dev: the language\n") || strings.Contains(list, "blog.example") {
		t.Error(list, err)
	}
	if !strings.Contains(command, "Glob,Grep,WebFetch") || reach != "go.dev" {
		t.Error("the session must follow the list:", command, reach)
	}
	must(t, b.clean(t.Context()))
}

func TestNotesComeWithTheReadersAdvice(t *testing.T) {
	b := newBench(t)
	b.cast["spec-reviewer"] = func(string, string) any {
		return specGaps{Blockers: []specGap{}, Notes: []note{
			{Text: "The old file is not tested.", Level: "recommended", IfLeftAsIs: "It may stop opening."},
			{Text: "Remove or delete.", Level: "optional", IfLeftAsIs: "Nothing."},
		}}
	}
	must(t, b.Check(t.Context(), false)) // a note blocks nothing
	review, err := workspace.Read(ReviewDir(b.Feature), "spec.md")
	must(t, err)
	for where, text := range map[string]string{"screen": b.out.String(), "interview": review} {
		worth, ignore := strings.Index(text, "It may stop opening."), strings.Index(text, "Remove or delete.")
		if worth < 0 || ignore < worth {
			t.Errorf("%s: the recommended note comes first:\n%s", where, text)
		}
	}
	b.answers("")
	b.wantStop(b.Approve(t.Context()), "not approved", "chat") // Enter does not ignore a recommendation
	if !strings.Contains(b.out.String(), "recommends 1 change(s)") {
		t.Error(b.out.String())
	}
}

// The diagrams are approved with the spec and the plan quotes them.
func TestTheReviewersSeeTheApprovedDiagrams(t *testing.T) {
	b := newBench(t)
	diagrams := b.Feature.Folder() + "/diagrams.md"
	b.file(diagrams, "# Expected\n")
	b.approveSpec()
	saw := map[string]bool{}
	for _, who := range []string{"plan-reviewer", "code-reviewer"} {
		answer := b.cast[who]
		b.cast[who] = func(dir, request string) any {
			_, err := workspace.Read(dir, diagrams)
			saw[who] = err == nil
			return answer(dir, request)
		}
	}
	must(t, b.Run(t.Context()))
	if !saw["plan-reviewer"] || !saw["code-reviewer"] {
		t.Error("each reviewer must see the diagrams:", saw)
	}
	if pr := b.sent("POST /repos/someone/app/pulls"); !strings.Contains(pr, "[Expected by the spec](") {
		t.Error("the pull request must link the diagrams:", pr)
	}
}
