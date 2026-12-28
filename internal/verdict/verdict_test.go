package verdict

import (
	"math"
	"testing"
)

func usd(v float64) *float64 { return &v }

func pair(simple, tusk int, first bool) Pair {
	return Pair{TuskfishFirst: first, Simple: &Score{simple, 10}, Tuskfish: &Score{tusk, 10}, TuskfishUSD: usd(5)}
}

func many(n int, p Pair) []Pair {
	var out []Pair
	for range n {
		out = append(out, p)
	}
	return out
}

func TestT95(t *testing.T) {
	for df, want := range map[float64]float64{1: 6.3138, 4: 2.1318, 16: 1.7459} {
		if got := t95(df); math.Abs(got-want) > 0.001 {
			t.Errorf("t95(%v) = %.4f, want %v", df, got, want)
		}
	}
}

func TestDecide(t *testing.T) {
	clear := append(many(13, pair(3, 1, true)), many(5, pair(4, 1, false))...)
	noisy := append(many(7, pair(9, 0, true)), append(many(6, pair(0, 8, true)), many(3, pair(3, 1, false))...)...)
	missing := append(many(9, pair(3, 1, true)), append(many(4, Pair{TuskfishFirst: true, TuskfishUSD: usd(5)}), many(5, pair(4, 1, false))...)...)
	cases := []struct {
		name          string
		pairs         []Pair
		limit         *float64
		final, q, usd Outcome
	}{
		{"clear win", clear, usd(6), WorthIt, Pass, Pass},
		{"clear win, too expensive", clear, usd(4), NotWorthIt, Pass, Fail},
		{"no limit converted", clear, nil, Unproven, Pass, Unproven},
		{"no difference", append(many(13, pair(2, 2, true)), many(5, pair(2, 2, false))...), usd(6), NotWorthIt, Fail, Pass},
		{"noise", noisy, usd(6), Unproven, Unproven, Pass},
		{"more than 1 in 5 missing", missing, usd(6), Unproven, Unproven, Pass},
		{"only one order", many(12, pair(3, 1, true)), usd(6), Unproven, Unproven, Pass},
	}
	for _, c := range cases {
		r := Decide(c.pairs, c.limit)
		if r.Final != c.final || r.Quality != c.q || r.Cost != c.usd {
			t.Errorf("%s: %+v", c.name, r)
		}
	}
}

// The advantage of the second time shows with opposite signs and cancels out.
func TestOrderIsCancelled(t *testing.T) {
	r := Decide(append(many(13, pair(1, 1, true)), many(5, pair(3, 1, false))...), usd(6))
	if r.Advantage == nil || r.Advantage.Middle != 1 {
		t.Errorf("advantage = %+v, want 1", r.Advantage)
	}
}

func TestAnnulledChecksAreProportional(t *testing.T) {
	d, ok := Pair{Simple: &Score{2, 8}, Tuskfish: &Score{1, 10}}.advantage()
	if !ok || d != 1.5 {
		t.Errorf("advantage = %v, want 1.5", d)
	}
}

func TestFragile(t *testing.T) {
	ps := append(many(13, pair(3, 1, true)), pair(4, 1, false))
	ps[13].Feature = "only-one"
	r := Decide(ps, usd(6))
	if r.Final != WorthIt || len(r.Fragile) != 1 || r.Fragile[0] != "only-one" {
		t.Errorf("%+v", r)
	}
}

func TestSmallRules(t *testing.T) {
	if QuotaToUSD(9.9, 20) != nil || *QuotaToUSD(10, 20) != 100 {
		t.Error("quota conversion")
	}
	if HardEnough(2, 20) || !HardEnough(3, 20) || HardEnough(0, 0) {
		t.Error("hard enough")
	}
	ten := make([]StepRun, 10)
	for i := range ten {
		ten[i] = StepRun{USD: 1, FeatureUSD: 10}
	}
	steps := []struct {
		runs []StepRun
		want Outcome
	}{
		{ten, Leaves},
		{ten[:9], Unproven},
		{append([]StepRun{{Exclusive: 2}}, ten...), Unproven},
		{append([]StepRun{{Exclusive: 1}, {Exclusive: 1}}, ten...), Stays},
		{make([]StepRun, 10), Unproven},
	}
	for i, s := range steps {
		if got := Step(s.runs); got != s.want {
			t.Errorf("step case %d = %s, want %s", i, got, s.want)
		}
	}
	good, bad := ReadingBlock{2, []int{1, 1, 1}}, ReadingBlock{1, []int{1, 1, 1}}
	if Reading([]ReadingBlock{good, good, good}) != Stays || Reading([]ReadingBlock{bad, bad, bad}) != Leaves || Reading([]ReadingBlock{good, bad, good}) != Unproven || Reading([]ReadingBlock{good}) != Unproven {
		t.Error("reading")
	}
}
