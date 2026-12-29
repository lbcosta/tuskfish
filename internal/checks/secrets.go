package checks

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
)

// leaks is the exit code we ask gitleaks to use when it finds something.
const leaks = 9

// Secrets looks for keys and passwords in the files of dir. It never returns
// the secret itself.
func (c Checker) Secrets(ctx context.Context, dir string) ([]string, error) {
	var out bytes.Buffer
	code, msg, err := c.run(ctx, dir, &out, "gitleaks", "dir", "--redact", "--no-banner", "--log-level=error", "--ignore-gitleaks-allow",
		fmt.Sprintf("--exit-code=%d", leaks), "--report-format=json", "--report-path=-", ".")
	if err != nil {
		return nil, err
	}
	if code != 0 && code != leaks {
		return nil, fmt.Errorf("gitleaks did not run (code %d): %s", code, tail(msg, 2000))
	}
	var found []struct {
		RuleID, File string
		StartLine    int
	}
	if err := json.Unmarshal(out.Bytes(), &found); err != nil && code == leaks {
		return nil, fmt.Errorf("could not understand the answer of gitleaks: %w", err)
	}
	var list []string
	for _, f := range found {
		list = append(list, fmt.Sprintf("%s:%d looks like a key or password (%s)", f.File, f.StartLine, f.RuleID))
	}
	if code == leaks && len(list) == 0 {
		return nil, fmt.Errorf("gitleaks reported a secret without saying where: %s", tail(msg, 2000))
	}
	return list, nil
}
