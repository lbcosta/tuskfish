// Package telemetry receives Claude Code's telemetry, drops everything that
// identifies the account, and turns the rest into token counts and cost.
package telemetry

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

// Event is one telemetry record after filtering.
type Event struct {
	Received time.Time         `json:"received"`
	Attrs    map[string]string `json:"attrs"`
}

// Only these attributes are stored. A list of what to keep is safer than a
// list of what to drop: a new version may add another account field.
var kept = map[string]bool{
	"feature": true, "flow": true, "step": true, "tuskfish.version": true, "service.version": true,
	"session.id": true, "event.name": true, "event.timestamp": true, "event.sequence": true, "prompt.id": true,
	"model": true, "canonical_model": true, "effort": true, "speed": true, "query_source": true, "request_id": true,
	"input_tokens": true, "output_tokens": true, "cache_read_tokens": true, "cache_creation_tokens": true,
	"cache_creation_5m_tokens": true, "cache_creation_1h_tokens": true, "cost_usd": true, "duration_ms": true,
	"tool_name": true, "tool_use_id": true, "decision": true, "source": true, "permission_mode": true,
	"success": true, "from_mode": true, "to_mode": true, "status_code": true, "attempt": true, "command_name": true,
}

type attribute struct {
	Key   string                     `json:"key"`
	Value map[string]json.RawMessage `json:"value"`
}

type logRecord struct {
	Attributes []attribute `json:"attributes"`
}

type payload struct {
	ResourceLogs []struct {
		Resource  logRecord `json:"resource"`
		ScopeLogs []struct {
			LogRecords []logRecord `json:"logRecords"`
		} `json:"scopeLogs"`
	} `json:"resourceLogs"`
}

func addKept(to map[string]string, from []attribute) {
	for _, a := range from {
		if !kept[a.Key] {
			continue
		}
		for _, raw := range a.Value {
			var s string
			if json.Unmarshal(raw, &s) != nil {
				s = string(raw)
			}
			to[a.Key] = s
		}
	}
}

// Filter turns an OTLP/JSON log export into events with only the kept fields.
func Filter(body []byte, now time.Time) ([]Event, error) {
	var p payload
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, fmt.Errorf("telemetry is not OTLP/JSON: %w", err)
	}
	var out []Event
	for _, r := range p.ResourceLogs {
		for _, s := range r.ScopeLogs {
			for _, l := range s.LogRecords {
				e := Event{Received: now, Attrs: map[string]string{}}
				addKept(e.Attrs, r.Resource.Attributes)
				addKept(e.Attrs, l.Attributes)
				out = append(out, e)
			}
		}
	}
	return out, nil
}

// Collector is an HTTP handler for OTLP/JSON logs. It writes one event per line.
type Collector struct {
	Out io.Writer
	mu  sync.Mutex
}

const maxBody = 32 << 20

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	var in io.Reader = http.MaxBytesReader(w, r.Body, maxBody)
	if r.Header.Get("Content-Encoding") == "gzip" {
		z, err := gzip.NewReader(in)
		if err != nil {
			return nil, err
		}
		in = io.LimitReader(z, maxBody)
	}
	return io.ReadAll(in)
}

func (c *Collector) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/v1/logs" {
		http.NotFound(w, r)
		return
	}
	body, err := readBody(w, r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	events, err := Filter(body, time.Now().UTC())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := c.write(events); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, "{}")
}

func (c *Collector) write(events []Event) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	enc := json.NewEncoder(c.Out)
	for _, e := range events {
		if err := enc.Encode(e); err != nil {
			return err
		}
	}
	return nil
}
