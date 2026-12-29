package checks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/lbcosta/tuskfish/internal/sandbox"
)

// Security looks for unsafe code with Semgrep. A finding is serious when its
// severity is high or critical and its confidence is medium or high.
func (c Checker) Security(ctx context.Context, dir string) ([]Finding, error) {
	var out bytes.Buffer
	code, msg, err := c.box(ctx, sandbox.Box{
		Stdout: &out, Mounts: []sandbox.Mount{{Host: dir, Path: sandbox.Work, ReadOnly: true}},
		Command: []string{
			"semgrep", "scan", "--config=/rules", "--json", "--quiet", "--metrics=off", "--disable-version-check",
			// Neither a comment nor an ignore file of the project hides code.
			"--disable-nosem", "--no-git-ignore", "--x-ignore-semgrepignore-files", "--exclude=*_test.go", "--timeout=30", ".",
		},
	}, sandbox.Semgrep)
	if err != nil {
		return nil, err
	}
	var report struct {
		Results []struct {
			CheckID string `json:"check_id"`
			Path    string `json:"path"`
			Start   struct {
				Line int `json:"line"`
			} `json:"start"`
			Extra struct {
				Severity, Message string
				Metadata          struct{ Confidence string }
			} `json:"extra"`
		} `json:"results"`
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil || code > 1 {
		return nil, errors.Join(fmt.Errorf("the Semgrep scan did not finish (code %d): %s", code, tail(msg, 2000)), err)
	}
	var list []Finding
	for _, r := range report.Results {
		list = append(list, Finding{
			File: strings.TrimPrefix(r.Path, "./"), Line: r.Start.Line, Rule: strings.TrimPrefix(r.CheckID, "rules."), Text: strings.Join(strings.Fields(r.Extra.Message), " "),
			Serious: slices.Contains([]string{"ERROR", "HIGH", "CRITICAL"}, r.Extra.Severity) && slices.Contains([]string{"MEDIUM", "HIGH"}, r.Extra.Metadata.Confidence),
		})
	}
	return list, nil
}
