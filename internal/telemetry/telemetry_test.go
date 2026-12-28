package telemetry

import (
	"bytes"
	"compress/gzip"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const export = `{"resourceLogs":[{"resource":{"attributes":[
 {"key":"feature","value":{"stringValue":"07"}},{"key":"flow","value":{"stringValue":"simple"}},
 {"key":"user.email","value":{"stringValue":"someone@example.invalid"}}]},
 "scopeLogs":[{"logRecords":[{"attributes":[
 {"key":"event.name","value":{"stringValue":"api_request"}},{"key":"request_id","value":{"stringValue":"r1"}},
 {"key":"user.account_uuid","value":{"stringValue":"ACCOUNT"}},{"key":"organization.id","value":{"stringValue":"ORG"}},
 {"key":"prompt","value":{"stringValue":"SECRET REQUEST"}},{"key":"some.new.field","value":{"stringValue":"NEW"}},
 {"key":"model","value":{"stringValue":"claude-opus-5-6"}},{"key":"effort","value":{"stringValue":"high"}},
 {"key":"input_tokens","value":{"intValue":2}},{"key":"output_tokens","value":{"intValue":"172"}},
 {"key":"cache_read_tokens","value":{"intValue":0}},{"key":"cache_creation_5m_tokens","value":{"intValue":0}},
 {"key":"cache_creation_1h_tokens","value":{"intValue":23588}},{"key":"cost_usd","value":{"doubleValue":0.192152}}]}]}]}]}`

func post(t *testing.T, c *Collector, path string, body []byte, gz bool) int {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	if gz {
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		z.Write(body)
		z.Close()
		r = httptest.NewRequest(http.MethodPost, path, &b)
		r.Header.Set("Content-Encoding", "gzip")
	}
	w := httptest.NewRecorder()
	c.ServeHTTP(w, r)
	return w.Code
}

func TestCollectorDropsAccountFieldsAndPrices(t *testing.T) {
	var out bytes.Buffer
	c := &Collector{Out: &out}
	for _, gz := range []bool{false, true} { // the same export twice: the call counts once
		if code := post(t, c, "/v1/logs", []byte(export), gz); code != 200 {
			t.Fatalf("status %d", code)
		}
	}
	for _, private := range []string{"example.invalid", "ACCOUNT", "ORG", "SECRET", "NEW"} {
		if strings.Contains(out.String(), private) {
			t.Errorf("stored %q", private)
		}
	}
	events, err := ReadEvents(&out)
	if err != nil || len(events) != 2 {
		t.Fatalf("%d events, %v", len(events), err)
	}
	calls, err := Calls(events)
	if err != nil || len(calls) != 1 {
		t.Fatalf("%d calls, %v", len(calls), err)
	}
	p, err := ParsePrices(DefaultPrices)
	if err != nil {
		t.Fatal(err)
	}
	usd, err := p.Cost(calls[0])
	if err != nil || math.Abs(usd-calls[0].Reported) > 1e-9 || calls[0].Feature != "07" {
		t.Errorf("cost %v, want the reported %v (%v)", usd, calls[0].Reported, err)
	}
}

func TestCollectorRefusesOtherInput(t *testing.T) {
	var out bytes.Buffer
	c := &Collector{Out: &out}
	if code := post(t, c, "/v1/logs", []byte("not json"), false); code != 400 {
		t.Errorf("status %d for garbage", code)
	}
	if code := post(t, c, "/elsewhere", []byte(export), false); code != 404 {
		t.Errorf("status %d for another path", code)
	}
	if out.Len() > 0 {
		t.Errorf("wrote %q", out.String())
	}
}

func TestCostRules(t *testing.T) {
	p, _ := ParsePrices(DefaultPrices)
	cases := []struct {
		name string
		call Call
		want float64
	}{
		{"haiku small prompt", Call{Model: "claude-haiku-5-5", Input: 100_000, Output: 1000}, 0.0105},
		{"haiku large prompt, cache counts", Call{Model: "claude-haiku-5-5", Input: 1, Read: 100_000, Output: 1000}, 0.0075005},
		{"dated name", Call{Model: "claude-sonnet-4-5-20250929", Output: 1e6}, 15},
		{"1M context name", Call{Model: "claude-opus-5-6[1m]", Output: 1e6}, 20},
		{"fast mode", Call{Model: "claude-opus-5-6", Output: 1e6, Fast: true}, 40},
	}
	for _, c := range cases {
		if got, err := p.Cost(c.call); err != nil || math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%s: %v, %v; want %v", c.name, got, err, c.want)
		}
	}
	if _, err := p.Cost(Call{Model: "claude-unknown-9"}); err == nil {
		t.Error("priced an unknown model")
	}
}

func TestMissingTokenFieldIsAnError(t *testing.T) {
	e := Event{Attrs: map[string]string{"event.name": "api_request", "request_id": "r", "model": "claude-opus-5-6", "input_tokens": "1"}}
	if _, err := Calls([]Event{e}); err == nil {
		t.Error("accepted a call without its output tokens")
	}
}

// Replays what a real simple-flow session recorded on 2026-12-28.
func TestInterventions(t *testing.T) {
	ev := func(kv ...string) Event {
		a := map[string]string{"step": ChatStep, "session.id": "s"}
		for i := 0; i < len(kv); i += 2 {
			a[kv[i]] = kv[i+1]
		}
		return Event{Received: time.Now(), Attrs: a}
	}
	model := ev("event.name", "api_request", "query_source", "repl_main_thread")
	session := []Event{
		ev("event.name", "user_prompt"), model,
		ev("event.name", "tool_decision", "tool_name", "AskUserQuestion", "decision", "accept"), model, // 1
		ev("event.name", "tool_decision", "tool_name", "Bash", "decision", "accept"),
		ev("event.name", "tool_decision", "tool_name", "ExitPlanMode", "decision", "reject"), model, // 2: comment on the plan
		ev("event.name", "tool_decision", "tool_name", "ExitPlanMode", "decision", "reject"), // Esc
		ev("event.name", "user_prompt", "command_name", "effort"),
		ev("event.name", "user_prompt"), model, // 3: approval
		ev("event.name", "user_prompt", "step", "build"),
	}
	if got := Interventions(session); got != 3 {
		t.Errorf("Interventions = %d, want 3", got)
	}
}
