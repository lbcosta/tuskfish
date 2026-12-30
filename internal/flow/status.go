package flow

import (
	"context"
	"strings"
	"unicode"

	"github.com/lbcosta/tuskfish/internal/github"
	"github.com/lbcosta/tuskfish/internal/screen"
)

// standing is where a feature is: one sentence, and what to do about it.
type standing struct {
	paint      func(screen.Style, string) string
	head, next string
}

// Status tells where the feature is, why it stopped and what to do next.
func (f *Flow) Status(ctx context.Context) error {
	if f.Feature.Cleaned {
		f.cleaned()
		return nil
	}
	var p pull
	var err error
	if f.Feature.PR != 0 {
		p, err = f.pull(ctx)
	}
	read := f.Feature.PR != 0 && err == nil
	now, style := f.standing(p, read), f.style()
	f.say("%s\n", now.paint(style, wrapped("Feature "+f.Feature.ID+" "+now.head, style.Width)))
	f.showProgress()
	if read {
		f.say("")
		f.showPull(p)
	}
	if reason, _, _ := strings.Cut(f.Feature.Stopped, toGoOn); reason != "" {
		f.show("\nWhy it stopped:\n%s", reason)
	}
	f.showNext(wrapped("  "+now.next, style.Width))
	return err
}

// cleaned is the status of a feature whose folder is gone: how it ended and
// where its pull request is.
func (f *Flow) cleaned() {
	f.say("%s\n", f.style().Green("Feature "+f.Feature.ID+" is finished: the pull request was merged."))
	f.say("PR: https://github.com/%s/%s/pull/%d", f.GitHub.Owner, f.GitHub.Name, f.Feature.PR)
}

func (f *Flow) showProgress() {
	approved := "no"
	if f.Feature.ApprovedSpec != "" {
		approved = "yes"
	}
	f.say("  Spec approved: %s\n  Tasks ready: %d of %d", approved, len(f.Feature.Done), len(f.Feature.Tasks))
	for _, s := range f.Feature.Stages {
		f.say("  Verify, %s: %s", s.Name, s.Result)
	}
}

func (f *Flow) standing(p pull, read bool) standing {
	const another = "tuskfish chat, to start the next feature"
	switch {
	case read && p.Merged:
		return standing{screen.Style.Green, "is finished: the pull request was merged.", another}
	case read && p.State != "open":
		return standing{screen.Style.Red, "is closed: the pull request was closed without a merge.", another}
	case f.Feature.Stopped != "":
		return f.stopped()
	case read && f.Feature.Shipped == f.Feature.Head:
		return shipped(p)
	case f.Feature.ApprovedSpec == "":
		return standing{screen.Style.Yellow, "is waiting for you: the spec needs your approval.", "tuskfish check " + f.Feature.ID}
	}
	return standing{screen.Style.Bold, "is in progress.", f.command("run")}
}

// shipped is a feature whose pull request is open and up to date.
func shipped(p pull) standing {
	switch p.ci {
	case github.Green:
		return standing{screen.Style.Green, "is ready for your review: " + p.URL, "Review and merge: " + p.URL}
	case github.Red:
		return standing{screen.Style.Red, "has a pull request whose CI failed: " + p.URL, "See why: " + p.link}
	case github.NotStarted:
		return standing{screen.Style.Red, "has a pull request whose CI did not start: " + p.URL, "See why: " + p.link}
	}
	return standing{screen.Style.Bold, "is waiting for the CI of its pull request.", "Follow it: " + p.URL}
}

// toGoOn is how the reason of a Stop ends.
const toGoOn = "\nTo go on: "

func (f *Flow) stopped() standing {
	reason, next, ok := strings.Cut(f.Feature.Stopped, toGoOn)
	if !ok {
		return standing{screen.Style.Red, "stopped on an error.", f.command("run")}
	}
	first, _, _ := strings.Cut(reason, "\n")
	return standing{screen.Style.Yellow, "is waiting for you: " + asClause(first), next}
}

// asClause makes the first line of a reason go on after a colon.
func asClause(line string) string {
	line = strings.TrimSuffix(strings.TrimRight(line, ":."), ", because")
	r := []rune(line)
	if len(r) > 1 && !unicode.IsUpper(r[1]) {
		r[0] = unicode.ToLower(r[0])
	}
	return string(r) + "."
}
