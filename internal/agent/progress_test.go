package agent

import (
	"bytes"
	"slices"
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
			`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"The file has no IDs.\n\nI will add them."},{"type":"tool_use","name":"Read","input":{"file_path":"/wo`,
			`rk/app.go"}}]}}` + "\n" + `{"type":"user","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"no"}}]}}` + "\nnot json\n",
			`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"go test\n\u001b[2J./..."}}]}}` + "\n",
		} {
			if n, err := w.Write([]byte(part)); n != len(part) || err != nil {
				t.Fatalf("Write = %d, %v", n, err)
			}
		}
		time.Sleep(quiet + quiet/2)
		_, _ = w.Write([]byte(`{"type":"system","subtype":"thinking_tokens","estimated_tokens":900}` + "\n"))
		time.Sleep(quiet)
		w.stop()
		want := "      0s  thinks: The file has no IDs.\n      0s  thinks: I will add them.\n      0s  reads app.go\n      0s  runs go test [2J./...\n     30s  still working. The last thing seen: runs go test [2J./...\n    1m0s  still thinking, about 900 tokens so far. The last thing seen: runs go test [2J./...\n"
		if out.String() != want {
			t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
		}
	})
}

func TestLongActsAreCut(t *testing.T) {
	if got := plain(strings.Repeat("é", 500)); len([]rune(got)) != longest+1 {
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
		`{"event":"step_update","step_update":{"state":"DONE","step_type":"agent_response"}}`,
	} {
		got = append(got, geminiActs([]byte(line))...)
	}
	if !slices.Equal(got, []string{"reads constitution.md", "writes the answer"}) {
		t.Errorf("%q", got)
	}
}
