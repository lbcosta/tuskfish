package flow

import (
	"context"
	"fmt"
	"strings"
	"text/tabwriter"
)

// change lists the files of the last commit, with the lines that came in and
// went out. Only the step by step mode shows it.
func (f *Flow) change(ctx context.Context) (string, error) {
	if !f.Step {
		return "", nil
	}
	head := f.Feature.Head
	// Without -z, git escapes the control characters an agent may put in a name.
	diff := func(kind string) ([]string, error) {
		out, err := f.Feature.Repo().Git(ctx, "-c", "core.quotePath=false", "diff-tree", "-r", "--no-commit-id", "--no-renames", kind, head)
		return strings.Split(out, "\n"), err
	}
	kinds, err := diff("--name-status")
	if err != nil {
		return "", err
	}
	counts, err := diff("--numstat")
	if err != nil {
		return "", err
	}
	return "\n" + changedFiles(kinds, counts, f.Feature.Folder()+"/") +
		"To read every line, from the project's folder: git show " + head[:min(7, len(head))], nil
}

// changedFiles joins the two lists of git, which come in the same order. What
// tuskfish itself keeps in the feature's folder is only counted.
func changedFiles(kinds, counts []string, records string) string {
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	kept := 0
	for i, line := range kinds {
		kind, name, ok := strings.Cut(line, "\t")
		if !ok || i >= len(counts) {
			continue
		}
		if strings.HasPrefix(strings.TrimPrefix(name, `"`), records) {
			kept++
			continue
		}
		_, _ = fmt.Fprintf(w, "  %s\t%s\t%s\n", kindOfChange(kind), name, lineCount(counts[i]))
	}
	_ = w.Flush()
	if kept > 0 {
		_, _ = fmt.Fprintf(&b, "  and %d file(s) of tuskfish's records in %s\n", kept, records)
	}
	return "Files changed:\n" + b.String()
}

func kindOfChange(letter string) string {
	switch letter {
	case "A":
		return "new"
	case "D":
		return "deleted"
	}
	return "changed"
}

// lineCount reads one line of git's --numstat. A binary file has no lines.
func lineCount(line string) string {
	parts := strings.SplitN(line, "\t", 3)
	if len(parts) < 3 || parts[0] == "-" {
		return "binary"
	}
	return "+" + parts[0] + " -" + parts[1]
}
