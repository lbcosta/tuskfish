package meter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
)

// Kinds of checks in the hidden script.
const (
	fromRequest = "request"
	fromLimit   = "limit"
	fromOld     = "old"
)

// Check is one item of the hidden script.
type Check struct {
	ID     int    `json:"id"`
	Kind   string `json:"kind" enum:"request,limit,old"`
	Source string `json:"source" doc:"Number of the request that the quote was copied from."`
	Quote  string `json:"quote" doc:"Copied word for word from that request."`
	Start  string `json:"start" enum:"empty,sample"`
	Text   string `json:"text" doc:"What a person does and sees, in English."`
}

// Script is the list of checks of one feature. Annulled maps the number of a
// check that no longer counts, in both versions, to the reason.
type Script struct {
	Checks   []Check        `json:"checks"`
	Annulled map[int]string `json:"annulled"`
}

func (s Script) valid() []Check {
	return slices.DeleteFunc(slices.Clone(s.Checks), func(c Check) bool { return s.Annulled[c.ID] != "" })
}

// scriptData is what the ledger keeps about a script. The text stays in a file
// that the maintainer does not open.
type scriptData struct {
	File    string   `json:"file"`
	SHA     string   `json:"sha256"`
	Harder  bool     `json:"harder"`
	Applied []string `json:"applied"` // changes already taken into account
}

const maxRounds = 4

type (
	draft struct {
		Checks []Check `json:"checks"`
	}
	opinion struct {
		ID      int    `json:"id"`
		OK      bool   `json:"ok"`
		Problem string `json:"problem"`
	}
	review struct {
		Checks []opinion `json:"checks"`
	}
	decision struct {
		ID     int    `json:"id"`
		Action string `json:"action" enum:"keep,trim,replace,annul"`
		Source string `json:"source"`
		Quote  string `json:"quote"`
		Start  string `json:"start" enum:"empty,sample"`
		Text   string `json:"text"`
	}
	decisions struct {
		Checks []decision `json:"checks"`
	}
)

// sources maps the number of each request that a check may quote to its text.
func sources(st *State, f *Feature) map[string]string {
	out := map[string]string{}
	for _, id := range st.Order {
		g := st.Features[id]
		out[id] = g.Request.text()
		for _, c := range g.Changes {
			out[c.ID] = c.Text
		}
		if g == f {
			break
		}
	}
	return out
}

// functions lists what the app should already do, taken only from the earlier
// requests, never from the app.
func functions(st *State, f *Feature) string {
	var b strings.Builder
	for _, id := range st.Order {
		if id == f.ID {
			break
		}
		describeRequest(&b, st.Features[id])
	}
	return b.String()
}

func describeRequest(b *strings.Builder, f *Feature) {
	r := f.Request
	fmt.Fprintf(b, "Request %s:\n- What the person wants: %s\n- What it is for: %s\n- How they know it is ready: %s\n- What they do NOT want: %s\n", f.ID, r.Want, r.Purpose, r.Done, r.Avoid)
	for _, c := range f.Changes {
		fmt.Fprintf(b, "Request %s, made later: %s\n", c.ID, c.Text)
		if c.Contradicts != "" {
			fmt.Fprintf(b, "It replaces this sentence: %q\n", c.Contradicts)
		}
	}
	b.WriteString("\n")
}

func material(st *State, f *Feature) string {
	var b strings.Builder
	b.WriteString("# The request of this feature\n\n")
	describeRequest(&b, f)
	if old := functions(st, f); old != "" {
		b.WriteString("# Earlier requests, already in the app\n\n" + old)
	}
	return b.String()
}

// kinds is how many checks of each kind a script has. The first feature has no
// old function to check, so the request takes that place.
func kinds(st *State, f *Feature) map[string]int {
	if st.Order[0] == f.ID {
		return map[string]int{fromRequest: 8, fromLimit: 2}
	}
	return map[string]int{fromRequest: 6, fromLimit: 2, fromOld: 2}
}

// problems are the mistakes that need no judgment to find.
func (c Check) problems(f *Feature, from map[string]string) []string {
	var p []string
	text, known := from[c.Source]
	switch {
	case !known:
		p = append(p, "there is no request "+c.Source)
	case plain(c.Quote) == "" || !strings.Contains(plain(text), plain(c.Quote)):
		p = append(p, "the quote is not in request "+c.Source)
	}
	if (c.Kind == fromOld) == strings.HasPrefix(c.Source, f.ID) {
		p = append(p, "a check of kind "+c.Kind+" cannot quote request "+c.Source)
	}
	if strings.TrimSpace(c.Text) == "" {
		p = append(p, "the text is empty")
	}
	return p
}

func miscounted(checks []Check, want map[string]int) string {
	got := map[string]int{}
	for _, c := range checks {
		got[c.Kind]++
	}
	for _, k := range []string{fromRequest, fromLimit, fromOld} {
		if got[k] != want[k] {
			return fmt.Sprintf("the script needs %d checks of kind %s and has %d", want[k], k, got[k])
		}
	}
	return ""
}

// WriteScript writes the hidden script of a feature, or brings it up to date
// with the changes that came after it. again throws the current one away.
func (s *Store) WriteScript(ctx context.Context, id string, again bool) error {
	st, err := s.State()
	if err != nil {
		return err
	}
	f, err := st.feature(id)
	if err != nil {
		return err
	}
	if f.Script != nil && !again {
		return s.reviseScript(ctx, st, f)
	}
	if !again && len(f.Flows) > 0 {
		return errors.New("the code of this feature already started, and the script must come before it")
	}
	script, err := s.newScript(ctx, st, f)
	if err != nil {
		return err
	}
	return s.saveScript(f, script, st.Harder)
}

func (s *Store) newScript(ctx context.Context, st *State, f *Feature) (Script, error) {
	want := kinds(st, f)
	ask := fmt.Sprintf("Write %d checks of kind request, %d of kind limit and %d of kind old, numbered from 1.\n",
		want[fromRequest], want[fromLimit], want[fromOld])
	rules := prompt("script-write")
	if st.Harder {
		rules += "\n" + prompt("script-harder")
	}
	news := ""
	for range maxRounds {
		d, err := consult[draft](ctx, s, "writer", rules+"\n"+ask+"\n"+material(st, f)+news)
		if err != nil {
			return Script{}, err
		}
		for i := range d.Checks {
			d.Checks[i].ID = i + 1
		}
		bad, err := s.criticize(ctx, st, f, d.Checks, miscounted(d.Checks, want))
		if err != nil {
			return Script{}, err
		}
		if len(bad) == 0 {
			return Script{Checks: d.Checks, Annulled: map[int]string{}}, nil
		}
		news = "\n# Your last script\n\n" + indent(d) + "\nThe reviewer refused the parts below. Send the whole script again, changing only what is needed to fix them.\n- " + strings.Join(bad, "\n- ") + "\n"
	}
	return Script{}, errors.New("the writer and the reviewer of the script did not agree. Try again: meter script " + f.ID)
}

// criticize returns what is wrong with the checks. The reviewer is another
// session, and is asked only when the cheap rules pass.
func (s *Store) criticize(ctx context.Context, st *State, f *Feature, checks []Check, count string) ([]string, error) {
	bad := mistakes(f, checks, sources(st, f), count)
	if len(bad) > 0 || len(checks) == 0 {
		return bad, nil
	}
	r, err := consult[review](ctx, s, "reviewer", prompt("script-review")+"\n"+material(st, f)+"# The checks\n\n"+indent(draft{checks}))
	if err != nil {
		return nil, err
	}
	said := map[int]opinion{}
	for _, o := range r.Checks {
		said[o.ID] = o
	}
	for _, c := range checks {
		if o, answered := said[c.ID]; !answered || !o.OK {
			bad = append(bad, fmt.Sprintf("check %d: %s", c.ID, orElse(o.Problem, "the reviewer refused it without a reason")))
		}
	}
	return bad, nil
}

func mistakes(f *Feature, checks []Check, from map[string]string, count string) []string {
	var bad []string
	if count != "" {
		bad = append(bad, count)
	}
	for _, c := range checks {
		for _, p := range c.problems(f, from) {
			bad = append(bad, fmt.Sprintf("check %d: %s", c.ID, p))
		}
	}
	return bad
}

func orElse(s, other string) string {
	if s == "" {
		return other
	}
	return s
}

// pending are the changes of mind that the script does not reflect yet.
func (f *Feature) pending() []Change {
	if f.Script == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(f.Changes), func(c Change) bool {
		return c.Contradicts == "" || slices.Contains(f.Script.Applied, c.ID)
	})
}

func (s *Store) reviseScript(ctx context.Context, st *State, f *Feature) error {
	changes := f.pending()
	if len(changes) == 0 {
		return errors.New("the script of this feature is already done")
	}
	script, err := s.script(f)
	if err != nil {
		return err
	}
	// After the plan there is code, and a new check would come too late to be fair.
	code := slices.ContainsFunc(changes, func(c Change) bool { return c.When != DuringPlan })
	rules := prompt("script-revise") + "\n" + prompt("script-write") + "\n"
	if code {
		rules += "The code already exists, so `replace` is not available: use `annul`.\n\n"
	} else {
		rules += "There is no code yet, so `annul` is not available: use `replace`.\n\n"
	}
	news := ""
	for range maxRounds {
		d, err := consult[decisions](ctx, s, "writer", rules+material(st, f)+"# The checks\n\n"+indent(draft{script.valid()})+news)
		if err != nil {
			return err
		}
		next, touched, bad := revised(script, d, code)
		if len(bad) == 0 {
			if bad, err = s.criticize(ctx, st, f, touched, ""); err != nil {
				return err
			}
		}
		if len(bad) == 0 {
			return s.saveScript(f, next, f.Script.Harder)
		}
		news = "\n# Your last answer\n\n" + indent(d) + "\nIt was refused. Answer about every check again.\n- " + strings.Join(bad, "\n- ") + "\n"
	}
	return errors.New("the writer and the reviewer of the script did not agree. Try again: meter script " + f.ID)
}

// revised changes a copy of the script. touched are the checks with a new text.
func revised(s Script, d decisions, code bool) (next Script, touched []Check, bad []string) {
	next = Script{Checks: slices.Clone(s.Checks), Annulled: map[int]string{}}
	maps.Copy(next.Annulled, s.Annulled)
	// A new check needs code that does not exist yet; an annulled one, code that does.
	allowed := map[string]bool{"keep": true, "trim": true, "replace": !code, "annul": code}
	said := map[int]decision{}
	for _, x := range d.Checks {
		said[x.ID] = x
	}
	for i, c := range next.Checks {
		if next.Annulled[c.ID] != "" {
			continue
		}
		x := said[c.ID]
		switch {
		case !allowed[x.Action]:
			bad = append(bad, fmt.Sprintf("check %d: %q is not available", c.ID, x.Action))
		case x.Action == "annul":
			next.Annulled[c.ID] = "the request changed after the code"
		case x.Action != "keep":
			next.Checks[i] = Check{ID: c.ID, Kind: c.Kind, Source: x.Source, Quote: x.Quote, Start: x.Start, Text: x.Text}
			touched = append(touched, next.Checks[i])
		}
	}
	return next, touched, bad
}

// saveScript keeps every version of the script and its hash.
func (s *Store) saveScript(f *Feature, script Script, harder bool) error {
	if err := os.MkdirAll(s.path("scripts"), 0o700); err != nil {
		return err
	}
	n := 1
	for ; ; n++ {
		if _, err := os.Stat(s.path("scripts", fmt.Sprintf("%s-v%d.json", f.ID, n))); errors.Is(err, os.ErrNotExist) {
			break
		} else if err != nil {
			return err
		}
	}
	d := scriptData{File: fmt.Sprintf("%s-v%d.json", f.ID, n), Harder: harder, Applied: []string{}}
	for _, c := range f.Changes {
		if c.Contradicts != "" {
			d.Applied = append(d.Applied, c.ID)
		}
	}
	if err := writeJSON(s.path("scripts", d.File), script); err != nil {
		return err
	}
	var err error
	if d.SHA, err = fileSHA(s.path("scripts", d.File)); err != nil {
		return err
	}
	_, err = s.Log.Append("script", f.ID, "", d)
	return err
}

// script reads the current script, and refuses one that was edited.
func (s *Store) script(f *Feature) (Script, error) {
	var out Script
	if f.Script == nil {
		return out, fmt.Errorf("feature %s has no script yet. Run: meter script %s", f.ID, f.ID)
	}
	return out, s.sealed("scripts/"+f.Script.File, f.Script.SHA, &out)
}

// sealed reads a file whose hash is in the ledger.
func (s *Store) sealed(name, want string, to any) error {
	b, err := os.ReadFile(s.path(strings.Split(name, "/")...))
	if err != nil {
		return err
	}
	if sha(b) != want {
		return fmt.Errorf("the file %s changed after it was stored", name)
	}
	return json.Unmarshal(b, to)
}

// ready refuses to start or finish a version while its script is missing or late.
func (f *Feature) ready() error {
	if f.Request.Small {
		return nil
	}
	if f.Script == nil {
		return fmt.Errorf("the hidden script is missing. Run first: meter script %s", f.ID)
	}
	if len(f.pending()) > 0 {
		return fmt.Errorf("a new request contradicts the original, and the script does not know it yet. Run first: meter script %s", f.ID)
	}
	return nil
}

func indent(v any) string {
	b, _ := json.MarshalIndent(v, "", " ") // plain structs always encode
	return string(b) + "\n"
}
