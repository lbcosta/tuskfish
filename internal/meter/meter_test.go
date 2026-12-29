package meter

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lbcosta/tuskfish/internal/ask"
)

func fresh(t *testing.T) *Store {
	t.Helper()
	s, err := Create(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func req(phase string) Request {
	return Request{Want: "Um cronômetro", Purpose: "p", Done: "Total do dia", Avoid: "a", Phase: phase}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func refuse(t *testing.T, what string, err error) {
	t.Helper()
	if err == nil {
		t.Errorf("accepted: %s", what)
	}
}

func add(t *testing.T, s *Store, phase string) string {
	t.Helper()
	id, err := s.AddRequest(req(phase))
	must(t, err)
	return id
}

func begin(t *testing.T, s *Store, id, flow string) {
	t.Helper()
	_, err := s.Start(id, flow, "HEAD", nil)
	must(t, err)
}

func end(t *testing.T, s *Store, id, flow string) {
	t.Helper()
	_, err := s.CloseVersion(id, flow, Finish{Delivered: true, Missing: []string{}})
	must(t, err)
}

func TestOneReadingIsSkippedInEveryFour(t *testing.T) {
	positions := map[int]int{}
	for range 40 {
		s := fresh(t)
		_, err := s.AddRequest(Request{Want: "w", Purpose: "p", Done: "d", Avoid: "a", Phase: App, Small: true})
		must(t, err)
		for range 8 {
			add(t, s, App)
		}
		st, err := s.State()
		must(t, err)
		for block := range 2 {
			off := []int{}
			for i := range 4 {
				if !*st.Features[st.Order[1+block*4+i]].Reading {
					off = append(off, i)
				}
			}
			if len(off) != 1 {
				t.Fatalf("block %d has %d features without the reading", block, len(off))
			}
			positions[off[0]]++
		}
	}
	if len(positions) != 4 {
		t.Errorf("80 draws only reached positions %v", positions)
	}
}

func TestOrderRules(t *testing.T) {
	s := fresh(t)
	app := add(t, s, App)
	refuse(t, "simple flow first in the app phase", second(s.Start(app, Simple, "HEAD", nil)))
	refuse(t, "unknown flow", second(s.Start(app, "other", "HEAD", nil)))
	refuse(t, "unknown feature", second(s.Start("99", Tuskfish, "HEAD", nil)))
	begin(t, s, app, Tuskfish)
	next := add(t, s, App)
	refuse(t, "a feature while another is open", second(s.Start(next, Tuskfish, "HEAD", nil)))
	refuse(t, "second version before the first ends", second(s.Start(app, Simple, "HEAD", nil)))
	end(t, s, app, Tuskfish)
	refuse(t, "second version on the same day", second(s.Start(app, Simple, "HEAD", nil)))
	s.Now = func() time.Time { return time.Now().Add(24 * time.Hour) }
	begin(t, s, app, Simple)
	end(t, s, app, Simple)
	refuse(t, "a third version", second(s.Start(app, Simple, "HEAD", nil)))
}

func second[T any](_ T, err error) error { return err }

func TestTiebreakOrder(t *testing.T) {
	s := fresh(t)
	var ids []string
	for range 5 {
		ids = append(ids, add(t, s, Tiebreak))
	}
	refuse(t, "draw with 5 requests", second(s.DrawOrder(Tiebreak)))
	ids = append(ids, add(t, s, Tiebreak))
	refuse(t, "start before the draw", second(s.Start(ids[0], Simple, "HEAD", nil)))
	s.Pick = func(int) (int, error) { return 2, nil }
	got, err := s.DrawOrder(Tiebreak)
	if err != nil || got != ids[2] {
		t.Fatalf("drew %s, %v", got, err)
	}
	refuse(t, "a second draw", second(s.DrawOrder(Tiebreak)))
	refuse(t, "tuskfish first where the simple flow goes first", second(s.Start(ids[0], Tuskfish, "HEAD", nil)))
	refuse(t, "simple first in the drawn exception", second(s.Start(ids[2], Simple, "HEAD", nil)))
	begin(t, s, ids[2], Tuskfish)
	begin(t, s, ids[0], Simple)
}

func TestChanges(t *testing.T) {
	s := fresh(t)
	id := add(t, s, Pilot)
	refuse(t, "a sentence that is not in the request", second(s.AddChange(id, Change{Text: "x", When: DuringPlan, Contradicts: "total da semana"})))
	got, err := s.AddChange(id, Change{Text: "Total da semana", When: DuringPlan, Contradicts: "total  do dia"})
	if err != nil || got != id+"a" {
		t.Fatalf("change = %q, %v", got, err)
	}
	must(t, second(s.AddChange(id, Change{Text: "Som aos 50 minutos", When: DuringPR})))
	st, _ := s.State()
	msg := Message(st.Features[id])
	if !strings.Contains(msg, "Total da semana") || strings.Contains(msg, "Som aos") || !strings.HasSuffix(msg, FixedSentence+"\n") {
		t.Errorf("first message:\n%s", msg)
	}
	begin(t, s, id, Tuskfish)
	begin(t, s, id, Simple)
	refuse(t, "an idea born in the second version", second(s.AddChange(id, Change{Text: "x", When: DuringPR})))
}

func TestUsage(t *testing.T) {
	s := fresh(t)
	line := `{"received":"2026-12-28T00:00:00Z","attrs":{"event.name":"api_request","feature":"01","flow":"FLOW","step":"plan","request_id":"ID","model":"MODEL","effort":"high","input_tokens":"0","output_tokens":"1000000","cache_read_tokens":"0","cache_creation_5m_tokens":"0","cache_creation_1h_tokens":"0"}}` + "\n"
	call := func(flow, id, model string) string {
		return strings.NewReplacer("FLOW", flow, "ID", id, "MODEL", model).Replace(line)
	}
	os.WriteFile(s.path("telemetry.jsonl"), []byte(call(Tuskfish, "a", "claude-opus-5-6")+call(Tuskfish, "b", "claude-sonnet-5-6")+call(Simple, "c", "claude-new-7")), 0o600)
	u, err := s.usage("01", Tuskfish)
	if err != nil || u.USD == nil || *u.USD != 30 || len(u.Models) != 2 {
		t.Errorf("usage = %+v, %v", u, err)
	}
	if u, err := s.usage("01", Simple); err != nil || u.USD != nil || u.Problem == "" {
		t.Errorf("an unknown model gave %+v, %v", u, err)
	}
	if u, err := s.usage("02", Simple); err != nil || u.USD != nil {
		t.Errorf("no telemetry gave %+v, %v", u, err)
	}
}

func TestOpenRefusesChangedPrices(t *testing.T) {
	s := fresh(t)
	must(t, second(Open(s.Dir)))
	os.WriteFile(s.path("prices.json"), []byte(`{"models":{"x":[{}]}}`), 0o600)
	refuse(t, "a price table changed after freezing", second(Open(s.Dir)))
	refuse(t, "a second init", second(Create(s.Dir)))
}

func TestDataFolderCannotBePublic(t *testing.T) {
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "https://github.com/example/public.git"}} {
		must(t, exec.Command("git", append([]string{"-C", repo}, args...)...).Run())
	}
	refuse(t, "a folder inside a repository not known to be private", second(Create(filepath.Join(repo, "a", "b"))))
}

func TestWholeFeatureFromTheTerminal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	var out bytes.Buffer
	step := func(input string, args ...string) error {
		out.Reset()
		return (&CLI{Dir: dir, Ask: ask.New(strings.NewReader(input), &out), Out: &out, SkipPackage: true}).Run(context.Background(), args)
	}
	must(t, step("", "init"))
	must(t, step("Um cronômetro\n\nParar de anotar\n\nTotal do dia\n\nDois ao mesmo tempo\n\n", "request", "-phase", "pilot"))
	must(t, step("", "start", "01", "tuskfish"))
	refuse(t, "unfinished answers", step("1\n", "finish", "01", "tuskfish"))
	must(t, step("A pausa conta como estudo\n\n1\n", "correction", "01", "tuskfish"))
	must(t, step("1\nI don't know\n\n", "finish", "01", "tuskfish"))
	if !strings.Contains(out.String(), "cost stayed blank") {
		t.Errorf("no warning about the missing cost:\n%s", out.String())
	}
	refuse(t, "a correction after the end", step("x\n\n1\n", "correction", "01", "tuskfish"))
	must(t, step("", "status"))
	s, err := Open(dir)
	must(t, err)
	st, _ := s.State()
	v := st.Features["01"].Flows[Tuskfish]
	if v.Finish.Missing != nil || len(v.Corrections) != 1 || v.Corrections[0].Class != "rework" {
		t.Errorf("recorded %+v", v)
	}
	refuse(t, "an unknown command", step("", "nothing"))
}

func TestExpensive(t *testing.T) {
	st := &State{Features: map[string]*Feature{}}
	for id, usd := range map[string]float64{"01": 1, "02": 1, "03": 1.2, "04": 9} {
		st.Order = append(st.Order, id)
		st.Features[id] = &Feature{ID: id, Flows: map[string]*Version{Simple: {Finish: Finish{Usage: Usage{USD: &usd}}}}}
	}
	if got := Expensive(st); !slices.Equal(got, []string{"04 (simple)"}) {
		t.Errorf("Expensive = %v", got)
	}
}

// needDocker skips on a machine without Docker, but never in CI.
func needDocker(t *testing.T) {
	t.Helper()
	if err := exec.Command("docker", "info").Run(); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("CI must have Docker")
		}
		t.Skip("no Docker here")
	}
}

func TestPackageOpensOffline(t *testing.T) {
	needDocker(t)
	s, repo := fresh(t), t.TempDir()
	dockerfile := "FROM busybox:1.37\nCOPY . /www\nCMD ln -sf /data/items.txt /www/items.txt; exec httpd -f -p 8080 -h /www\n"
	os.WriteFile(filepath.Join(repo, "Dockerfile"), []byte(dockerfile), 0o600)
	os.WriteFile(filepath.Join(repo, "index.html"), []byte("<h1>Meus estudos</h1>"), 0o644)
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "x"}} {
		must(t, exec.Command("git", append([]string{"-C", repo}, args...)...).Run())
	}
	must(t, os.Mkdir(s.path("sample"), 0o700))
	os.WriteFile(s.path("sample", "items.txt"), []byte("Pão"), 0o600)
	app := AppConfig{Dockerfile: "Dockerfile", Port: 8080, HomeText: "Meus estudos", DataPath: "/data", SampleData: "sample"}
	must(t, writeJSON(s.path("config.json"), app))
	ctx := context.Background()
	must(t, s.Save(ctx, repo, "HEAD", "01-simple-after"))
	i, err := s.OpenPackage(ctx, "01-simple-after", false)
	must(t, err)
	defer i.Close()
	if out, err := run(ctx, nil, "docker", "exec", i.container, "cat", "/data/items.txt"); err != nil || out != "Pão" {
		t.Errorf("sample data = %q, %v", out, err)
	}
	if _, err := run(ctx, nil, "docker", "exec", i.container, "wget", "-T", "3", "-qO-", "http://1.1.1.1"); err == nil {
		t.Error("the saved version reached the internet")
	}
	f, _ := os.OpenFile(s.path("packages", "01-simple-after", "image.tar"), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("x")
	f.Close()
	if _, err := s.OpenPackage(ctx, "01-simple-after", false); err == nil || errors.Is(err, context.Canceled) {
		t.Error("opened a package that changed after it was saved")
	}
}
