package meter

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/lbcosta/tuskfish/internal/telemetry"
)

// FixedSentence goes with every request in the simple flow.
const FixedSentence = "Com o plano aprovado, implemente, escreva os testes e rode todos."

// AddRequest stores a request and gives it the next number. In the counted
// phase of the app it also draws whether Gemini reads this spec.
func (s *Store) AddRequest(r Request) (string, error) {
	if slices.Contains([]string{r.Want, r.Purpose, r.Done, r.Avoid}, "") {
		return "", errors.New("the request has an empty field")
	}
	if !slices.Contains([]string{Pilot, App, Tiebreak, Extra}, r.Phase) {
		return "", fmt.Errorf("unknown phase: %s", r.Phase)
	}
	st, err := s.State()
	if err != nil {
		return "", err
	}
	id := fmt.Sprintf("%02d", len(st.Order)+1)
	if _, err := s.Log.Append("request", id, "", r); err != nil {
		return "", err
	}
	on := true
	if r.Phase == App && !r.Small {
		if on, err = s.drawReading(st); err != nil {
			return "", err
		}
	}
	_, err = s.Log.Append("reading", id, "", reading{on})
	return id, err
}

// drawReading skips the reading in one of every four counted features. Drawing
// one at a time, with the chance of what is left in the group, gives each
// position the same probability and leaves no future draw stored anywhere.
func (s *Store) drawReading(st *State) (bool, error) {
	var group []*Feature
	for _, id := range st.Order {
		if f := st.Features[id]; f.Request.Phase == App && f.counted() {
			group = append(group, f)
		}
	}
	group = group[len(group)/4*4:]
	if slices.ContainsFunc(group, func(f *Feature) bool { return f.Reading != nil && !*f.Reading }) {
		return true, nil
	}
	n, err := s.Pick(4 - len(group))
	return n != 0, err
}

// AddChange stores a request that came later and returns its number.
func (s *Store) AddChange(feature string, c Change) (string, error) {
	st, err := s.State()
	if err != nil {
		return "", err
	}
	f, err := st.feature(feature)
	if err != nil {
		return "", err
	}
	if !slices.Contains([]string{DuringPlan, DuringPR, AfterMerge}, c.When) {
		return "", fmt.Errorf("unknown moment: %s", c.When)
	}
	if slices.ContainsFunc([]string{Tuskfish, Simple}, func(flow string) bool { v := f.Flows[flow]; return v != nil && v.Second }) {
		return "", errors.New("the idea came up in the second version: the first one already ended without it. Note it for after the comparison, and do not build it now")
	}
	if c.Contradicts != "" && !strings.Contains(plain(f.Request.text()), plain(c.Contradicts)) {
		return "", fmt.Errorf("this sentence is not in request %s: %q", feature, c.Contradicts)
	}
	if len(f.Changes) >= 26 {
		return "", errors.New("too many new requests for one feature")
	}
	c.ID = feature + "abcdefghijklmnopqrstuvwxyz"[len(f.Changes):][:1]
	_, err = s.Log.Append("change", feature, "", c)
	return c.ID, err
}

func (r Request) text() string {
	return strings.Join([]string{r.Want, r.Purpose, r.Done, r.Avoid}, "\n")
}

func plain(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// DrawOrder picks which of the six features tuskfish builds first in the
// tiebreak or in the extra round. All six requests must exist already.
func (s *Store) DrawOrder(phase string) (string, error) {
	st, err := s.State()
	if err != nil {
		return "", err
	}
	if phase != Tiebreak && phase != Extra {
		return "", fmt.Errorf("phase %s has no order to draw", phase)
	}
	if _, done := st.Drawn[phase]; done {
		return "", errors.New("the order of this phase was already drawn")
	}
	var ids []string
	for _, id := range st.Order {
		if f := st.Features[id]; f.Request.Phase == phase && f.counted() {
			ids = append(ids, id)
		}
	}
	if len(ids) != 6 {
		return "", fmt.Errorf("the phase needs 6 written requests before the draw, and there are %d", len(ids))
	}
	n, err := s.Pick(6)
	if err != nil {
		return "", err
	}
	_, err = s.Log.Append("order", phase, "", order{ids[n], ids})
	return ids[n], err
}

func other(flow string) string {
	if flow == Tuskfish {
		return Simple
	}
	return Tuskfish
}

// Start opens one version of a feature.
func (s *Store) Start(feature, flow, commit string, quota *float64) (*Feature, error) {
	st, err := s.State()
	if err != nil {
		return nil, err
	}
	f, err := st.feature(feature)
	if err != nil {
		return nil, err
	}
	if f.Request.Phase == Extra && f.counted() && (st.First == nil || !st.First.Extra) {
		return nil, errors.New("the extra round only happens if the first count gives \"no proof\"")
	}
	for _, check := range []error{checkFlow(flow), st.checkOpen(flow), checkOnce(f, flow), st.checkOrder(f, flow), s.checkNight(f, flow)} {
		if check != nil {
			return nil, check
		}
	}
	_, err = s.Log.Append("start", feature, flow, start{commit, f.Flows[other(flow)] != nil, quota})
	return f, err
}

func checkFlow(flow string) error {
	if flow != Tuskfish && flow != Simple {
		return fmt.Errorf("unknown flow: %s. Use %s or %s", flow, Tuskfish, Simple)
	}
	return nil
}

func (st *State) checkOpen(flow string) error {
	for _, id := range st.Order {
		if v := st.Features[id].Flows[flow]; v != nil && v.Finished == nil {
			return fmt.Errorf("feature %s is still open on this flow. End it with: meter finish %s %s", id, id, flow)
		}
	}
	return nil
}

func checkOnce(f *Feature, flow string) error {
	if f.Flows[flow] != nil {
		return fmt.Errorf("feature %s was already done on this flow", f.ID)
	}
	return nil
}

func (st *State) checkOrder(f *Feature, flow string) error {
	first := Tuskfish
	switch f.Request.Phase {
	case Pilot:
		return nil
	case Tiebreak, Extra:
		drawn, ok := st.Drawn[f.Request.Phase]
		if !ok && f.counted() {
			return fmt.Errorf("the order of this phase was not drawn yet. Run: meter order %s", f.Request.Phase)
		}
		if drawn.TuskfishFirst != f.ID {
			first = Simple
		}
	}
	if flow != first && f.Flows[first] == nil {
		return fmt.Errorf("feature %s starts with the %s flow", f.ID, first)
	}
	return nil
}

// checkNight keeps at least one night between the two versions.
func (s *Store) checkNight(f *Feature, flow string) error {
	v := f.Flows[other(flow)]
	if v == nil || f.Request.Phase == Pilot {
		return nil
	}
	if v.Finished == nil {
		return fmt.Errorf("the first version of feature %s has not ended yet", f.ID)
	}
	day := func(t time.Time) string { return t.Local().Format(time.DateOnly) }
	if day(*v.Finished) == day(s.Now()) {
		return errors.New("the first version ended today. A night must pass between the two")
	}
	return nil
}

func (s *Store) open(feature, flow string) (*Feature, *Version, error) {
	st, err := s.State()
	if err != nil {
		return nil, nil, err
	}
	f, err := st.feature(feature)
	if err != nil {
		return nil, nil, err
	}
	v := f.Flows[flow]
	if v == nil || v.Finished != nil {
		return nil, nil, fmt.Errorf("feature %s is not open on the %s flow", feature, flow)
	}
	return f, v, nil
}

// Drop takes a feature out of both sides, before any result is known.
func (s *Store) Drop(id, why string) error {
	st, err := s.State()
	if err != nil {
		return err
	}
	f, err := st.feature(id)
	if err != nil {
		return err
	}
	if why == "" || f.Dropped != "" || f.Exam != nil {
		return errors.New("a feature can only be left out with a reason, once, and before its script runs")
	}
	for flow, v := range f.Flows {
		if v.Finished == nil {
			return fmt.Errorf("close the open version first: meter finish %s %s", id, flow)
		}
	}
	_, err = s.Log.Append("drop", id, "", dropData{why})
	return err
}

// finished tells whether every counted feature up to a phase has both versions.
func (st *State) finished(phase string) error {
	if _, drawn := st.Drawn[phase]; !drawn {
		return errors.New("the tiebreak was not drawn yet")
	}
	for _, id := range st.Order {
		f := st.Features[id]
		if f.counted() && !f.done() && (f.Request.Phase != Extra || phase == Extra) {
			return fmt.Errorf("feature %s has not ended on both flows yet", id)
		}
	}
	return nil
}

// AddCorrection records something fixed after the PR opened.
func (s *Store) AddCorrection(feature, flow string, c Correction) error {
	if _, _, err := s.open(feature, flow); err != nil {
		return err
	}
	if !slices.Contains([]string{"rework", "new", "unknown"}, c.Class) {
		return fmt.Errorf("unknown classification: %s", c.Class)
	}
	_, err := s.Log.Append("correction", feature, flow, c)
	return err
}

// usage reads the telemetry of one version. What cannot be priced leaves the
// cost blank instead of an estimate.
func (s *Store) usage(feature, flow string) (Usage, error) {
	events, err := s.events(feature, flow)
	if err != nil {
		return Usage{}, err
	}
	prices, err := s.prices()
	if err != nil {
		return Usage{}, err
	}
	u := Usage{Interventions: telemetry.Interventions(events)}
	calls, err := telemetry.Calls(events)
	if err != nil {
		u.Problem = err.Error()
		return u, nil
	}
	u.Calls = len(calls)
	total, seen := 0.0, map[string]bool{}
	for _, c := range calls {
		usd, err := prices.Cost(c)
		if err != nil {
			u.Problem = err.Error()
			return u, nil
		}
		total += usd
		seen[strings.TrimSpace(c.Step+" "+c.Model+" "+c.Effort)] = true
	}
	for m := range seen {
		u.Models = append(u.Models, m)
	}
	sort.Strings(u.Models)
	if len(calls) == 0 {
		u.Problem = "no call in the telemetry"
		return u, nil
	}
	u.USD = &total
	return u, nil
}

// CloseVersion records the end of one version and freezes its cost.
func (s *Store) CloseVersion(feature, flow string, fin Finish) (Usage, error) {
	if _, _, err := s.open(feature, flow); err != nil {
		return Usage{}, err
	}
	if !fin.Delivered && fin.Reason == "" {
		return Usage{}, errors.New("a version that stopped without a merge needs the reason")
	}
	u, err := s.usage(feature, flow)
	if err != nil {
		return u, err
	}
	fin.Usage = u
	_, err = s.Log.Append("finish", feature, flow, fin)
	return u, err
}

// Message is the first message of the simple flow: the original request, the
// changes that came during the plan of the first version, and the fixed sentence.
func Message(f *Feature) string {
	var b strings.Builder
	r := f.Request
	for _, p := range [][2]string{{"What I want", r.Want}, {"What it is for", r.Purpose}, {"How I know it is ready", r.Done}, {"What I do not want", r.Avoid}} {
		fmt.Fprintf(&b, "%s: %s\n", p[0], p[1])
	}
	for _, c := range f.Changes {
		if c.When != DuringPlan {
			continue
		}
		fmt.Fprintf(&b, "\nPedido novo: %s\n", c.Text)
		if c.Contradicts != "" {
			fmt.Fprintf(&b, "Ele substitui este trecho: %q\n", c.Contradicts)
		}
	}
	b.WriteString("\n" + FixedSentence + "\n")
	return b.String()
}

// Expensive lists the versions that cost more than 3 times the median of
// their own flow. It is only a warning.
func Expensive(st *State) []string {
	var out []string
	for _, flow := range []string{Tuskfish, Simple} {
		costs := map[string]float64{}
		for id, f := range st.Features {
			if v := f.Flows[flow]; v != nil && !f.Request.Small && v.Finish.Usage.USD != nil {
				costs[id] = *v.Finish.Usage.USD
			}
		}
		limit := 3 * median(costs)
		for _, id := range st.Order {
			if usd, ok := costs[id]; ok && len(costs) >= 3 && usd > limit {
				out = append(out, id+" ("+flow+")")
			}
		}
	}
	return out
}

func median(m map[string]float64) float64 {
	xs := make([]float64, 0, len(m))
	for _, x := range m {
		xs = append(xs, x)
	}
	if len(xs) == 0 {
		return 0
	}
	sort.Float64s(xs)
	return (xs[(len(xs)-1)/2] + xs[len(xs)/2]) / 2
}
