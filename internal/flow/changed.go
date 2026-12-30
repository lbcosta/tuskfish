package flow

import (
	"context"
	"fmt"
	"strings"

	"github.com/lbcosta/tuskfish/internal/screen"
)

// change lists the files of the last commit under a heading, and how to read
// every line. Only the step by step mode shows it.
func (f *Flow) change(ctx context.Context) (string, error) {
	if !f.Step {
		return "", nil
	}
	files, err := f.fileList(ctx)
	if err != nil {
		return "", err
	}
	head := f.Feature.Head
	return "\nFiles changed:\n" + files + "To read every line, from the project's folder: git show " + head[:min(7, len(head))], nil
}

// fileList lists the files of the last commit, with the lines that came in and
// went out.
func (f *Flow) fileList(ctx context.Context) (string, error) {
	// Without -z, git escapes the control characters an agent may put in a name.
	diff := func(kind string) ([]string, error) {
		out, err := f.Feature.Repo().Git(ctx, "-c", "core.quotePath=false", "diff-tree", "-r", "--no-commit-id", "--no-renames", kind, f.Feature.Head)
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
	return changedFiles(kinds, counts, f.Feature.Folder()+"/", f.style()), nil
}

// changedFiles joins the two lists of git, which come in the same order. What
// tuskfish itself keeps in the feature's folder is only counted.
func changedFiles(kinds, counts []string, records string, style screen.Style) string {
	var files [][3]string // kind, name, lines
	widest, kept := 0, 0
	for i, line := range kinds {
		kind, name, ok := strings.Cut(line, "\t")
		if !ok || i >= len(counts) {
			continue
		}
		if strings.HasPrefix(strings.TrimPrefix(name, `"`), records) {
			kept++
			continue
		}
		widest = max(widest, screen.Columns(name))
		files = append(files, [3]string{kindOfChange(kind), name, lineCount(counts[i], style)})
	}
	var b strings.Builder
	paint := map[string]func(string) string{"new": style.Green, "deleted": style.Red}
	for _, file := range files {
		kind := fmt.Sprintf("%-7s", file[0])
		if color := paint[file[0]]; color != nil {
			kind = color(file[0]) + kind[len(file[0]):]
		}
		_, _ = fmt.Fprintf(&b, "  %s  %s%s  %s\n", kind, file[1], strings.Repeat(" ", widest-screen.Columns(file[1])), file[2])
	}
	if kept > 0 {
		_, _ = fmt.Fprintf(&b, "  and %d file(s) of tuskfish's records in %s\n", kept, records)
	}
	return b.String()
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

// lineCount reads one line of git's --numstat. A binary file has no lines. A
// side with no lines is left out.
func lineCount(line string, style screen.Style) string {
	parts := strings.SplitN(line, "\t", 3)
	if len(parts) < 3 || parts[0] == "-" {
		return "binary"
	}
	var out []string
	if parts[0] != "0" {
		out = append(out, style.Green("+"+parts[0]))
	}
	if parts[1] != "0" {
		out = append(out, style.Red("-"+parts[1]))
	}
	return strings.Join(out, " ")
}
