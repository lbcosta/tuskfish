package doctor

import (
	"slices"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/config"
)

func TestModelsOfTheAccount(t *testing.T) {
	// What agy 1.6.5 answered.
	got, err := Offered("Fetching available models...\ngemini-4-neon-high\tGemini Neon (High)\nclaude-opus-5-5-low\tClaude Opus 5.5 (Low)\n")
	if err != nil || !slices.Equal(got, []string{"gemini-4-neon-high"}) {
		t.Fatal(got, err)
	}
	if _, err := Offered("Please sign in"); err == nil {
		t.Error("an answer without models must be an error")
	}
	c := config.Config{Models: map[string]config.Model{}}
	for _, a := range config.GeminiAgents {
		c.Models[a] = config.Model{Model: "gemini-4-neon-high"}
	}
	if err := Chosen(c, got); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{config.Unchosen, "gemini-4-neon", "claude-opus-5-5-low"} {
		c.Models["goldfish-spec"] = config.Model{Model: bad}
		if err := Chosen(c, got); err == nil || !strings.Contains(err.Error(), "of: goldfish-spec\n") || !strings.Contains(err.Error(), "- gemini-4-neon-high") {
			t.Errorf("%s: %v", bad, err)
		}
	}
}
