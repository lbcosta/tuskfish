package flow

import (
	"fmt"

	"github.com/lbcosta/tuskfish/internal/sandbox"
)

// Telemetry returns the settings that make Claude Code report each call to
// the meter, or nil when the feature is not being measured.
func Telemetry(meter, version string) func(step string) map[string]string {
	if meter == "" {
		return nil
	}
	return func(step string) map[string]string {
		return map[string]string{
			"CLAUDE_CODE_ENABLE_TELEMETRY": "1",
			"OTEL_LOGS_EXPORTER":           "otlp",
			"OTEL_EXPORTER_OTLP_PROTOCOL":  "http/json",
			"OTEL_EXPORTER_OTLP_ENDPOINT":  "http://" + sandbox.Collector + ":4318",
			"OTEL_LOGS_EXPORT_INTERVAL":    "1000",
			"OTEL_RESOURCE_ATTRIBUTES":     fmt.Sprintf("feature=%s,flow=tuskfish,step=%s,tuskfish.version=%s", meter, step, version),
			// The collector is a neighbor in the same network, not behind the proxy.
			"NO_PROXY": sandbox.Collector,
			"no_proxy": sandbox.Collector,
		}
	}
}
