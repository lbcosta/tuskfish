package meter

import (
	"bytes"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/ask"
)

func close2(a, b float64) bool { return math.Abs(a-b) < 0.01 }

func TestQuality(t *testing.T) {
	// Worked by hand: means 2 and 4, variance (2+2)/4 = 1, half width
	// 2.132 * sqrt(1/3+1/3) / 2 = 0.870.
	q := quality([]pair{{"1", true, 1}, {"2", true, 2}, {"3", true, 3}, {"4", false, 3}, {"5", false, 4}, {"6", false, 5}})
	if !close2(q.Fewer, 3) || !close2(q.Low, 2.13) || !close2(q.High, 3.87) || q.Result != Pass {
		t.Errorf("%+v", q)
	}
	same := []pair{{"1", true, 0}, {"2", true, 0.1}, {"3", false, 0}, {"4", false, 0.1}}
	if q := quality(same); q.Result != Fail {
		t.Errorf("no difference gave %+v", q)
	}
	if q := quality(same[:2]); q.Result != NoProof {
		t.Errorf("one order only gave %+v", q)
	}
}

// TestFalseVictory checks the 1% that the protocol promises when both flows
// are equal and the second version is better than the first.
func TestFalseVictory(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	errs := func(rate float64) float64 {
		n := 0.0
		for range 10 {
			if r.Float64() < rate {
				n++
			}
		}
		return n
	}
	wins, rounds := 0, 4000
	for range rounds {
		var ps []pair
		for i := range 18 {
			first := i < 13
			a, b := errs(0.25), errs(0.19) // first and second version
			if first {
				ps = append(ps, pair{fmt.Sprint(i), true, b - a})
			} else {
				ps = append(ps, pair{fmt.Sprint(i), false, a - b})
			}
		}
		if quality(ps).Result == Pass {
			wins++
		}
	}
	if share := float64(wins) / float64(rounds); share > 0.03 {
		t.Errorf("equal flows gave a victory in %.1f%% of the rounds", 100*share)
	}
}

func TestWhole(t *testing.T) {
	for want, in := range map[string][][2]string{
		"worth it":     {{Pass, Pass}},
		"not worth it": {{Fail, Pass}, {Pass, Fail}, {NoProof, Fail}},
		NoProof:        {{NoProof, Pass}, {Pass, NoProof}},
	} {
		for _, x := range in {
			if got := whole(x[0], x[1]); got != want {
				t.Errorf("%v = %s", x, got)
			}
		}
	}
}

// compared records a finished feature with one error more in the simple flow.
func compared(t *testing.T, s *Store, phase string, first string) string {
	t.Helper()
	id := add(t, s, phase)
	log := func(kind, flow string, v any) { must(t, second(s.Log.Append(kind, id, flow, v))) }
	script := Script{}
	for i := 1; i <= 10; i++ {
		script.Checks = append(script.Checks, Check{ID: i, Quote: "q", Text: "t"})
	}
	st, _ := s.State()
	must(t, s.saveScript(st.Features[id], script, false))
	if phase == Extra {
		return id
	}
	usd, from, to := 5.0, 10.0, 13.0
	e := Exam{Marks: map[string][]Mark{}, Annulled: map[int]string{}}
	for _, flow := range []string{Tuskfish, Simple} {
		log("start", flow, start{"HEAD", flow != first, &from})
		log("finish", flow, Finish{Delivered: true, Usage: Usage{USD: &usd}, Quota: &to})
		for i := 1; i <= 10; i++ {
			bad := flow == Simple && i <= 3
			m := Mark{ID: i, Passed: !bad, Seen: "vi"}
			if bad {
				m.Verdict, m.Cause = "error", fmt.Sprint(i)
			}
			e.Marks[flow] = append(e.Marks[flow], m)
		}
	}
	st, _ = s.State()
	e.Script = st.Features[id].Script.File
	must(t, s.saveExam(st.Features[id], e))
	return id
}

func TestFromTheLimitToTheVerdict(t *testing.T) {
	s := fresh(t)
	compared(t, s, Pilot, Tuskfish)
	refuse(t, "a limit with one pilot feature", second(s.FreezeLimit()))
	compared(t, s, Pilot, Tuskfish)
	usd, err := s.FreezeLimit() // 4 versions, 20 dollars, 12 points
	if err != nil || !close2(usd, 20.0/12*50) {
		t.Fatalf("limit = %v, %v", usd, err)
	}
	for range 3 {
		compared(t, s, App, Tuskfish)
	}
	for range 6 {
		compared(t, s, Tiebreak, Simple)
	}
	st, _ := s.State()
	refuse(t, "opening the script before the draw", st.mayExamine(st.Features["03"]))
	must(t, second(s.DrawOrder(Tiebreak)))
	refuse(t, "the account before the maintainer's answer", second(s.First()))

	var out bytes.Buffer
	step := func(input, command string) error {
		out.Reset()
		return (&CLI{Dir: s.Dir, Ask: ask.New(strings.NewReader(input), &out), Out: &out, SkipPackage: true}).Run(t.Context(), []string{command})
	}
	must(t, step("yes\n", "accept"))
	refuse(t, "the account without the extra requests", step("", "verdict"))
	extra := compared(t, s, Extra, Simple)
	for range 5 {
		compared(t, s, Extra, Simple)
	}
	refuse(t, "judging before the first account", step("", "judge"))
	must(t, step("", "verdict"))
	if strings.Contains(out.String(), "error") {
		t.Errorf("the first account told the numbers: %s", out.String())
	}
	refuse(t, "the extra round when it is not needed", second(s.Start(extra, Simple, "HEAD", nil)))
	refuse(t, "the verdict before the judgments", step("", "verdict"))
	must(t, step(strings.Repeat("1\n", 200), "judge"))
	if strings.Contains(out.String(), Tuskfish+"-") || strings.Contains(out.String(), Simple) {
		t.Errorf("the judgment told the flow: %s", out.String())
	}
	must(t, step("", "verdict"))
	if !strings.Contains(out.String(), "Verdict:") || !strings.Contains(out.String(), `You answered "yes"`) {
		t.Error(out.String())
	}
	refuse(t, "another answer after the totals", step("2\n", "accept"))
}

func TestDrop(t *testing.T) {
	s := fresh(t)
	id := add(t, s, App)
	begin(t, s, id, Tuskfish)
	refuse(t, "dropping an open version", s.Drop(id, "x"))
	end(t, s, id, Tuskfish)
	must(t, s.Drop(id, "I no longer want it"))
	st, _ := s.State()
	if len(st.counts()) != 0 {
		t.Error("a dropped feature still counts")
	}
}

func TestTuskfishRecords(t *testing.T) {
	s, state := fresh(t), t.TempDir()
	dir := state + "/me-app/001"
	must(t, os.MkdirAll(dir+"/interview/.claude/projects/x", 0o700))
	os.WriteFile(dir+"/state.json", []byte(`{"meter":"07"}`), 0o600)
	os.WriteFile(dir+"/interview/.claude/projects/x/a.jsonl", []byte(`{"type":"user","message":{"content":"oi"}}`), 0o600)
	os.WriteFile(dir+"/interview/.claude/.claude.json", []byte(`{"account":"x"}`), 0o600)
	from, err := tuskfishFeature(state, "07")
	must(t, err)
	must(t, s.keepRecords("07", Tuskfish, from))
	if got, _ := s.answers("07", Tuskfish); got != "- oi\n" {
		t.Errorf("answers = %q", got)
	}
	refuse(t, "a feature that tuskfish does not have", second(tuskfishFeature(state, "08")))
}
