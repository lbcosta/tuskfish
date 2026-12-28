// Package verdict applies the frozen rules of the measurement protocol:
// quality and cost decide, and the advantage of building a feature for the
// second time is cancelled out by averaging both orders.
package verdict

import (
	"math"
	"slices"
)

// Outcome of one measure.
type Outcome string

// Outcomes of a measure and of the whole comparison.
const (
	Pass         Outcome = "passes"
	Fail         Outcome = "fails"
	Unproven     Outcome = "unproven"
	WorthIt      Outcome = "worth it"
	NotWorthIt   Outcome = "not worth it"
	minAdvantage         = 1.0 // errors fewer, out of 10 checks
)

// Score is the result of the hidden checks in one version of a feature.
type Score struct {
	Errors int
	Valid  int // checks that were not annulled
}

// Pair holds both versions of one feature. A nil field is missing data.
type Pair struct {
	Feature       string
	TuskfishFirst bool
	Tuskfish      *Score
	Simple        *Score
	TuskfishUSD   *float64
	ReadingOff    bool // the reading of the spec was drawn to be skipped
}

func (p Pair) advantage() (float64, bool) {
	if p.Tuskfish == nil || p.Simple == nil || p.Tuskfish.Valid == 0 || p.Simple.Valid == 0 {
		return 0, false
	}
	per10 := func(s Score) float64 { return float64(s.Errors) / float64(s.Valid) * 10 }
	return per10(*p.Simple) - per10(*p.Tuskfish), true
}

// Estimate is the advantage of tuskfish in errors per 10 checks.
type Estimate struct{ Middle, Margin float64 }

func meanAndSquares(xs []float64) (float64, float64) {
	sum, ss := 0.0, 0.0
	for _, x := range xs {
		sum += x
	}
	m := sum / float64(len(xs))
	for _, x := range xs {
		ss += (x - m) * (x - m)
	}
	return m, ss
}

// middle returns the midpoint between the two orders with a 90% margin.
func middle(first, second []float64) (Estimate, bool) {
	n1, n2 := float64(len(first)), float64(len(second))
	if n1 < 1 || n2 < 1 || n1+n2 < 3 {
		return Estimate{}, false
	}
	m1, s1 := meanAndSquares(first)
	m2, s2 := meanAndSquares(second)
	df := n1 + n2 - 2
	se := math.Sqrt((s1 + s2) / df * (1/n1 + 1/n2))
	return Estimate{(m1 + m2) / 2, t95(df) * se / 2}, true
}

// t95 is the 95% quantile of Student's t, found by bisection.
func t95(df float64) float64 {
	a, _ := math.Lgamma((df + 1) / 2)
	b, _ := math.Lgamma(df / 2)
	scale := math.Exp(a-b) / math.Sqrt(df*math.Pi)
	density := func(x float64) float64 { return scale * math.Pow(1+x*x/df, -(df+1)/2) }
	below := func(x float64) float64 { // Simpson's rule from 0 to x
		const n = 2000
		h, sum := x/n, density(0)+density(x)
		for i := 1; i < n; i++ {
			sum += float64(2+2*(i%2)) * density(float64(i)*h)
		}
		return 0.5 + sum*h/3
	}
	lo, hi := 0.0, 20.0
	for range 60 {
		if mid := (lo + hi) / 2; below(mid) < 0.95 {
			lo = mid
		} else {
			hi = mid
		}
	}
	return lo
}

// Result is the verdict of the comparison.
type Result struct {
	Final         Outcome
	Quality, Cost Outcome
	Advantage     *Estimate
	MeanUSD       *float64
	Fragile       []string // what, when left out, changes the final verdict
}

func tooMany(missing, total int) bool { return missing*5 > total }

func quality(pairs []Pair) (Outcome, *Estimate) {
	var first, second []float64
	for _, p := range pairs {
		d, ok := p.advantage()
		switch {
		case !ok:
		case p.TuskfishFirst:
			first = append(first, d)
		default:
			second = append(second, d)
		}
	}
	e, ok := middle(first, second)
	switch {
	case !ok:
		return Unproven, nil
	case tooMany(len(pairs)-len(first)-len(second), len(pairs)):
		return Unproven, &e
	case e.Middle >= minAdvantage && e.Middle-e.Margin > 0:
		return Pass, &e
	case e.Middle+e.Margin < minAdvantage:
		return Fail, &e
	}
	return Unproven, &e
}

func cost(pairs []Pair, limit *float64) (Outcome, *float64) {
	var usd []float64
	for _, p := range pairs {
		if p.TuskfishUSD != nil {
			usd = append(usd, *p.TuskfishUSD)
		}
	}
	if len(usd) == 0 {
		return Unproven, nil
	}
	mean, _ := meanAndSquares(usd)
	switch {
	case limit == nil || tooMany(len(pairs)-len(usd), len(pairs)):
		return Unproven, &mean
	case mean <= *limit:
		return Pass, &mean
	}
	return Fail, &mean
}

func decide(pairs []Pair, limit *float64) Result {
	var r Result
	r.Quality, r.Advantage = quality(pairs)
	r.Cost, r.MeanUSD = cost(pairs, limit)
	switch {
	case r.Quality == Fail || r.Cost == Fail:
		r.Final = NotWorthIt
	case r.Quality == Pass && r.Cost == Pass:
		r.Final = WorthIt
	default:
		r.Final = Unproven
	}
	return r
}

// Decide gives the verdict and repeats it without each pair and without the
// features where the reading of the spec was off. The limit is in dollars per
// feature; nil means it was never converted from the subscription's quota.
func Decide(pairs []Pair, limit *float64) Result {
	r := decide(pairs, limit)
	for i, p := range pairs {
		if decide(slices.Delete(slices.Clone(pairs), i, i+1), limit).Final != r.Final {
			r.Fragile = append(r.Fragile, p.Feature)
		}
	}
	on := slices.DeleteFunc(slices.Clone(pairs), func(p Pair) bool { return p.ReadingOff })
	if len(on) < len(pairs) && decide(on, limit).Final != r.Final {
		r.Fragile = append(r.Fragile, "reading-off")
	}
	return r
}

// QuotaToUSD converts half a week of quota into dollars. The quota moves one
// point at a time, so fewer than 10 accumulated points convert to nothing.
func QuotaToUSD(points, usd float64) *float64 {
	if points < 10 {
		return nil
	}
	v := usd / points * 50
	return &v
}

// HardEnough says whether the simple flow fails enough checks for tuskfish to
// have something to win: 15% of the valid ones.
func HardEnough(errors, valid int) bool { return valid > 0 && errors*100 >= valid*15 }

// StepRun is what one step that finds errors did in one feature.
type StepRun struct {
	Exclusive   int // real errors that no later step finds
	FalseAlarms int
	USD         float64
	FeatureUSD  float64
}

// Verdicts for a single step.
const (
	Stays  Outcome = "stays"
	Leaves Outcome = "leaves"
)

// Step judges one step. runs has one entry per feature in which it ran.
func Step(runs []StepRun) Outcome {
	exclusive, features, alarms, usd, total := 0, 0, 0, 0.0, 0.0
	for _, r := range runs {
		exclusive += r.Exclusive
		if r.Exclusive > 0 {
			features++
		}
		alarms += r.FalseAlarms
		usd += r.USD
		total += r.FeatureUSD
	}
	switch {
	case exclusive >= 2 && features >= 2:
		return Stays
	case exclusive == 0 && len(runs) >= 10 && (usd > total*0.05 || alarms > 0):
		return Leaves
	}
	return Unproven
}

// ReadingBlock compares, in one group of four features, how often the spec
// changed after approval with the reading off and with it on.
type ReadingBlock struct {
	Off int
	On  []int
}

// Reading judges the reading of the spec by Gemini.
func Reading(blocks []ReadingBlock) Outcome {
	worse := 0
	for _, b := range blocks {
		sum := 0
		for _, n := range b.On {
			sum += n
		}
		if len(b.On) == 0 {
			return Unproven
		}
		if b.Off*len(b.On) > sum {
			worse++
		}
	}
	switch {
	case len(blocks) < 3:
		return Unproven
	case worse == len(blocks):
		return Stays
	case worse == 0:
		return Leaves
	}
	return Unproven
}
