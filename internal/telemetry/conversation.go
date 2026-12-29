package telemetry

import (
	"bufio"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
)

type usage struct {
	Input  int64  `json:"input_tokens"`
	Output int64  `json:"output_tokens"`
	Read   int64  `json:"cache_read_input_tokens"`
	Write  int64  `json:"cache_creation_input_tokens"`
	Speed  string `json:"speed"`
	Cache  struct {
		Write5m int64 `json:"ephemeral_5m_input_tokens"`
		Write1h int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
}

type answered struct {
	Type    string `json:"type"`
	Request string `json:"requestId"`
	Message struct {
		Model string `json:"model"`
		Usage *usage `json:"usage"`
	} `json:"message"`
}

// ConversationCost prices a conversation that Claude Code saved, for the
// sessions that do not report their cost. Each call has one line per block of
// its answer, so the largest value of each field counts, once.
func ConversationCost(r io.Reader, p Prices) (usd float64, calls int, err error) {
	seen, err := conversationCalls(r)
	if err != nil {
		return 0, 0, err
	}
	for _, c := range seen {
		if c.Input+c.Output+c.Read+c.Write5m+c.Write1h == 0 {
			continue // Claude Code writes its own notices as answers without tokens
		}
		cost, err := p.Cost(*c)
		if err != nil {
			return 0, 0, err
		}
		usd += cost
		calls++
	}
	return usd, calls, nil
}

func conversationCalls(r io.Reader) (map[string]*Call, error) {
	seen := map[string]*Call{}
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 64<<20)
	for n := 1; sc.Scan(); n++ {
		var a answered
		if json.Unmarshal(sc.Bytes(), &a) != nil || a.Type != "assistant" || a.Message.Usage == nil {
			continue
		}
		u := a.Message.Usage
		if u.Write > u.Cache.Write5m+u.Cache.Write1h {
			return nil, fmt.Errorf("conversation line %d: it does not say how long the cache is kept", n)
		}
		id := cmp.Or(a.Request, "line "+strconv.Itoa(n))
		c := seen[id]
		if c == nil {
			c = &Call{}
			seen[id] = c
		}
		c.merge(a.Message.Model, *u)
	}
	return seen, sc.Err()
}

func (c *Call) merge(model string, u usage) {
	c.Model, c.Fast = model, c.Fast || u.Speed == "fast"
	c.Input, c.Output, c.Read = max(c.Input, u.Input), max(c.Output, u.Output), max(c.Read, u.Read)
	c.Write5m, c.Write1h = max(c.Write5m, u.Cache.Write5m), max(c.Write1h, u.Cache.Write1h)
}
