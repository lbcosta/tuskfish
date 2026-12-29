package meter

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/agent"
	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/login"
	"github.com/lbcosta/tuskfish/internal/sandbox"
)

// people answers the meter's sessions. Each field may be nil in a test that
// must not open that session.
type people struct {
	t       *testing.T
	asked   []string
	write   func(prompt string) any
	review  func(prompt string) any
	browser func(prompt string) any
}

func (p *people) Image(_ context.Context, name string) (string, error) { return name, nil }
func (p *people) EnsureNetwork(context.Context) error                  { return nil }
func (p *people) Run(_ context.Context, b sandbox.Box) error {
	text, _ := io.ReadAll(b.Stdin)
	prompt, command := string(text), strings.Join(b.Command, " ")
	p.asked = append(p.asked, prompt)
	do, model := p.write, "m-writer"
	switch {
	case b.Image == sandbox.Browser:
		do, model = p.browser, "m-runner"
	case strings.Contains(command, "m-reviewer"):
		do, model = p.review, "m-reviewer"
	}
	if do == nil {
		p.t.Fatalf("unexpected session of %s", model)
	}
	answer, _ := json.Marshal(do(prompt))
	_, err := fmt.Fprintf(b.Stdout, `{"type":"result","subtype":"success","num_turns":1,"structured_output":%s,"modelUsage":{%q:{}}}`+"\n", answer, model)
	return err
}

func (p *people) join(s *Store) {
	p.t.Helper()
	logins := login.Store{Dir: p.t.TempDir()}
	must(p.t, logins.SaveClaude("sk-ant-oat01-"+strings.Repeat("a", 60)))
	s.Agents = &agent.Runner{Containers: p, Logins: logins, LogDir: p.t.TempDir(), Record: func(string, any) error { return nil }}
	s.Join = func(context.Context, string) error { return nil }
}

func configure(t *testing.T, s *Store) {
	t.Helper()
	models := map[string]config.Model{}
	for _, r := range roles {
		models[r] = config.Model{Model: "m-" + r, Effort: "low"}
	}
	must(t, os.MkdirAll(s.path("sample"), 0o700))
	os.WriteFile(s.path("sample", "items.txt"), []byte("Pão"), 0o600)
	must(t, writeJSON(s.path("config.json"), AppConfig{
		Dockerfile: "Dockerfile", Port: 8080, HomeText: "Meus estudos", DataPath: "/data", SampleData: "sample", Models: models,
	}))
}

// good is a script for the first feature: 8 of the request and 2 limits.
func good() draft {
	var d draft
	for i := range 10 {
		c := Check{ID: i + 1, Kind: fromRequest, Source: "01", Quote: "total do dia", Start: "empty", Text: fmt.Sprintf("verification %d", i+1)}
		if i > 7 {
			c.Kind = fromLimit
		}
		d.Checks = append(d.Checks, c)
	}
	return d
}

func approve(prompt string) any {
	var r review
	for i := 1; i <= 10; i++ {
		if strings.Contains(prompt, fmt.Sprintf(`"id": %d,`, i)) {
			r.Checks = append(r.Checks, opinion{ID: i, OK: true})
		}
	}
	return r
}

func TestScriptNeedsAnAgreement(t *testing.T) {
	s := fresh(t)
	configure(t, s)
	id := add(t, s, Pilot)
	tries, reviews := 0, 0
	p := &people{t: t, write: func(string) any {
		tries++
		d := good()
		if tries == 1 {
			d.Checks[0].Quote = "an invented sentence"
		}
		return d
	}, review: func(prompt string) any {
		reviews++
		r := approve(prompt).(review)
		if reviews == 1 {
			r.Checks[1] = opinion{ID: 2, Problem: "names a button"}
		}
		return r
	}}
	p.join(s)
	must(t, s.WriteScript(t.Context(), id, false))
	if tries != 3 || reviews != 2 {
		t.Errorf("%d drafts and %d reviews, want 3 and 2", tries, reviews)
	}
	if !strings.Contains(p.asked[1], "the quote is not in request 01") || !strings.Contains(p.asked[3], "check 2: names a button") {
		t.Error("the writer must hear what was refused")
	}
	if strings.Contains(strings.Join(p.asked, ""), "harder checks than usual") {
		t.Error("the usual level must come first")
	}
	if !strings.Contains(p.asked[0], "What they do NOT want: a\n") {
		t.Error("the writer must know what the person refuses")
	}
	st, _ := s.State()
	f := st.Features[id]
	must(t, f.ready())
	must(t, second(s.script(f)))
	refuse(t, "a second script", s.WriteScript(t.Context(), id, false))
	os.WriteFile(s.path("scripts", f.Script.File), []byte("{}"), 0o600)
	refuse(t, "a script that was edited", second(s.script(f)))
}

func TestChangeOfMindReachesTheScript(t *testing.T) {
	for when, action := range map[string]string{DuringPlan: "replace", DuringPR: "annul"} {
		s := fresh(t)
		configure(t, s)
		id := add(t, s, Pilot)
		revising, tries := false, 0
		p := &people{t: t, review: approve, write: func(string) any {
			if !revising {
				return good()
			}
			tries++
			var d decisions
			for i := 1; i <= 10; i++ {
				d.Checks = append(d.Checks, decision{ID: i, Action: "keep", Start: "empty"})
			}
			d.Checks[2] = decision{ID: 3, Action: action, Source: id + "a", Quote: "total da semana", Start: "empty", Text: "nova"}
			if tries == 1 { // the action that is not available at this moment
				d.Checks[2].Action = map[string]string{"replace": "annul", "annul": "replace"}[action]
			}
			return d
		}}
		p.join(s)
		must(t, s.WriteScript(t.Context(), id, false))
		must(t, second(s.AddChange(id, Change{Text: "Total da semana", When: when, Contradicts: "total do dia"})))
		st, _ := s.State()
		refuse(t, "going on with an old script", st.Features[id].ready())
		revising = true
		must(t, s.WriteScript(t.Context(), id, false))
		st, _ = s.State()
		must(t, st.Features[id].ready())
		script, err := s.script(st.Features[id])
		must(t, err)
		if want := map[string]int{"replace": 10, "annul": 9}[action]; len(script.valid()) != want || tries != 2 {
			t.Errorf("%s: %d valid checks after %d tries", when, len(script.valid()), tries)
		}
	}
}

func TestFrozenModels(t *testing.T) {
	s := fresh(t)
	configure(t, s)
	must(t, second(s.models()))
	b, _ := os.ReadFile(s.path("config.json"))
	os.WriteFile(s.path("config.json"), []byte(strings.Replace(string(b), "m-writer", "m-other", 1)), 0o600)
	refuse(t, "another model after freezing", second(s.models()))
}

func TestScore(t *testing.T) {
	e := Exam{Annulled: map[int]string{4: "x"}, Broken: map[string]bool{Simple: true}, Marks: map[string][]Mark{Tuskfish: {
		{ID: 1, Passed: true}, {ID: 2, Verdict: "error", Cause: "Same"}, {ID: 3, Verdict: "error", Cause: "same "},
		{ID: 4, Verdict: "error", Cause: "other"}, {ID: 5, Verdict: "not-error"},
	}}}
	if n, v := e.score(Tuskfish); n != 1 || v != 4 {
		t.Errorf("score = %v of %v, want 1 of 4", n, v)
	}
	if n, v := e.score(Simple); n != 10 || v != 10 {
		t.Errorf("an app that does not open scored %v of %v", n, v)
	}
}

func TestAnswers(t *testing.T) {
	s := fresh(t)
	dir := s.path("homes", "01-simple", ".claude", "projects", "x")
	must(t, os.MkdirAll(dir, 0o700))
	os.WriteFile(filepath.Join(dir, "a.jsonl"), []byte(`{"type":"user","message":{"content":"Um cronômetro"}}
{"type":"user","isMeta":true,"message":{"content":"internal"}}
{"type":"assistant","message":{"content":"answer"}}
{"type":"user","message":{"content":[{"type":"tool_result"}]},"toolUseResult":{"answers":{"Pausa longa?":"yes"}}}
{"type":"user","message":{"content":[{"type":"tool_result"}]},"toolUseResult":"Error: refused, the user said:\nprefiro menor"}
{"type":"user","message":{"content":[{"type":"tool_result"}]},"toolUseResult":{"stdout":"output"}}
`), 0o600)
	must(t, s.keepRecords(t.Context(), "01", Simple, ""))
	got, err := s.answers("01", Simple)
	want := "- Um cronômetro\n- Asked \"Pausa longa?\", the answer was: yes\n- prefiro menor\n"
	if err != nil || got != want {
		t.Errorf("answers = %q, %v", got, err)
	}
}

// TestDifficulty runs two pilot features with real packages and pretended agents.
func TestDifficulty(t *testing.T) {
	needDocker(t)
	s, repo := fresh(t), t.TempDir()
	configure(t, s)
	os.WriteFile(filepath.Join(repo, "Dockerfile"), []byte("FROM busybox:1.37\nCOPY . /www\nCMD exec httpd -f -p 8080 -h /www\n"), 0o600)
	os.WriteFile(filepath.Join(repo, "index.html"), []byte("<h1>Meus estudos</h1>"), 0o644)
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "x"}} {
		must(t, exec.Command("git", append([]string{"-C", repo}, args...)...).Run())
	}
	level, runs := "", 0
	short := func(prompt string) any { // two checks of each kind keep the test fast
		level = "usual"
		if strings.Contains(prompt, "harder checks than usual") {
			level = "harder"
		}
		return good()
	}
	p := &people{t: t, write: short, review: func(prompt string) any {
		if strings.Contains(prompt, "The failures") {
			return rulings{[]ruling{{ID: 1, Verdict: "error", Cause: "a"}, {ID: 2, Verdict: "error", Cause: "b"}, {ID: 3, Verdict: "ambiguous", Why: "x"}}}
		}
		return approve(prompt)
	}, browser: func(prompt string) any {
		runs++
		var out sightings
		for i := 1; i <= 10; i++ {
			r := "pass"
			if level == "harder" && i <= 3 {
				r = "fail"
			}
			if strings.Contains(prompt, fmt.Sprintf("## Check %d\n", i)) {
				out.Checks = append(out.Checks, seen{i, r, "vi"})
			}
		}
		return out
	}}
	p.join(s)
	id := add(t, s, Pilot)
	must(t, s.WriteScript(t.Context(), id, false))
	for _, flow := range []string{Tuskfish, Simple} {
		begin(t, s, id, flow)
		for _, moment := range []string{"before", "after"} {
			must(t, s.Save(t.Context(), repo, "HEAD", packageName(id, flow, moment)))
		}
		end(t, s, id, flow)
	}
	refuse(t, "difficulty with one feature", second(s.Difficulty(t.Context())))
	must(t, s.Examine(t.Context(), id))
	st, _ := s.State()
	e, err := s.exam(st.Features[id])
	must(t, err)
	if n, v := e.score(Simple); n != 0 || v != 10 || runs != 2 {
		t.Errorf("usual level: %v errors of %v, %d runs", n, v, runs)
	}
	must(t, second(s.Log.Append("harder", "", "", struct{}{})))
	st, _ = s.State()
	f, err := s.examined(t.Context(), st, st.Features[id])
	must(t, err)
	e, err = s.exam(f)
	must(t, err)
	if n, v := e.score(Simple); n != 2 || v != 9 || e.Annulled[3] == "" {
		t.Errorf("harder level: %v errors of %v, annulled %v", n, v, e.Annulled)
	}
}
