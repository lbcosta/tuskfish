package flow

import (
	"github.com/lbcosta/tuskfish/internal/sandbox"
	"github.com/lbcosta/tuskfish/internal/telemetry"
)

// Telemetry returns the settings that make Claude Code report each call to
// the meter, or nil when the feature is not being measured.
func Telemetry(meter, version string) func(step string) map[string]string {
	if meter == "" {
		return nil
	}
	return func(step string) map[string]string {
		return telemetry.Env(sandbox.Collector, meter, "tuskfish", step, version)
	}
}
