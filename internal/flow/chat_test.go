package flow

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/login"
	"github.com/lbcosta/tuskfish/internal/sandbox"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

// leaving is an interview whose container ends at once, with an error, as when
// the maintainer leaves. The conversation is what the folder already has.
func leaving(t *testing.T) (Interview, *feature.Feature) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\n[ \"$1\" = run ] && exit 1\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	logins := login.Store{Dir: t.TempDir()}
	must(t, logins.SaveClaude("sk-ant-"+"oat01-"+strings.Repeat("a", 32)))
	f := &feature.Feature{State: feature.State{ID: "001", Slug: "add", Tree: t.TempDir()}, Dir: t.TempDir()}
	must(t, f.Save())
	i := Interview{Docker: sandbox.Docker{}, Logins: logins, Config: config.Config{Models: map[string]config.Model{"planner": {Model: "claude-opus-5-6"}}}}
	return i, f
}

func converse(t *testing.T, f *feature.Feature, file, request, model string) {
	t.Helper()
	line := `{"type":"assistant","requestId":"` + request + `","message":{"model":"` + model + `","usage":{"input_tokens":1000,"output_tokens":100}}}` + "\n"
	must(t, workspace.Write(f.Dir, "interview/.claude/projects/-work/"+file, line))
}

func sessions(t *testing.T, f *feature.Feature) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.Dir, "ledger.jsonl"))
	must(t, err)
	return string(b)
}

func TestInterviewCostIsRecorded(t *testing.T) {
	i, f := leaving(t)
	converse(t, f, "a.jsonl", "r1", "claude-opus-5-6")
	converse(t, f, "b.jsonl", "r2", "claude-opus-5-6")
	if err := i.Spec(t.Context(), f, ""); err == nil {
		t.Fatal("the error of the interview was lost")
	}
	// Each call: 1000x4 + 100x20, per million.
	got := sessions(t, f)
	for _, want := range []string{`"agent":"planner"`, `"step":"chat"`, `"cost_usd":0.012`, `"total_usd":0.012`} {
		if !strings.Contains(got, want) {
			t.Errorf("%s is not in %s", want, got)
		}
	}
	// What another command saved while the interview was open stays.
	other := *f
	other.ApprovedSpec = "abc"
	must(t, other.Save())
	converse(t, f, "c.jsonl", "r3", "claude-opus-5-6")
	_ = i.Spec(t.Context(), f, "")
	lines := strings.Split(strings.TrimSpace(sessions(t, f)), "\n")
	if !strings.Contains(lines[len(lines)-1], `"cost_usd":0.006`) || math.Abs(f.ChatUSD-0.018) > 1e-9 || f.ApprovedSpec != "abc" {
		t.Error(lines[len(lines)-1], f.ChatUSD, f.ApprovedSpec)
	}
}

func TestInterviewWithAnUnknownPriceRecordsTheProblem(t *testing.T) {
	i, f := leaving(t)
	converse(t, f, "a.jsonl", "r1", "claude-new")
	_ = i.Spec(t.Context(), f, "")
	if got := sessions(t, f); !strings.Contains(got, "not in the price table") || strings.Contains(got, "cost_usd") || f.ChatUSD != 0 {
		t.Error(got, f.ChatUSD)
	}
}
