package flow

import (
	"context"
	"strconv"
	"strings"
)

// size pauses when the feature grew past what one pull request should hold.
func (f *Flow) size(ctx context.Context) error {
	lines, err := f.codeLines(ctx)
	if err != nil || lines <= max(f.Config.PR.MaxLines, f.Feature.Lines) {
		return err
	}
	return f.stop("approve", "The feature already has %d lines of code, without tests. The project's limit is %d.\nYou can go on like this, or go back to the spec and split it: tuskfish chat %s", lines, f.Config.PR.MaxLines, f.Feature.ID)
}

// codeLines counts added and removed lines of code, without tests.
func (f *Flow) codeLines(ctx context.Context) (int, error) {
	out, err := f.Feature.Repo().Git(ctx, "diff", "--numstat", "--no-renames", f.Feature.Base, "HEAD", "--", ".",
		":(exclude)specs", ":(exclude)docs", ":(exclude)*_test.go", ":(exclude,glob)**/testdata/**", ":(exclude)go.sum", ":(exclude)*.md")
	if err != nil {
		return 0, err
	}
	total := 0
	for line := range strings.Lines(out) {
		for _, n := range strings.Fields(line)[:2] {
			v, _ := strconv.Atoi(n) // "-" for a binary file
			total += v
		}
	}
	return total, nil
}

// approveRest handles what can wait for the maintainer after the plan.
func (f *Flow) approveRest(ctx context.Context) error {
	switch {
	case f.Feature.Analysis != nil && !f.Feature.AnalysisOK:
		return f.approveAnalysis()
	case len(f.Feature.WantPaths) > 0:
		return f.approvePaths()
	}
	lines, err := f.codeLines(ctx)
	if err != nil {
		return err
	}
	if lines <= max(f.Config.PR.MaxLines, f.Feature.Lines) {
		return f.stop("run", "Nothing waits for your approval.")
	}
	return f.approveSize(lines)
}

func (f *Flow) approvePaths() error {
	want := f.Feature.WantPaths
	f.say("The Builder wants to change sensitive files in feature %s:\n%s", f.Feature.ID, bullets(want))
	yes, err := f.Ask.Sure("Do you allow it?")
	if err != nil {
		return err
	}
	if yes {
		f.Feature.Paths = append(f.Feature.Paths, want...)
	} else {
		f.Feature.NoPaths = append(f.Feature.NoPaths, want...)
	}
	f.Feature.WantPaths = nil
	if err := f.Feature.Record("approval", map[string]any{"what": "paths", "accepted": yes, "paths": want}); err != nil {
		return err
	}
	return f.Feature.Save()
}

func (f *Flow) approveSize(lines int) error {
	yes, err := f.Ask.Sure("The feature has " + strconv.Itoa(lines) + " lines of code, above the limit. Go on like this?")
	if err != nil {
		return err
	}
	if !yes {
		return f.stop("chat", "To split the feature, take criteria out of the spec in the interview.")
	}
	f.Feature.Lines = lines
	if err := f.Feature.Record("approval", map[string]any{"what": "size", "lines": lines}); err != nil {
		return err
	}
	return f.Feature.Save()
}
