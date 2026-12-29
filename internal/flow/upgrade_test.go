package flow

import (
	"io"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/workspace"
)

// mainMoves commits a file to main, and the feature's folder learns of it.
func (b *bench) mainMoves(name, text string) {
	b.t.Helper()
	b.write(b.origin.Dir, name, text)
	_, err := b.origin.Commit(b.t.Context(), "feat: other", ".")
	must(b.t, err)
	_, err = b.Feature.Repo().Git(b.t.Context(), "fetch", "-q", "origin")
	must(b.t, err)
}

// byHand runs git in the feature's folder as the maintainer would.
func (b *bench) byHand(args ...string) {
	b.t.Helper()
	r := b.Feature.Repo().WithEnv("GIT_AUTHOR_NAME=x", "GIT_AUTHOR_EMAIL=x@localhost", "GIT_COMMITTER_NAME=x", "GIT_COMMITTER_EMAIL=x@localhost")
	_, err := r.Git(b.t.Context(), args...)
	must(b.t, err)
}

func TestCIReadsAnOldMain(t *testing.T) {
	b := newBench(t)
	current, err := workspace.Read(b.origin.Dir, "workflow.yaml")
	must(t, err)
	old := strings.NewReplacer(
		"  spec-reviewer:", "  goldfish-spec:", "  plan-reviewer:", "  goldfish-analyze:",
		"  code-reviewer:", "  goldfish-converge:", "  standards-reviewer:", "  goldfish-standards:",
	).Replace(current)
	if old == current {
		t.Fatal("the template changed, fix the test")
	}
	b.mainMoves("workflow.yaml", old)
	ci := CI{Repo: b.Feature.Repo(), Checks: b.Checks, Out: io.Discard}
	must(t, ci.Run(t.Context()))
}

// Before the feature has a commit of its own, merging main only moves the
// branch forward.
func TestApproveAfterBringingMain(t *testing.T) {
	b := newBench(t)
	b.mainMoves("other.go", "package app\n")
	b.byHand("merge", "-q", "origin/main")
	b.approveSpec()
}

func TestApproveAfterMergingMainIntoCommits(t *testing.T) {
	b := newBench(t)
	b.approveSpec()
	b.writeSpec(goodSpec + "\nMore.\n")
	b.mainMoves("other.go", "package app\n")
	b.byHand("merge", "-q", "--no-ff", "origin/main")
	b.approveSpec()
}

func TestApproveRefusesACommitThatIsNotFromMain(t *testing.T) {
	b := newBench(t)
	b.byHand("commit", "-q", "--allow-empty", "-m", "mine")
	must(t, b.Check(t.Context(), false))
	b.answers("yes")
	b.wantStop(b.Approve(t.Context()), "did not make", "run")
}
