package agent

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lbcosta/tuskfish/internal/screen"
)

func TestProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		w := watch(&out, claudeActs)
		for _, part := range []string{
			`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"The file has no IDs.\n\nI will add them."},{"type":"tool_use","name":"Read","input":{"file_path":"/wo`,
			`rk/app.go"}}]}}` + "\n" + `{"type":"user","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"no"}}]}}` + "\nnot json\n",
			`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"go test ./...","description":"run\n\u001b[2Jthe tests"}}]}}` + "\n",
		} {
			if n, err := w.Write([]byte(part)); n != len(part) || err != nil {
				t.Fatalf("Write = %d, %v", n, err)
			}
		}
		time.Sleep(quiet + quiet/2)
		_, _ = w.Write([]byte(`{"type":"system","subtype":"thinking_tokens","estimated_tokens":900}` + "\n"))
		time.Sleep(quiet)
		w.stop()
		want := "  ╰ thinking: The file has no IDs. I will add them.\n     0s   reads app.go\n     0s   run [2Jthe tests\n    30s   still working. The last thing seen: run [2Jthe tests\n   1m0s   still thinking, about 900 tokens so far. The last thing seen: run [2Jthe tests\n"
		if out.String() != want {
			t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
		}
	})
}

func TestLongActsAreCut(t *testing.T) {
	var out bytes.Buffer
	w := watch(&out, claudeActs)
	path := "/work/" + strings.Repeat("deep/", 30) + "app.go"
	_, _ = w.Write([]byte(toolUse("Bash", "description", strings.Repeat("éééé ", 100)) + toolUse("Read", "file_path", path)))
	w.stop()
	lines := strings.Split(out.String(), "\n")
	if screen.Columns(lines[0]) > 90 || !strings.HasSuffix(lines[0], " éééé…") {
		t.Errorf("cut between words, in 90 columns: %q", lines[0])
	}
	if !strings.HasSuffix(lines[1], " reads "+strings.TrimPrefix(path, "/work/")) {
		t.Errorf("a path is never cut: %q", lines[1])
	}
}

func toolUse(tool, key, value string) string {
	return fmt.Sprintf(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":%q,"input":{%q:%q}}]}}`, tool, key, value) + "\n"
}

func thought(text string) string {
	return fmt.Sprintf(`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":%q}]}}`, text) + "\n"
}

// shown is what a terminal that obeys \r, \x1b[nA and \x1b[J ends up showing.
func shown(out string) []string {
	codes := regexp.MustCompile("^\x1b\\[([0-9]*)([AJm])")
	lines, at := []string{""}, 0
	for i := 0; i < len(out); {
		if m := codes.FindStringSubmatch(out[i:]); m != nil {
			n, _ := strconv.Atoi(m[1])
			switch m[2] {
			case "A":
				at -= n
			case "J":
				lines = append(lines[:at], "")
			}
			i += len(m[0])
			continue
		}
		switch out[i] {
		case '\n':
			if at++; at == len(lines) {
				lines = append(lines, "")
			}
		case '\r':
		default:
			lines[at] += out[i : i+1]
		}
		i++
	}
	return lines[:len(lines)-1]
}

func terminal(out *bytes.Buffer, width int) *watcher {
	return watchAs(out, func() screen.Style { return screen.Style{Terminal: true, Color: true, Width: width} }, claudeActs)
}

func wantScreen(t *testing.T, out *bytes.Buffer, want ...string) {
	t.Helper()
	if got := shown(out.String()); !slices.Equal(got, want) {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestCommandsShowTheirDescription(t *testing.T) {
	var out bytes.Buffer
	w := watch(&out, claudeActs)
	_, _ = w.Write([]byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"rm -rf secret","description":"runs the tests"}}]}}` + "\n"))
	w.stop()
	if got := out.String(); got != "     0s   runs the tests\n" {
		t.Errorf("%q", got)
	}
}

func TestACommandWithoutDescription(t *testing.T) {
	var out bytes.Buffer
	w := watch(&out, claudeActs)
	_, _ = w.Write([]byte(strings.Repeat(toolUse("Bash", "command", "rm -rf secret"), 2)))
	w.stop()
	if got := out.String(); got != strings.Repeat("     0s   runs a command\n", 2) {
		t.Errorf("each command is a line, and never its text: %q", got)
	}
}

func TestOneThoughtAtATime(t *testing.T) {
	var out bytes.Buffer
	w := terminal(&out, 30)
	_, _ = w.Write([]byte(thought("The first idea is long enough to take more than one line here.")))
	_, _ = w.Write([]byte(thought("The second one wraps between two words too.")))
	wantScreen(t, &out, "  ╰ thinking: The second one", "    wraps between two words", "    too.")
	_, _ = w.Write([]byte(thought(strings.Repeat("word ", 100))))
	got := shown(out.String())
	if len(got) != thoughtLines || !strings.HasSuffix(got[3], "…") || screen.Columns(got[3]) > 30 {
		t.Errorf("%q", got)
	}
	_, _ = w.Write([]byte(thought("See " + strings.Repeat("x", 80) + " now")))
	_, _ = w.Write([]byte(thought("Done.")))
	wantScreen(t, &out, "  ╰ thinking: Done.")
	w.stop()
}

func TestAnActErasesTheThought(t *testing.T) {
	var out bytes.Buffer
	w := terminal(&out, 90)
	_, _ = w.Write([]byte(thought("I will read it.") + toolUse("Read", "file_path", "/work/app.go")))
	wantScreen(t, &out, "     0s   reads app.go", "  ╰ thinking: I will read it.")
	w.stop()
}

func TestThoughtsInAFile(t *testing.T) {
	var out bytes.Buffer
	w := watch(&out, claudeActs)
	long := strings.TrimSpace(strings.Repeat("word ", 100))
	_, _ = w.Write([]byte(thought("One.\nTwo.") + thought(long)))
	w.stop()
	if got := out.String(); got != "  ╰ thinking: One. Two.\n  ╰ thinking: "+long+"\n" {
		t.Errorf("%q", got)
	}
}

func TestTheThoughtGoesAwayAtTheEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		w := terminal(&out, 40)
		_, _ = w.Write([]byte(toolUse("Read", "file_path", "a.go") + thought("Now I think.")))
		time.Sleep(quiet + quiet/2)
		synctest.Wait()
		wantScreen(t, &out, "     0s   reads a.go", "    45s   still working. The last thing", "          seen: reads a.go")
		_, _ = w.Write([]byte(toolUse("Edit", "file_path", "a.go")))
		w.stop()
		wantScreen(t, &out, "     0s   reads a.go", "    45s   edits a.go")
	})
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
		for _, a := range geminiActs([]byte(line)) {
			got = append(got, a.text)
		}
	}
	if !slices.Equal(got, []string{"reads constitution.md", "writes the answer"}) {
		t.Errorf("%q", got)
	}
}

func TestThoughtsAreKeptOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out, kept bytes.Buffer
		w := terminal(&out, 40)
		w.out = screen.Record(&out, &kept, time.Now)
		long := "The first idea is long enough to be cut on the screen, " + strings.Repeat("word ", 60) + "end."
		_, _ = w.Write([]byte(thought(long) + toolUse("Read", "file_path", "a.go") + toolUse("Edit", "file_path", "a.go") + thought("Second.")))
		time.Sleep(quiet + quiet/2)
		synctest.Wait()
		w.stop()
		for _, once := range []string{long, "thinking: Second.", "s   reads a.go\n", "s   edits a.go\n", "still working"} {
			if n := strings.Count(kept.String(), once); n != 1 {
				t.Errorf("%q is %d times in the file:\n%s", once, n, kept.String())
			}
		}
		if strings.ContainsRune(kept.String(), '\x1b') {
			t.Error("terminal marks in the file")
		}
	})
}

func TestTheTimeGoesOnWhileNothingHappens(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		w := terminal(&out, 90)
		_, _ = w.Write([]byte(toolUse("Read", "file_path", "/work/app.go")))
		time.Sleep(quiet + 1500*time.Millisecond)
		synctest.Wait()
		wantScreen(t, &out, "     0s   reads app.go", "    31s   still working. The last thing seen: reads app.go")
		time.Sleep(10 * time.Second)
		synctest.Wait()
		wantScreen(t, &out, "     0s   reads app.go", "    41s   still working. The last thing seen: reads app.go")
		w.stop()
	})
}
