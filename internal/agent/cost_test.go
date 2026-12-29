package agent

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

// costs runs two sessions, the second resuming the first, with the totals that
// Claude Code reports, and returns the recorded outcomes.
func costs(t *testing.T, first, second float64) []Outcome {
	t.Helper()
	total := func(usd float64) string {
		return strings.Replace(goodClaude, `"total_cost_usd":0.5`, fmt.Sprintf(`"total_cost_usd":%g`, usd), 1)
	}
	r, seen := runner(t, &fake{outputs: []string{total(first), total(second)}})
	s := claude(t)
	s.Home = t.TempDir()
	_, out, err := Once[reply](t.Context(), r, s)
	if err != nil {
		t.Fatal(err)
	}
	s.Resume, s.Spent = out.Session, out.Total
	if _, _, err := Once[reply](t.Context(), r, s); err != nil {
		t.Fatal(err)
	}
	return *seen
}

func wantCost(t *testing.T, o Outcome, cost, total float64) {
	t.Helper()
	if math.Abs(o.CostUSD-cost) > 1e-9 || o.Total != total {
		t.Errorf("cost %v of %v, want %v of %v", o.CostUSD, o.Total, cost, total)
	}
}

func TestResumedSessionCostsOnlyWhatIsNew(t *testing.T) {
	seen := costs(t, 0.10, 0.25)
	wantCost(t, seen[0], 0.10, 0.10)
	wantCost(t, seen[1], 0.15, 0.25)
}

func TestFirstSessionCostsAll(t *testing.T) {
	r, seen := runner(t, &fake{outputs: []string{goodClaude}})
	if _, _, err := Once[reply](t.Context(), r, claude(t)); err != nil {
		t.Fatal(err)
	}
	wantCost(t, (*seen)[0], 0.5, 0.5)
}

func TestCostNeverGoesBelowZero(t *testing.T) {
	wantCost(t, costs(t, 0.25, 0.10)[1], 0.10, 0.10)
}
