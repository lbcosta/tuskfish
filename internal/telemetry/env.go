package telemetry

import "fmt"

// Env returns the settings that make Claude Code report each call to the
// collector at host, marked with the feature, the flow and the step.
func Env(host, feature, flow, step, version string) map[string]string {
	return map[string]string{
		"CLAUDE_CODE_ENABLE_TELEMETRY": "1",
		"OTEL_LOGS_EXPORTER":           "otlp",
		"OTEL_EXPORTER_OTLP_PROTOCOL":  "http/json",
		"OTEL_EXPORTER_OTLP_ENDPOINT":  "http://" + host + ":4318",
		"OTEL_LOGS_EXPORT_INTERVAL":    "1000",
		"OTEL_RESOURCE_ATTRIBUTES":     fmt.Sprintf("feature=%s,flow=%s,step=%s,tuskfish.version=%s", feature, flow, step, version),
		// The collector is a neighbor in the same network, not behind the proxy.
		"NO_PROXY": host,
		"no_proxy": host,
	}
}
