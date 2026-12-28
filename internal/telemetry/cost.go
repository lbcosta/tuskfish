package telemetry

import (
	"bufio"
	_ "embed" // the price table
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// DefaultPrices is the public table, copied on the date it carries. The meter
// freezes its own copy on the first day of measurement.
//
//go:embed prices.json
var DefaultPrices []byte

// Tier is the price of one model above a prompt size.
type Tier struct {
	Above   int64   `json:"above_prompt_tokens"`
	Input   float64 `json:"input"`
	Output  float64 `json:"output"`
	Read    float64 `json:"cache_read"`
	Write5m float64 `json:"cache_5m"`
	Write1h float64 `json:"cache_1h"`
}

// Prices maps a model to its tiers, from the smallest prompt to the largest.
type Prices struct {
	CopiedOn string            `json:"copied_on"`
	Models   map[string][]Tier `json:"models"`
}

// ParsePrices reads a price table.
func ParsePrices(b []byte) (Prices, error) {
	var p Prices
	if err := json.Unmarshal(b, &p); err != nil {
		return p, fmt.Errorf("price table: %w", err)
	}
	if len(p.Models) == 0 {
		return p, fmt.Errorf("price table: no models")
	}
	return p, nil
}

// Call is one request to the model.
type Call struct {
	Feature, Flow, Step, Session, Model, Effort string
	Input, Output, Read, Write5m, Write1h       int64
	Reported                                    float64 // cost that Claude Code reported
	Fast                                        bool
}

var datedModel = regexp.MustCompile(`(\[1m\]|-\d{8})+$`)

// Cost prices one call. A model missing from the table is an error, never a guess.
func (p Prices) Cost(c Call) (float64, error) {
	tiers := p.Models[datedModel.ReplaceAllString(c.Model, "")]
	if len(tiers) == 0 {
		return 0, fmt.Errorf("model %q is not in the price table of %s", c.Model, p.CopiedOn)
	}
	t := tiers[0]
	for _, next := range tiers[1:] {
		if c.Input+c.Read+c.Write5m+c.Write1h > next.Above {
			t = next
		}
	}
	usd := (float64(c.Input)*t.Input + float64(c.Output)*t.Output + float64(c.Read)*t.Read +
		float64(c.Write5m)*t.Write5m + float64(c.Write1h)*t.Write1h) / 1e6
	if c.Fast {
		usd *= 2 // fast mode doubles every token price
	}
	return usd, nil
}

func number(a map[string]string, key string) (int64, error) {
	if a[key] == "" {
		return 0, fmt.Errorf("call %s: %s is missing", a["request_id"], key)
	}
	return strconv.ParseInt(a[key], 10, 64)
}

func newCall(a map[string]string) (Call, error) {
	c := Call{
		Feature: a["feature"], Flow: a["flow"], Step: a["step"], Session: a["session.id"],
		Model: a["model"], Effort: a["effort"], Fast: a["speed"] == "fast",
	}
	for key, to := range map[string]*int64{
		"input_tokens": &c.Input, "output_tokens": &c.Output, "cache_read_tokens": &c.Read,
		"cache_creation_5m_tokens": &c.Write5m, "cache_creation_1h_tokens": &c.Write1h,
	} {
		n, err := number(a, key)
		if err != nil {
			return c, err
		}
		*to = n
	}
	c.Reported, _ = strconv.ParseFloat(a["cost_usd"], 64)
	return c, nil
}

// ReadEvents loads what the collector wrote.
func ReadEvents(r io.Reader) ([]Event, error) {
	var out []Event
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 16<<20)
	for n := 1; sc.Scan(); n++ {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var e Event
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return nil, fmt.Errorf("telemetry line %d: %w", n, err)
		}
		out = append(out, e)
	}
	return out, sc.Err()
}

// Calls returns each request to the model once, even if it was exported twice.
func Calls(events []Event) ([]Call, error) {
	seen := map[string]bool{}
	var out []Call
	for _, e := range events {
		id := e.Attrs["request_id"]
		if e.Attrs["event.name"] != "api_request" || (id != "" && seen[id]) {
			continue
		}
		seen[id] = true
		c, err := newCall(e.Attrs)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// ChatStep marks the sessions where the maintainer talks to the agent.
const ChatStep = "chat"

// Interventions counts how many times the maintainer had to come back in the
// interactive sessions: answered questions, plans sent back with a comment,
// and messages after the first one. Commands such as /effort do not count.
// Pressing Esc on a plan is recorded as a refusal too, but the message that
// follows it is the same visit, so it counts once.
func Interventions(events []Event) int {
	n, sessions := 0, map[string]*visit{}
	for _, e := range events {
		if e.Attrs["step"] != ChatStep {
			continue
		}
		id := e.Attrs["session.id"]
		if sessions[id] == nil {
			sessions[id] = &visit{}
		}
		n += sessions[id].next(e.Attrs)
	}
	return n
}

type visit struct{ opened, refused bool }

func (v *visit) next(a map[string]string) int {
	switch a["event.name"] {
	case "user_prompt":
		return v.message(a)
	case "tool_decision":
		return v.answer(a)
	case "api_request":
		if v.refused && a["query_source"] == "repl_main_thread" {
			v.refused = false
			return 1
		}
	}
	return 0
}

func (v *visit) message(a map[string]string) int {
	if a["command_name"] != "" {
		return 0
	}
	first := !v.opened
	v.opened, v.refused = true, false
	if first {
		return 0
	}
	return 1
}

func (v *visit) answer(a map[string]string) int {
	if a["tool_name"] != "AskUserQuestion" && a["tool_name"] != "ExitPlanMode" {
		return 0
	}
	if a["decision"] == "accept" {
		return 1
	}
	v.refused = true
	return 0
}
