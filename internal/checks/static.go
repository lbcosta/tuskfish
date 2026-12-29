package checks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/lbcosta/tuskfish/internal/sandbox"
)

// lintConfig lives here, not in the project, so that the project cannot
// loosen its own checks.
const lintConfig = `version: "2"
run:
  timeout: 8m
  relative-path-mode: gomod
issues:
  uniq-by-line: false
  max-same-issues: 0
  max-issues-per-linter: 0
linters:
  default: none
  enable: [bodyclose, copyloopvar, cyclop, errcheck, errorlint, govet, ineffassign, rowserrcheck, sqlclosecheck, staticcheck, unused]
  settings:
    cyclop:
      max-complexity: %d
  exclusions:
    rules:
      - path: _test\.go
        linters: [cyclop, errcheck]
formatters:
  enable: [gofmt]
`

const configPath = "/tmp/golangci.yml"

var complexity = regexp.MustCompile(`^calculated cyclomatic complexity for function (\S+) is \d+`)

// Lint runs the static checks: types, common mistakes, format and complexity.
func (c Checker) Lint(ctx context.Context, dir string, maxComplexity int) ([]Finding, error) {
	tmp, err := os.MkdirTemp("", "tuskfish-lint-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	config := filepath.Join(tmp, "golangci.yml")
	if err := os.WriteFile(config, fmt.Appendf(nil, lintConfig, maxComplexity), 0o600); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	code, msg, err := c.box(ctx, sandbox.Box{
		Stdout: &out, Env: map[string]string{"GOLANGCI_LINT_CACHE": "/tmp/lint"},
		Mounts:  []sandbox.Mount{{Host: dir, Path: sandbox.Work, ReadOnly: true}, c.ModulesMount(), {Host: config, Path: configPath, ReadOnly: true}},
		Command: []string{"golangci-lint", "run", "--config=" + configPath, "--output.json.path=stdout", "--show-stats=false", "./..."},
	}, sandbox.Checks)
	if err != nil {
		return nil, err
	}
	var report struct {
		Issues []struct {
			FromLinter, Text string
			Pos              struct {
				Filename string
				Line     int
			}
		}
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil || (code > 1 && len(report.Issues) == 0) {
		return nil, errors.Join(fmt.Errorf("golangci-lint did not finish (code %d): %s", code, tail(msg, 2000)), err)
	}
	var list []Finding
	for _, i := range report.Issues {
		// The number changes with any edit, and the function was already too complex.
		text := complexity.ReplaceAllString(i.Text, "cyclomatic complexity of function $1 is above the limit")
		list = append(list, Finding{File: i.Pos.Filename, Line: i.Pos.Line, Rule: i.FromLinter, Text: text, Serious: true})
	}
	return list, nil
}
