package config

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// ErrOld means that the file only fails because an older tuskfish wrote it.
var ErrOld = errors.New("this project was created by an older tuskfish. Run: tuskfish upgrade")

// Rename is an agent that has a new name.
type Rename struct{ Old, New string }

// Renamed lists the agents that older projects know by another name. The name
// is that of the key in models and of the file in the project.
var Renamed = []Rename{
	{"goldfish-spec", "spec-reviewer"},
	{"goldfish-analyze", "plan-reviewer"},
	{"goldfish-converge", "code-reviewer"},
	{"goldfish-standards", "standards-reviewer"},
}

var modelKey = regexp.MustCompile(`^(\s+)([\w-]+)(\s*:)`)

// Upgrade brings the text of an older workflow.yaml up to date and says what it
// changed. It works line by line: writing the YAML again would lose the blank
// lines and the layout of the maintainer.
func Upgrade(text string) (string, []string) {
	lines := strings.SplitAfter(text, "\n")
	var changes []string
	models := false
	for i, line := range lines {
		if topLevel(line) {
			models = strings.HasPrefix(line, "models:")
			continue
		}
		if !models {
			continue
		}
		var change string
		if lines[i], change = renameKey(line); change != "" {
			changes = append(changes, change)
		}
	}
	return strings.Join(lines, ""), changes
}

// topLevel says whether a line starts a section: it has text, is not a comment
// and is not indented.
func topLevel(line string) bool {
	return strings.TrimSpace(line) != "" && !strings.ContainsAny(line[:1], " \t#")
}

func renameKey(line string) (string, string) {
	m := modelKey.FindStringSubmatch(line)
	if m == nil {
		return line, ""
	}
	for _, r := range Renamed {
		if m[2] == r.Old {
			return m[1] + r.New + m[3] + line[len(m[0]):], fmt.Sprintf("models: %s is now %s", r.Old, r.New)
		}
	}
	return line, ""
}

// outdated says whether upgrading is all the text needs.
func outdated(b []byte) bool {
	text, changes := Upgrade(string(b))
	if len(changes) == 0 {
		return false
	}
	_, err := Parse([]byte(text))
	return err == nil
}
