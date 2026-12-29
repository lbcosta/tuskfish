package checks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/lbcosta/tuskfish/internal/sandbox"
)

// vulnEvent is one part of govulncheck's JSON output, which ends with code
// zero even when it finds something.
type vulnEvent struct {
	OSV *struct {
		ID      string `json:"id"`
		Summary string `json:"summary"`
	} `json:"osv"`
	Finding *struct {
		OSV   string `json:"osv"`
		Fixed string `json:"fixed_version"`
		Trace []struct {
			Module, Version, Function string
		} `json:"trace"`
	} `json:"finding"`
}

// Vulnerabilities looks for known flaws in the packages. One is serious when
// the project's code reaches it. The tool reads the public database, so this
// container has a network; it reads the code but does not run it.
func (c Checker) Vulnerabilities(ctx context.Context, dir string) ([]Finding, error) {
	var out bytes.Buffer
	code, msg, err := c.box(ctx, sandbox.Box{
		Net: sandbox.Downloads, Stdout: &out, Env: map[string]string{"CGO_ENABLED": "0"},
		Mounts:  []sandbox.Mount{{Host: dir, Path: sandbox.Work, ReadOnly: true}, c.ModulesMount()},
		Command: []string{"govulncheck", "-format=json", "./..."},
	}, sandbox.Checks)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("govulncheck did not finish (code %d): %s", code, tail(msg, 2000))
	}
	return vulnerabilities(&out)
}

func vulnerabilities(stream io.Reader) ([]Finding, error) {
	summary, order := map[string]string{}, []string{}
	found := map[string]*Finding{}
	for d := json.NewDecoder(stream); ; {
		var e vulnEvent
		if err := d.Decode(&e); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("could not understand the answer of govulncheck: %w", err)
		}
		if e.OSV != nil {
			summary[e.OSV.ID] = e.OSV.Summary
		}
		if e.Finding == nil || len(e.Finding.Trace) == 0 {
			continue
		}
		f, t := found[e.Finding.OSV], e.Finding.Trace[0]
		if f == nil {
			f = &Finding{Rule: e.Finding.OSV, Text: fmt.Sprintf("%s %s: %s. Fixed in %s", t.Module, t.Version, summary[e.Finding.OSV], fixed(e.Finding.Fixed))}
			found[f.Rule], order = f, append(order, f.Rule)
		}
		f.Serious = f.Serious || t.Function != ""
	}
	var list []Finding
	for _, id := range order {
		list = append(list, *found[id])
	}
	return list, nil
}

func fixed(version string) string {
	if version == "" {
		return "no version yet"
	}
	return version
}
