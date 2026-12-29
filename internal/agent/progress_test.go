package agent

import (
	"bytes"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		w := watch(&out, claudeActs)
		for _, part := range []string{
			`{"type":"assistant","message":{"content":[{"type":"text","text":"thinking aloud"},{"type":"tool_use","name":"Read","input":{"file_path":"/wo`,
			`rk/app.go"}}]}}` + "\n" + `{"type":"user","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"no"}}]}}` + "\nnot json\n",
			`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"go test\n\u001b[2J./..."}}]}}` + "\n",
		} {
			if n, err := w.Write([]byte(part)); n != len(part) || err != nil {
				t.Fatalf("Write = %d, %v", n, err)
			}
		}
		time.Sleep(quiet + quiet/2)
		w.stop()
		want := "      0s  reads app.go\n      0s  runs go test [2J./...\n    1m0s  still working\n"
		if out.String() != want {
			t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
		}
	})
}

func TestLongActsAreCut(t *testing.T) {
	if got := plain(strings.Repeat("é", 500)); len([]rune(got)) != 101 {
		t.Errorf("%d letters", len([]rune(got)))
	}
}

func TestSessionTellsItsProgress(t *testing.T) {
	r, _ := runner(t, &fake{outputs: []string{`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Edit","input":{"file_path":"/work/a.go"}}]}}` + "\n" + goodClaude}})
	var out bytes.Buffer
	r.Progress = &out
	if _, _, err := Ask[reply](t.Context(), r, claude(t)); err != nil || !strings.Contains(out.String(), "edits a.go") {
		t.Errorf("%v\n%s", err, out.String())
	}
}

func TestGeminiTellsEachReadingOnce(t *testing.T) {
	const step = `{"event":"step_update","step_update":{"step_index":2,"state":"%","step_type":"tool","tool_name":"read_file","tool_info":{"name":"read_file","parameters":{"Path":"/work/constitution.md"}}}}`
	var got []string
	for _, line := range []string{
		`{"event":"init"}`, strings.Replace(step, "%", "ACTIVE", 1), strings.Replace(step, "%", "DONE", 1),
		`{"event":"step_update","step_update":{"state":"ACTIVE","step_type":"agent_response","text_delta":"{"}}`,
	} {
		got = append(got, geminiActs([]byte(line))...)
	}
	if len(got) != 1 || got[0] != "reads constitution.md" {
		t.Errorf("%q", got)
	}
}
