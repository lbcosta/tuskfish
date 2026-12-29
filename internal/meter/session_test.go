package meter

import (
	"encoding/json"
	"testing"
)

// Auto mode drops the allow rule of Bash and lets a classifier judge each
// command. Leaving plan mode with one Shift+Tab lands there, so the simple
// flow would not have the same permissions as the builder of tuskfish.
func TestTheSimpleFlowNeverEntersAutoMode(t *testing.T) {
	var s struct {
		DisableAutoMode string `json:"disableAutoMode"`
	}
	if err := json.Unmarshal([]byte(settings), &s); err != nil {
		t.Fatal(err)
	}
	if s.DisableAutoMode != "disable" {
		t.Fatalf("disableAutoMode = %q, want %q", s.DisableAutoMode, "disable")
	}
}
