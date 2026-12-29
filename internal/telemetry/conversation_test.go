package telemetry

import (
	"math"
	"strings"
	"testing"
)

func said(request, model string, usage string) string {
	return `{"type":"assistant","requestId":"` + request + `","message":{"model":"` + model + `","usage":` + usage + `}}` + "\n"
}

const spent = `{"input_tokens":1000,"output_tokens":100,"cache_read_input_tokens":10000,"cache_creation_input_tokens":3000,"cache_creation":{"ephemeral_5m_input_tokens":1000,"ephemeral_1h_input_tokens":2000}}`

func table(t *testing.T) Prices {
	t.Helper()
	p, err := ParsePrices(DefaultPrices)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Claude Code writes one line per block of an answer, all with the usage of the
// same call, and the output grows from one line to the next.
func TestConversationCostCountsEachCallOnce(t *testing.T) {
	early := strings.Replace(spent, `"output_tokens":100`, `"output_tokens":1`, 1)
	text := `{"type":"user","message":{"content":"oi"}}` + "\n" + "not JSON\n" +
		said("r1", "claude-opus-5-6", early) + said("r1", "claude-opus-5-6", spent) + said("r2", "claude-opus-5-6", spent) +
		said("", "<synthetic>", `{"input_tokens":0,"output_tokens":0}`)
	usd, calls, err := ConversationCost(strings.NewReader(text), table(t))
	// One call: 1000x4 + 100x20 + 10000x0.2 + 1000x5 + 2000x8, per million.
	if err != nil || calls != 2 || math.Abs(usd-2*0.029) > 1e-9 {
		t.Error(usd, calls, err)
	}
}

func TestConversationCostNeverGuesses(t *testing.T) {
	for want, line := range map[string]string{
		"not in the price table": said("r1", "claude-new", spent),
		"cache":                  said("r1", "claude-opus-5-6", `{"input_tokens":1,"output_tokens":1,"cache_creation_input_tokens":5}`),
	} {
		if _, _, err := ConversationCost(strings.NewReader(line), table(t)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}
