package flow

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/lbcosta/tuskfish/internal/agent"
	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

const (
	standardsStage = "standards"
	maxPoints      = 5
	projectRule    = "Project rule"
	droppedPoints  = "A script dropped" // how the line about them begins
)

type standards struct {
	Points []point `json:"points" doc:"At most 5, the most useful first. Empty is a normal answer."`
}

type point struct {
	Rule       string `json:"rule" enum:"Project rule,Mysterious Name,Duplicated Code,Feature Envy,Data Clumps,Primitive Obsession,Repeated Switches,Shotgun Surgery,Divergent Change,Speculative Generality,Message Chains,Middle Man,Refused Bequest"`
	File       string `json:"file" doc:"File of the change, such as internal/web/server.go"`
	Code       string `json:"code" doc:"One line of that file, copied exactly."`
	SourceFile string `json:"source_file" doc:"Only for Project rule: constitution.md, an AGENTS.md or GLOSSARY.md. Empty otherwise."`
	SourceLine string `json:"source_line" doc:"Only for Project rule: the words of the rule, copied exactly. Empty otherwise."`
	Problem    string `json:"problem" doc:"In English, one sentence."`
	Suggestion string `json:"suggestion" doc:"In English, one sentence."`
}

func (p point) String() string {
	rule := "possible " + p.Rule
	if p.Rule == projectRule {
		rule = fmt.Sprintf("%s says %q", p.SourceFile, oneLine(p.SourceLine))
	}
	return oneLine(fmt.Sprintf("`%s`: %s Suggestion: %s (%s)", p.File, p.Problem, p.Suggestion, rule))
}

// standards asks another reader how the change fits the project's own rules.
// What it says goes to the pull request and never stops the feature, not even
// when the reader itself fails.
func (f *Flow) standards(ctx context.Context, in *inspection) (*failure, error) {
	dir, remove, err := f.copy(ctx, f.goldfishSees("spec.md"))
	if err != nil {
		return nil, err
	}
	defer remove()
	changed, err := f.changeFor(ctx, dir)
	if err != nil {
		return nil, err
	}
	if len(changed) == 0 {
		in.skipped = "no code changed"
		return nil, nil
	}
	request := fmt.Sprintf("Read the change of feature %s, in %s. The spec is in %s. These files changed:\n%s",
		f.Feature.ID, f.changePath(), f.Feature.Spec(), bullets(changed)) + f.decisions()
	got, _, err := agent.Ask[standards](ctx, f.Agents, f.session("standards-reviewer", "standards-reviewer", dir, request))
	if invalid, ok := errors.AsType[agent.InvalidError](err); ok {
		in.skipped = invalid.Error()
		return nil, nil
	}
	if quota, ok := errors.AsType[agent.QuotaError](err); ok {
		in.skipped = quota.Error()
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	in.notes = f.dropDecided(keepPoints(dir, changed, got.Points))
	return nil, nil
}

func (f *Flow) changePath() string { return f.Feature.Folder() + "/change.diff" }

// changeFor writes the difference to main in the reader's copy and lists the
// code files it touches. Those that went away are only in the difference.
func (f *Flow) changeFor(ctx context.Context, dir string) ([]string, error) {
	repo := f.Feature.Repo()
	args := []string{f.Feature.Base, "HEAD", "--", ".", ":(exclude)specs", ":(exclude)docs", ":(exclude)go.sum"}
	diff, err := repo.Git(ctx, append([]string{"diff", "--no-renames", "--no-ext-diff"}, args...)...)
	if err != nil {
		return nil, err
	}
	names, err := repo.Git(ctx, append([]string{"diff", "--no-renames", "--name-only", "--diff-filter=d", "-z"}, args...)...)
	if err != nil {
		return nil, err
	}
	var files []string
	for name := range strings.SplitSeq(names, "\x00") {
		if name != "" {
			files = append(files, name)
		}
	}
	return files, workspace.Write(dir, f.changePath(), diff+"\n")
}

// keepPoints drops what the reader cannot back with words that exist, and says
// how many went away.
func keepPoints(dir string, changed []string, points []point) []string {
	var out []string
	dropped := 0
	for _, p := range points {
		if !slices.Contains(changed, p.File) || !quoted(dir, p.File, p.Code) || !p.backed(dir) {
			dropped++
		} else if len(out) < maxPoints {
			out = append(out, p.String())
		}
	}
	if dropped > 0 {
		out = append(out, fmt.Sprintf(droppedPoints+" %d other point(s), because the words they quote were not found.", dropped))
	}
	return out
}

func (p point) backed(dir string) bool {
	if p.Rule != projectRule {
		return true
	}
	return slices.Contains([]string{"constitution.md", "AGENTS.md", glossary}, path.Base(p.SourceFile)) && quoted(dir, p.SourceFile, p.SourceLine)
}

// quoted says whether a file has these words, whatever the line breaks.
func quoted(dir, file, words string) bool {
	text, err := workspace.Read(dir, file)
	return err == nil && oneLine(words) != "" && strings.Contains(oneLine(text), oneLine(words))
}

// standardsNotes gives the pull request what the last reader said.
func (f *Flow) standardsNotes() ([]string, string) {
	for _, s := range f.Feature.Stages {
		if s.Name == standardsStage {
			if s.Result == feature.Skipped {
				return nil, "This reading did not run: " + s.Why + "."
			}
			return s.Notes, "Nothing."
		}
	}
	return nil, "This reading did not run."
}
