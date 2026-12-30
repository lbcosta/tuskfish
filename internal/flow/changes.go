package flow

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/screen"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

// readDir keeps the documents as the maintainer last read them.
func (f *Flow) readDir() string { return filepath.Join(f.Feature.Dir, "read") }

// keepRead copies the documents of the spec as they are now.
func (f *Flow) keepRead() error {
	files, err := f.specFiles()
	if err != nil {
		return err
	}
	if err := os.RemoveAll(f.readDir()); err != nil {
		return err
	}
	if err := os.MkdirAll(f.readDir(), 0o700); err != nil {
		return err
	}
	for _, name := range files {
		text, err := workspace.Read(f.Feature.Tree, name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err == nil {
			err = workspace.Write(f.readDir(), name, text)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// keepReadIfSeen keeps the documents after an interview, unless a swap is still
// waiting for the maintainer: the copy from before it must stay.
func (f *Flow) keepReadIfSeen() error {
	if len(f.Feature.Swaps) > 0 {
		return f.ensureRead()
	}
	return f.keepRead()
}

func (f *Flow) ensureRead() error {
	if f.hasRead() {
		return nil
	}
	return f.keepRead()
}

// hasRead is false for a feature that started before the copy existed.
func (f *Flow) hasRead() bool {
	info, err := os.Stat(f.readDir())
	return err == nil && info.IsDir()
}

// difference is what changed in one file since the maintainer read it.
type difference struct {
	name  string
	lines []string // each begins with "- " or "+ "
}

func (f *Flow) differences() ([]difference, error) {
	if !f.hasRead() {
		return nil, nil
	}
	files := []string{f.Feature.Spec(), f.Feature.Folder() + "/diagrams.md", glossary}
	var out []difference
	for _, name := range files {
		before, err := textOr(f.readDir(), name)
		if err != nil {
			return nil, err
		}
		after, err := textOr(f.Feature.Tree, name)
		if err != nil {
			return nil, err
		}
		if lines := changedLines(before, after); len(lines) > 0 {
			out = append(out, difference{name, lines})
		}
	}
	return out, nil
}

// textOr is the text of a file, empty when there is none.
func textOr(dir, name string) (string, error) {
	text, err := workspace.Read(dir, name)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return text, err
}

func splitLines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

// changedLines compares two texts line by line, keeping the longest sequence of
// lines that both have.
func changedLines(before, after string) []string {
	a, b := splitLines(before), splitLines(after)
	common := commonLengths(a, b)
	var out []string
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			i, j = i+1, j+1
		case i < len(a) && (j == len(b) || common[i+1][j] >= common[i][j+1]):
			out = append(out, "- "+a[i])
			i++
		default:
			out = append(out, "+ "+b[j])
			j++
		}
	}
	return out
}

// commonLengths says, for a[i:] and b[j:], how many lines the longest sequence
// in both has.
func commonLengths(a, b []string) [][]int {
	common := make([][]int, len(a)+1)
	for i := range common {
		common[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				common[i][j] = common[i+1][j+1] + 1
			} else {
				common[i][j] = max(common[i+1][j], common[i][j+1])
			}
		}
	}
	return common
}

// showChanges is the part of a screen that says what changed since the
// maintainer read the spec. A feature without the copy shows nothing.
func (f *Flow) showChanges() error {
	list, err := f.differences()
	if err != nil {
		return err
	}
	swaps, err := f.standingSwaps()
	if err != nil {
		return err
	}
	if len(list) == 0 && len(swaps) == 0 {
		if f.hasRead() {
			f.say("\nNothing changed since you last read it.")
		}
		return nil
	}
	f.say("\n%s", f.style().Bold("What changed since you last read it"))
	for _, d := range list {
		f.say("\n  %s", d.name)
		for _, line := range d.lines {
			f.sayChanged(line)
		}
	}
	f.showSwaps(swaps)
	return nil
}

// showUnread is showChanges before an approval, only when there is something.
func (f *Flow) showUnread() error {
	list, err := f.differences()
	if err != nil {
		return err
	}
	swaps, err := f.standingSwaps()
	if err != nil || len(list) == 0 && len(swaps) == 0 {
		return err
	}
	if err := f.showChanges(); err != nil {
		return err
	}
	f.say("")
	return nil
}

func (f *Flow) sayChanged(line string) {
	style := f.style()
	paint := style.Green
	if strings.HasPrefix(line, "- ") {
		paint = style.Red
	}
	// An agent wrote it: it must not move the cursor.
	line = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, line)
	for part := range strings.SplitSeq(screen.Wrap("  "+line, "      ", style.Width), "\n") {
		f.say("%s", paint(part))
	}
}

// standingSwaps are the swaps whose words are still there: a later interview may
// have written over one.
func (f *Flow) standingSwaps() ([]feature.Swap, error) {
	var out []feature.Swap
	for _, s := range f.Feature.Swaps {
		text, err := textOr(f.Feature.Tree, s.File)
		if err != nil {
			return nil, err
		}
		if strings.Contains(text, s.New) {
			out = append(out, s)
		}
	}
	return out, nil
}

// showSwaps says why each change that nobody asked the maintainer about was made.
func (f *Flow) showSwaps(swaps []feature.Swap) {
	if len(swaps) == 0 {
		return
	}
	f.say("\n  Changed without asking you, with the proof:")
	var said []string
	for _, s := range swaps {
		line := oneLine(s.Why) + " (proof in " + s.Source + ")"
		if !slices.Contains(said, line) {
			said = append(said, line)
			f.say("%s", screen.Wrap("    "+line, "    ", f.style().Width))
		}
	}
}
