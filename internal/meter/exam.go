package meter

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lbcosta/tuskfish/internal/agent"
	"github.com/lbcosta/tuskfish/internal/sandbox"
)

// Mark is what happened to one check in one version.
type Mark struct {
	ID      int    `json:"id"`
	Passed  bool   `json:"passed"`
	Seen    string `json:"seen"`
	Verdict string `json:"verdict,omitempty"` // of a failure: error or not-error
	Cause   string `json:"cause,omitempty"`
	Why     string `json:"why,omitempty"`
}

// Exam is the hidden script run on both versions of one feature.
type Exam struct {
	Script   string            `json:"script"`
	Annulled map[int]string    `json:"annulled"`
	Marks    map[string][]Mark `json:"marks"` // by flow
	Broken   map[string]bool   `json:"broken"`
}

// score returns the errors of one version, in ten checks, and how many checks
// were valid. Several symptoms of one cause are one error.
func (e Exam) score(flow string) (errs, valid float64) {
	if e.Broken[flow] {
		return 10, 10
	}
	causes := map[string]bool{}
	for _, m := range e.Marks[flow] {
		if e.Annulled[m.ID] != "" {
			continue
		}
		valid++
		if !m.Passed && m.Verdict == "error" {
			causes[plain(m.Cause)] = true
		}
	}
	return float64(len(causes)), valid
}

type examData struct {
	File string `json:"file"`
	SHA  string `json:"sha256"`
}

type (
	seen struct {
		ID     int    `json:"id"`
		Result string `json:"result" enum:"pass,fail,blocked"`
		Seen   string `json:"seen"`
	}
	sightings struct {
		Checks []seen `json:"checks"`
	}
	ruling struct {
		ID      int    `json:"id"`
		Verdict string `json:"verdict" enum:"error,not-error,ambiguous"`
		Cause   string `json:"cause"`
		Why     string `json:"why"`
	}
	rulings struct {
		Failures []ruling `json:"failures"`
	}
)

// Examine runs the hidden script on both versions of a feature. Nothing it
// finds is shown.
func (s *Store) Examine(ctx context.Context, id string) error {
	st, err := s.State()
	if err != nil {
		return err
	}
	f, err := st.feature(id)
	if err != nil {
		return err
	}
	if err := st.mayExamine(f); err != nil {
		return err
	}
	script, err := s.script(f)
	if err != nil {
		return err
	}
	e := Exam{Script: f.Script.File, Annulled: map[int]string{}, Marks: map[string][]Mark{}, Broken: map[string]bool{}}
	maps.Copy(e.Annulled, script.Annulled)
	if err := s.follows(ctx, st, f, script, &e); err != nil {
		return err
	}
	return s.saveExam(f, e)
}

func (s *Store) follows(ctx context.Context, st *State, f *Feature, script Script, e *Exam) error {
	flows := []string{Tuskfish, Simple}
	for _, flow := range flows {
		if err := s.checkBefore(ctx, f, flow, script, e); err != nil {
			return err
		}
	}
	for _, flow := range flows {
		if e.Broken[flow] = f.Flows[flow].Finish.Broken; e.Broken[flow] {
			continue
		}
		if err := s.checkAfter(ctx, st, f, flow, script, e); err != nil {
			return err
		}
	}
	return nil
}

// mayExamine keeps the script hidden until both versions of every feature are
// done. Only the pilot runs earlier, to see whether the script is hard enough.
func (st *State) mayExamine(f *Feature) error {
	if f.Request.Small {
		return errors.New("a small change has no script")
	}
	if !f.done() {
		return fmt.Errorf("both versions of feature %s must be ready", f.ID)
	}
	if f.Request.Phase == Pilot {
		return nil
	}
	// A feature of the extra round never starts before the first account.
	phase := Tiebreak
	if f.Request.Phase == Extra {
		phase = Extra
	}
	if err := st.finished(phase); err != nil {
		return fmt.Errorf("%w. The script only runs after the tiebreak, so that no error is fixed along the way", err)
	}
	return nil
}

func (f *Feature) done() bool {
	for _, flow := range []string{Tuskfish, Simple} {
		if v := f.Flows[flow]; v == nil || v.Finished == nil {
			return false
		}
	}
	return true
}

func packageName(id, flow, moment string) string {
	return strings.Join([]string{id, flow, moment}, "-")
}

// checkBefore annuls, in both versions, a check of an old function that was
// already broken in one of them before the feature.
func (s *Store) checkBefore(ctx context.Context, f *Feature, flow string, script Script, e *Exam) error {
	old := slices.DeleteFunc(script.valid(), func(c Check) bool { return c.Kind != fromOld || e.Annulled[c.ID] != "" })
	marks, err := s.follow(ctx, packageName(f.ID, flow, "before"), old, prompt("script-before"), e)
	if err != nil {
		return err
	}
	for _, m := range marks {
		if !m.Passed {
			e.Annulled[m.ID] = "the earlier function already did not work before the feature, in one of the versions"
		}
	}
	return nil
}

func (s *Store) checkAfter(ctx context.Context, st *State, f *Feature, flow string, script Script, e *Exam) error {
	checks := slices.DeleteFunc(script.valid(), func(c Check) bool { return e.Annulled[c.ID] != "" })
	marks, err := s.follow(ctx, packageName(f.ID, flow, "after"), checks, "", e)
	if err != nil {
		return err
	}
	return s.judge(ctx, st, f, flow, checks, marks, e)
}

// follow makes an agent follow the checks, and follows again the ones that
// failed. Only a check that fails twice is a failure.
func (s *Store) follow(ctx context.Context, name string, checks []Check, extra string, e *Exam) ([]Mark, error) {
	first, err := s.walk(ctx, name, checks, extra, "1")
	if err != nil {
		return nil, err
	}
	failed := slices.DeleteFunc(slices.Clone(checks), func(c Check) bool { return first[c.ID].Result == "pass" })
	again, err := s.walk(ctx, name, failed, extra, "2")
	if err != nil {
		return nil, err
	}
	var out []Mark
	for _, c := range checks {
		last := first[c.ID]
		if a, ok := again[c.ID]; ok {
			last = a
		}
		if last.Result == "blocked" {
			e.Annulled[c.ID] = "could not follow the check: " + last.Seen
			continue
		}
		out = append(out, Mark{ID: c.ID, Passed: last.Result == "pass", Seen: last.Seen})
	}
	return out, nil
}

// walk opens one copy of the app for each check and one session for them all.
func (s *Store) walk(ctx context.Context, name string, checks []Check, extra, turn string) (map[int]seen, error) {
	if len(checks) == 0 {
		return map[int]seen{}, nil
	}
	empty := make([]bool, len(checks))
	for i, c := range checks {
		empty[i] = c.Start == "empty"
	}
	copies, err := s.openCopies(ctx, name, empty)
	if err != nil {
		return nil, err
	}
	defer closeAll(copies)
	app, err := s.app()
	if err != nil {
		return nil, err
	}
	var list strings.Builder
	list.WriteString(prompt("script-run") + extra + "\n# The checks\n\n")
	hosts := make([]string, len(copies))
	for i, c := range checks {
		if err := s.Join(ctx, copies[i].container); err != nil {
			return nil, err
		}
		hosts[i] = copies[i].container
		fmt.Fprintf(&list, "## Check %d\n\nAddress: http://%s:%d/\n%s\n\n", c.ID, hosts[i], app.Port, c.Text)
	}
	return s.browse(ctx, list.String(), s.path("results", "shots", name+"-"+turn), checks, hosts)
}

func (s *Store) browse(ctx context.Context, request, shots string, checks []Check, hosts []string) (map[int]seen, error) {
	dir, err := os.MkdirTemp("", "tuskfish-meter-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := os.MkdirAll(filepath.Join(dir, "shots"), 0o700); err != nil {
		return nil, err
	}
	all, err := converse[sightings](ctx, s, "runner", agent.Session{
		Prompt: request, Dir: dir, Image: sandbox.Browser, Tools: []string{"Bash", "Read", "Write", "Edit"}, Direct: hosts,
	})
	if err != nil {
		return nil, err
	}
	if err := saveShots(filepath.Join(dir, "shots"), shots); err != nil {
		return nil, err
	}
	out := map[int]seen{}
	for _, x := range all.Checks {
		out[x.ID] = x
	}
	for _, c := range checks {
		if out[c.ID].Result == "" {
			out[c.ID] = seen{ID: c.ID, Result: "blocked", Seen: "the agent did not answer about it"}
		}
	}
	return out, nil
}

// saveShots replaces the pictures of an earlier try that was interrupted.
func saveShots(from, to string) error {
	if err := os.RemoveAll(to); err != nil {
		return err
	}
	if err := os.MkdirAll(to, 0o700); err != nil {
		return err
	}
	return os.CopyFS(to, os.DirFS(from))
}

// judge separates real errors from failures that are not the app's fault.
func (s *Store) judge(ctx context.Context, st *State, f *Feature, flow string, checks []Check, marks []Mark, e *Exam) error {
	list := failures(checks, marks)
	e.Marks[flow] = marks
	if list == "" {
		return nil
	}
	said, err := s.answers(f.ID, flow)
	if err != nil {
		return err
	}
	r, err := consult[rulings](ctx, s, "reviewer", prompt("script-judge")+"\n"+material(st, f)+
		"# What the maintainer said to the builders of this app\n\n"+orElse(said, "Nothing.\n")+"\n# The failures\n\n"+list)
	if err != nil {
		return err
	}
	return settle(marks, r.Failures, e)
}

func failures(checks []Check, marks []Mark) string {
	var list strings.Builder
	for _, c := range checks {
		k := slices.IndexFunc(marks, func(m Mark) bool { return m.ID == c.ID && !m.Passed })
		if k >= 0 {
			fmt.Fprintf(&list, "## Check %d\n\nQuote, from request %s: %q\n%s\n\nWhat the tester saw: %s\n\n", c.ID, c.Source, c.Quote, c.Text, marks[k].Seen)
		}
	}
	return list.String()
}

// settle writes each ruling into the marks. An ambiguous check is annulled in
// both versions, never in one.
func settle(marks []Mark, rs []ruling, e *Exam) error {
	for i := range marks {
		m := &marks[i]
		k := slices.IndexFunc(rs, func(x ruling) bool { return x.ID == m.ID })
		switch {
		case m.Passed:
		case k < 0:
			return fmt.Errorf("the judge did not answer about check %d. Run it again", m.ID)
		case rs[k].Verdict == "ambiguous":
			e.Annulled[m.ID] = "ambiguous: " + rs[k].Why
		default:
			m.Verdict, m.Cause, m.Why = rs[k].Verdict, orElse(rs[k].Cause, fmt.Sprint(m.ID)), rs[k].Why
		}
	}
	return nil
}

func (s *Store) saveExam(f *Feature, e Exam) error {
	name := f.ID + "-" + s.Now().Format("20060102T150405") + ".json"
	if err := os.MkdirAll(s.path("results"), 0o700); err != nil {
		return err
	}
	if err := writeJSON(s.path("results", name), e); err != nil {
		return err
	}
	h, err := fileSHA(s.path("results", name))
	if err != nil {
		return err
	}
	_, err = s.Log.Append("exam", f.ID, "", examData{name, h})
	return err
}

func (s *Store) exam(f *Feature) (Exam, error) {
	var e Exam
	if f.Exam == nil {
		return e, fmt.Errorf("the script of feature %s has not run yet. Run: meter run %s", f.ID, f.ID)
	}
	return e, s.sealed("results/"+f.Exam.File, f.Exam.SHA, &e)
}

// enough is the share of errors that the simple flow must reach for tuskfish to
// have something to win.
const enough = 0.15

// Difficulty runs the scripts of the last two pilot features and answers only
// whether they are hard enough. The first "no" makes every script harder, once.
func (s *Store) Difficulty(ctx context.Context) (bool, error) {
	hard, st, err := s.hardEnough(ctx)
	if err != nil || hard || st.Harder {
		return hard, err
	}
	if _, err := s.Log.Append("harder", "", "", struct{}{}); err != nil {
		return false, err
	}
	hard, _, err = s.hardEnough(ctx)
	return hard, err
}

func (s *Store) hardEnough(ctx context.Context) (bool, *State, error) {
	st, err := s.State()
	if err != nil {
		return false, nil, err
	}
	two, err := st.lastPilots()
	if err != nil {
		return false, st, err
	}
	errs, valid := 0.0, 0.0
	for _, f := range two {
		if f, err = s.examined(ctx, st, f); err != nil {
			return false, st, err
		}
		e, err := s.exam(f)
		if err != nil {
			return false, st, err
		}
		n, v := e.score(Simple)
		errs, valid = errs+n, valid+v
	}
	return valid > 0 && errs/valid >= enough, st, nil
}

// examined brings the script to the current level and runs it, if needed.
func (s *Store) examined(ctx context.Context, st *State, f *Feature) (*Feature, error) {
	if f.Script == nil || f.Script.Harder != st.Harder {
		if err := s.WriteScript(ctx, f.ID, true); err != nil {
			return nil, err
		}
	} else if f.Exam != nil {
		return f, nil
	}
	if err := s.Examine(ctx, f.ID); err != nil {
		return nil, err
	}
	now, err := s.State()
	if err != nil {
		return nil, err
	}
	return now.feature(f.ID)
}

func (st *State) lastPilots() ([]*Feature, error) {
	var out []*Feature
	for _, id := range st.Order {
		if f := st.Features[id]; f.Request.Phase == Pilot && !f.Request.Small && f.Dropped == "" && f.done() {
			out = append(out, f)
		}
	}
	if len(out) < 2 {
		return nil, errors.New("the pilot needs 2 features ready on both flows")
	}
	return out[len(out)-2:], nil
}
