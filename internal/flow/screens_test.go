package flow

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/github"
	"github.com/lbcosta/tuskfish/internal/plan"
	"github.com/lbcosta/tuskfish/internal/screen"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

var long = strings.TrimSpace(strings.Repeat("a long sentence of an agent ", 8))

func (b *bench) reviewer(blockers ...specGap) {
	if blockers == nil {
		blockers = []specGap{}
	}
	b.cast["spec-reviewer"] = func(string, string) any {
		return specGaps{
			Changes: "Two numbers are added. " + long, StaysOut: "Subtracting.", HardestCase: "Text instead of a number.",
			Blockers: blockers,
			Notes: []note{
				{Text: "AC-01 is narrow. " + long, Level: "recommended", IfLeftAsIs: "the test may miss a half."},
				{Text: "The name could be shorter.", Level: "optional", IfLeftAsIs: "nothing."},
			},
		}
	}
}

// screenOfCheck runs check a second time, when the reviewer is not called and
// the screen is all that is written.
func (b *bench) screenOfCheck() (string, error) {
	b.t.Helper()
	_ = b.Check(b.t.Context(), false)
	b.out.Reset()
	err := b.Check(b.t.Context(), false)
	return b.out.String(), err
}

func narrow(t *testing.T, out string) {
	t.Helper()
	for line := range strings.Lines(out) {
		line = strings.TrimSuffix(line, "\n")
		if screen.Columns(line) > 90 && strings.Contains(strings.TrimSpace(line), " ") {
			t.Errorf("%d columns: %s", screen.Columns(line), line)
		}
	}
}

func aGap() specGap {
	return specGap{Criterion: "AC-01", Problem: "And negative numbers? " + long, Suggestion: "Accept."}
}

func TestCheckStartsWithTheResult(t *testing.T) {
	t.Run("passed", func(t *testing.T) {
		b := newBench(t)
		b.reviewer()
		out, err := b.screenOfCheck()
		must(t, err)
		if !strings.HasPrefix(out, "✓ Spec 001 passed: 2 criteria, no gap, 2 notes that do not block.\n\n") {
			t.Error(out)
		}
	})
	t.Run("gaps", func(t *testing.T) {
		b := newBench(t)
		b.reviewer(aGap())
		out, err := b.screenOfCheck()
		if !strings.HasPrefix(out, "✗ Spec 001 has 1 gap that blocks it.\n\n  1. GAP-01 (AC-01): And negative") {
			t.Error(out)
		}
		if s, ok := errors.AsType[Stop](err); !ok || !s.Shown || !strings.Contains(s.Reason, "negative") {
			t.Errorf("the reason stays in the stop, and is marked as shown: %+v", s)
		}
	})
}

func TestCheckEndsWithTheNextStep(t *testing.T) {
	t.Run("passed", func(t *testing.T) {
		b := newBench(t)
		b.reviewer()
		out, err := b.screenOfCheck()
		must(t, err)
		if !strings.Contains(out, "\n\nNext\n  Read the spec:") || !strings.HasSuffix(out, "\n  Something wrong: tuskfish chat 001\n  Approve:         tuskfish approve 001\n  Approve and confirm each step: tuskfish approve -step 001\n") {
			t.Error(out)
		}
		if !strings.Contains(out, "  1. AC-01 is narrow.") || !strings.Contains(out, "\n     If left as it is: the test may miss a half.\n") {
			t.Error(out)
		}
	})
	t.Run("gaps", func(t *testing.T) {
		b := newBench(t)
		b.reviewer(aGap())
		out, _ := b.screenOfCheck()
		if !strings.HasSuffix(out, "\n\nNext\n  tuskfish chat 001\n") {
			t.Error(out)
		}
	})
}

func TestCheckOfASpecThatTheScriptRefuses(t *testing.T) {
	b := newBench(t)
	b.writeSpec(strings.Replace(goodSpec, "Goal:", "Aim:", 1))
	err := b.Check(t.Context(), false)
	out := b.out.String()
	if s, ok := errors.AsType[Stop](err); !ok || !s.Shown {
		t.Error(err)
	}
	if !strings.HasPrefix(out, "✗ Spec 001 did not pass the check.\n\n  1. ") || !strings.HasSuffix(out, "\n\nNext\n  tuskfish chat 001\n") {
		t.Error(out)
	}
}

func TestUnderstandingInThreeParts(t *testing.T) {
	b := newBench(t)
	b.reviewer()
	out, err := b.screenOfCheck()
	must(t, err)
	at := 0
	for _, want := range []string{"\nWhat the Spec Reviewer understood\n", "\n  What changes\n    Two numbers are added.", "\n  What stays out\n    Subtracting.\n", "\n  Hardest case\n    Text instead of a number.\n"} {
		i := strings.Index(out[at:], want)
		if i < 0 {
			t.Fatalf("missing %q after %d in:\n%s", want, at, out)
		}
		at += i
	}
	review, err := workspace.Read(ReviewDir(b.Feature), "spec.md")
	must(t, err)
	for _, want := range []string{"## What the reader understood\n\n", "Two numbers are added.", "Subtracting.", "Text instead of a number."} {
		if !strings.Contains(review, want) {
			t.Errorf("missing %q in:\n%s", want, review)
		}
	}
}

func TestAnOldReview(t *testing.T) {
	b := newBench(t)
	_, hash, err := b.spec()
	must(t, err)
	var old feature.Review
	must(t, json.Unmarshal([]byte(`{"hash":"`+hash+`","understanding":"It adds two numbers."}`), &old))
	b.Feature.SpecReview = &old
	must(t, b.Check(t.Context(), false))
	out := b.out.String()
	if !strings.Contains(out, "\nWhat the Spec Reviewer understood\n\n    It adds two numbers.\n") || strings.Contains(out, "What changes") {
		t.Error(out)
	}
	if review, _ := workspace.Read(ReviewDir(b.Feature), "spec.md"); !strings.Contains(review, "It adds two numbers.") {
		t.Error("the interview lost the old text")
	}
}

// statusOf shows the status of a feature, with a GitHub that answers for its
// pull request.
func (b *bench) statusOf(pull string) string {
	b.t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/check-runs") {
			_, _ = w.Write([]byte(`{"check_runs":[{"id":1,"name":"tuskfish","status":"completed","conclusion":"success","html_url":"https://hub/run/1"}]}`))
			return
		}
		_, _ = w.Write([]byte(pull))
	}))
	defer s.Close()
	b.GitHub = github.Client{Token: "x", Owner: "someone", Name: "app", API: s.URL}
	b.out.Reset()
	must(b.t, b.Status(b.t.Context()))
	narrow(b.t, b.out.String())
	return b.out.String()
}

func TestStatusScreen(t *testing.T) {
	b := newBench(t)
	want := func(out, first, last string) {
		t.Helper()
		if !strings.HasPrefix(out, first+"\n\n") || !strings.HasSuffix(out, "\n\nNext\n"+last+"\n") {
			t.Errorf("want %q first and %q last:\n%s", first, last, out)
		}
	}
	want(b.statusOf(""), "Feature 001 is waiting for you: the spec needs your approval.", "  tuskfish check 001")
	b.Feature.ApprovedSpec = "x"
	b.Feature.Tasks, b.Feature.Done = []plan.Task{{ID: "T-01"}}, nil
	out := b.statusOf("")
	want(out, "Feature 001 is in progress.", "  tuskfish run 001")
	if !strings.Contains(out, "\n  Spec approved: yes\n  Tasks ready: 0 of 1\n") {
		t.Error(out)
	}
	b.Feature.Stopped = "The plan needs your approval, because:\n- " + long + "\nTo go on: tuskfish approve 001"
	out = b.statusOf("")
	want(out, "Feature 001 is waiting for you: the plan needs your approval.", "  tuskfish approve 001")
	if !strings.Contains(out, "a long sentence") {
		t.Error("the reason is missing:", out)
	}
	b.Feature.Stopped = "could not fetch main: " + long
	want(b.statusOf(""), "Feature 001 stopped on an error.", "  tuskfish run 001")
	b.Feature.Stopped, b.Feature.PR, b.Feature.Shipped = "", 5, b.Feature.Head
	out = b.statusOf(`{"html_url":"https://hub/5","state":"open","merged":false}`)
	want(out, "Feature 001 is ready for your review: https://hub/5", "  Review and merge: https://hub/5")
	if !strings.Contains(out, "CI: passed https://hub/run/1") {
		t.Error(out)
	}
	out = b.statusOf(`{"html_url":"https://hub/5","state":"closed","merged":true}`)
	want(out, "Feature 001 is finished: the pull request was merged.", "  tuskfish chat, to start the next feature")
}

func TestNoLineIsTooLong(t *testing.T) {
	for name, blockers := range map[string][]specGap{"passed": nil, "gaps": {aGap()}} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			b.reviewer(blockers...)
			_ = b.Check(t.Context(), false)
			narrow(t, b.out.String())
		})
	}
	t.Run("approve", func(t *testing.T) {
		b := newBench(t)
		b.reviewer()
		must(t, b.Check(t.Context(), false))
		b.out.Reset()
		b.answers("yes")
		must(t, b.Approve(t.Context()))
		narrow(t, b.out.String())
	})
}
