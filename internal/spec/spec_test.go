package spec

import (
	"slices"
	"strings"
	"testing"
)

const good = `# Correct expenses

Goal: correct mistakes.

For the user: an expense can be corrected.

## Stories

- US-01: As a person, I want to correct.

## Constraints

- CON-01: Only the last one.

## Out of scope

- Correcting older ones.

## Acceptance criteria

- AC-01 (US-01, functional): Shows "Salvar" (with quotes).
  Goes on here.
- **AC-02** (US-01, non-functional: security): No serious flaw.
`

func TestGoodSpec(t *testing.T) {
	s := Parse(good)
	if p := s.Problems(9); len(p) > 0 {
		t.Fatal(p)
	}
	if !slices.Equal(s.Functional(), []string{"AC-01"}) || s.Criteria[1].Step != "security" || s.ForUser != "an expense can be corrected." {
		t.Errorf("%+v", s)
	}
	if !strings.Contains(s.Criteria[0].Text, "Goes on here") {
		t.Error("lost the second line:", s.Criteria[0].Text)
	}
}

func TestBadSpecs(t *testing.T) {
	for want, change := range map[string][2]string{
		"For the user":         {"For the user:", "For whoever uses it:"},
		"Out of scope":         {"## Out of scope", "## Left out"},
		"section \"## Out":     {"- Correcting older ones.", ""},
		"US-09":                {"(US-01, functional)", "(US-09, functional)"},
		"unknown":              {"non-functional: security", "non-functional: faith"},
		"does not say whether": {"(US-01, functional)", "(US-01)"},
		"must have the form":   {" (US-01, functional):", ":"},
		"appears twice":        {"**AC-02**", "AC-01"},
		"no story":             {"- US-01: As", "- As"},
		"is empty":             {" No serious flaw.", ""},
	} {
		text := strings.Replace(good, change[0], change[1], 1)
		if p := strings.Join(Parse(text).Problems(9), "\n"); !strings.Contains(p, want) {
			t.Errorf("want %q, got %q", want, p)
		}
	}
	if p := Parse(good).Problems(1); len(p) != 1 || !strings.Contains(p[0], "Split") {
		t.Error(p)
	}
	if len(Parse("").Problems(9)) == 0 {
		t.Error("an empty spec passed")
	}
}

func TestNotes(t *testing.T) {
	notes, p := Notes("# Notes\n\n- NOTE-01: Keep the JSON file.\n- NOTE-02: No goroutines.\n")
	if len(p) > 0 || !slices.Equal(notes, []Note{{"NOTE-01", "Keep the JSON file."}, {"NOTE-02", "No goroutines."}}) {
		t.Error(notes, p)
	}
	if _, p := Notes("Keep the file.\n- NOTE-01: a\n- NOTE-01: b\n"); len(p) != 2 {
		t.Error("a loose line and a repeated ID must be refused:", p)
	}
}
