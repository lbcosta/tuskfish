package meter

import (
	"errors"
	"fmt"
	"math"
	"slices"
)

// Answers of the comparison, for one measure and for the whole.
const (
	Pass    = "passes"
	Fail    = "fails"
	NoProof = "no proof"
)

// t95 is the 95% quantile of Student's t by degrees of freedom, from 1 to 30.
// It gives the 90% margin of the protocol.
var t95 = [...]float64{
	6.314, 2.920, 2.353, 2.132, 2.015, 1.943, 1.895, 1.860, 1.833, 1.812,
	1.796, 1.782, 1.771, 1.761, 1.753, 1.746, 1.740, 1.734, 1.729, 1.725,
	1.721, 1.717, 1.714, 1.711, 1.708, 1.706, 1.703, 1.701, 1.699, 1.697,
}

// pair is one feature built with both flows.
type pair struct {
	id    string
	first bool    // tuskfish was the first version
	fewer float64 // errors of the simple flow minus errors of tuskfish, in 10 checks
}

// Quality is the estimate of how many errors, in 10 checks, tuskfish avoids.
type Quality struct {
	Fewer, Low, High float64
	Result           string
}

// quality averages the two orders, so that the advantage of building something
// for the second time cancels out.
func quality(ps []pair) Quality {
	var groups [2][]float64
	for _, p := range ps {
		g := 0
		if !p.first {
			g = 1
		}
		groups[g] = append(groups[g], p.fewer)
	}
	df := len(ps) - 2
	if len(groups[0]) == 0 || len(groups[1]) == 0 || df < 1 {
		return Quality{Result: NoProof}
	}
	a, b := groups[0], groups[1]
	center := (mean(a) + mean(b)) / 2
	variance := (squares(a) + squares(b)) / float64(df)
	margin := t95[min(df, len(t95))-1] * math.Sqrt(variance*(1/float64(len(a))+1/float64(len(b)))) / 2
	q := Quality{Fewer: center, Low: center - margin, High: center + margin, Result: NoProof}
	switch {
	case q.Fewer >= 1 && q.Low > 0:
		q.Result = Pass
	case q.High < 1:
		q.Result = Fail
	}
	return q
}

func squares(xs []float64) float64 {
	m, sum := mean(xs), 0.0
	for _, x := range xs {
		sum += (x - m) * (x - m)
	}
	return sum
}

func mean(xs []float64) float64 {
	sum := 0.0
	for _, x := range xs {
		sum += x
	}
	return sum / float64(len(xs))
}

// whole joins the two measures.
func whole(quality, cost string) string {
	switch {
	case quality == Fail || cost == Fail:
		return "not worth it"
	case quality == Pass && cost == Pass:
		return "worth it"
	}
	return NoProof
}

// Account is the comparison of every counted feature.
type Account struct {
	Quality Quality
	Cost    string
	USD     float64 // mean of tuskfish per feature
	Limit   float64
	Result  string
	Fragile bool // another answer without one of the pairs or without the skipped readings
	Pairs   int
}

func (st *State) inRound(f *Feature) bool {
	if !f.counted() {
		return false
	}
	return f.Request.Phase != Extra || st.First != nil && st.First.Extra
}

// counts lists the features of the current round.
func (st *State) counts() []*Feature {
	var out []*Feature
	for _, id := range st.Order {
		if f := st.Features[id]; st.inRound(f) {
			out = append(out, f)
		}
	}
	return out
}

func (s *Store) account(st *State) (Account, error) {
	var a Account
	if st.Limit == nil {
		return a, errors.New("the cost limit was not converted. Run: meter limit")
	}
	features := st.counts()
	ps, err := s.pairs(st, features)
	if err != nil {
		return a, err
	}
	a.Pairs, a.Quality, a.Limit = len(ps), quality(ps), st.Limit.USD
	if tooFew(len(ps), len(features)) {
		a.Quality.Result = NoProof
	}
	a.USD, a.Cost = cost(features, a.Limit)
	a.Result = whole(a.Quality.Result, a.Cost)
	a.Fragile = fragile(st, ps, a)
	return a, nil
}

// tooFew applies the rule of missing data: more than 1 in 5 leaves no proof.
func tooFew(have, all int) bool { return (all-have)*5 > all }

func cost(features []*Feature, limit float64) (float64, string) {
	var usd []float64
	for _, f := range features {
		if u := f.Flows[Tuskfish].Finish.Usage.USD; u != nil {
			usd = append(usd, *u)
		}
	}
	switch m := mean(usd); {
	case len(usd) == 0:
		return 0, NoProof
	case tooFew(len(usd), len(features)):
		return m, NoProof
	case m > limit:
		return m, Fail
	default:
		return m, Pass
	}
}

func (s *Store) pairs(st *State, features []*Feature) ([]pair, error) {
	var out []pair
	for _, f := range features {
		e, err := s.exam(f)
		if err != nil {
			return nil, err
		}
		e.overrule(st.Judged[f.ID])
		te, tv := e.score(Tuskfish)
		se, sv := e.score(Simple)
		if tv == 0 || sv == 0 {
			continue
		}
		out = append(out, pair{f.ID, !f.Flows[Tuskfish].Second, 10*se/sv - 10*te/tv})
	}
	return out, nil
}

// fragile repeats the account without each pair, and without the features
// whose spec was not read.
func fragile(st *State, ps []pair, a Account) bool {
	other := func(drop func(pair) bool) bool {
		left := slices.DeleteFunc(slices.Clone(ps), drop)
		return whole(quality(left).Result, a.Cost) != a.Result
	}
	for _, out := range ps {
		if other(func(p pair) bool { return p.id == out.id }) {
			return true
		}
	}
	return other(func(p pair) bool { r := st.Features[p.id].Reading; return r != nil && !*r })
}

// Judgment is what the maintainer decided about one result.
type Judgment struct {
	Check   int    `json:"check"`
	Verdict string `json:"verdict"` // error, not-error or ambiguous
}

// overrule applies the maintainer's judgments, by flow, over the reviewer's.
func (e *Exam) overrule(by map[string][]Judgment) {
	for flow, js := range by {
		for _, j := range js {
			if j.Verdict == "ambiguous" {
				e.Annulled[j.Check] = "ambiguous, says the maintainer"
				continue
			}
			i := slices.IndexFunc(e.Marks[flow], func(m Mark) bool { return m.ID == j.Check })
			if i < 0 {
				continue
			}
			m := &e.Marks[flow][i]
			m.Verdict, m.Passed = j.Verdict, m.Passed && j.Verdict != "error"
			m.Cause = orElse(m.Cause, fmt.Sprint(m.ID))
		}
	}
}

// First makes the first account, whose only result is whether the extra round
// is needed.
func (s *Store) First() (extra bool, err error) {
	st, err := s.State()
	if err != nil {
		return false, err
	}
	if st.First != nil {
		return st.First.Extra, nil
	}
	if st.Accept == nil {
		return false, errors.New("before the count, answer the question of the judgment. Run: meter accept")
	}
	if n := st.waiting(); n != 6 {
		return false, fmt.Errorf("the 6 requests of the extra round and their scripts come before the first count, and there are %d ready", n)
	}
	a, err := s.account(st)
	if err != nil {
		return false, err
	}
	extra = a.Result == NoProof
	_, err = s.Log.Append("first", "", "", firstData{extra})
	return extra, err
}

// waiting counts the requests of the extra round that already have a script.
func (st *State) waiting() int {
	n := 0
	for _, f := range st.Features {
		if f.Request.Phase == Extra && f.counted() && f.Script != nil {
			n++
		}
	}
	return n
}

// Final is the account that decides. It needs every judgment.
func (s *Store) Final() (Account, error) {
	st, err := s.State()
	if err != nil {
		return Account{}, err
	}
	if st.First == nil {
		return Account{}, errors.New("the first count was not done yet")
	}
	left, err := s.toJudge(st)
	if err != nil {
		return Account{}, err
	}
	if len(left) > 0 {
		return Account{}, fmt.Errorf("%d results are left for you to judge. Run: meter judge", len(left))
	}
	return s.account(st)
}

type doubt struct {
	feature *Feature
	flow    string
	check   Check
	mark    Mark
}

// toJudge lists what the maintainer still has to judge: every failure and one
// in ten of the checks that passed, in random order.
func (s *Store) toJudge(st *State) ([]doubt, error) {
	var out []doubt
	for _, f := range st.counts() {
		e, err := s.exam(f)
		if err != nil {
			return nil, err
		}
		script, err := s.script(f)
		if err != nil {
			return nil, err
		}
		for flow := range e.Marks {
			out = append(out, doubts(f, flow, e, script, st.Judged[f.ID][flow])...)
		}
	}
	return out, s.shuffle(out)
}

func doubts(f *Feature, flow string, e Exam, script Script, done []Judgment) []doubt {
	var out []doubt
	for _, m := range e.Marks[flow] {
		if e.Annulled[m.ID] != "" || judged(done, m.ID) || m.Passed && !sampled(f.Exam.SHA, flow, m.ID) {
			continue
		}
		i := slices.IndexFunc(script.Checks, func(c Check) bool { return c.ID == m.ID })
		out = append(out, doubt{f, flow, script.Checks[i], m})
	}
	return out
}

func (s *Store) shuffle(out []doubt) error {
	for i := len(out) - 1; i > 0; i-- {
		j, err := s.Pick(i + 1)
		if err != nil {
			return err
		}
		out[i], out[j] = out[j], out[i]
	}
	return nil
}

// sampled picks one in ten from the hash of the results, so the choice is the
// same every time and nobody can steer it.
func sampled(seed, flow string, id int) bool {
	h := sha([]byte(fmt.Sprintf("%s %s %d", seed, flow, id)))
	var n int
	_, _ = fmt.Sscanf(h[:6], "%x", &n) // a hash is always hexadecimal
	return n%10 == 0
}

func judged(js []Judgment, id int) bool {
	return slices.ContainsFunc(js, func(j Judgment) bool { return j.Check == id })
}
