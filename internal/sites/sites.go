// Package sites reads and extends the list of sites that agents may open.
package sites

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// File is the list's place in the project.
const File = "docs/allowed-sites.md"

var (
	line = regexp.MustCompile(`^[-*]\s+(\S+?)(?::(?:\s.*)?)?$`)
	host = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z][a-z0-9-]*[a-z0-9]$`)
	link = regexp.MustCompile(`(?i)\bhttps?://([^\s/:?#)\]>"'` + "`" + `]+)`)
)

// Valid accepts one exact host: no scheme, port, path, wildcard or address.
func Valid(name string) bool { return host.MatchString(name) }

// Parse returns the hosts of the list. A line it cannot use is an error, so
// that nobody believes a site is allowed when it is not, or the opposite.
func Parse(text string) ([]string, error) {
	var out []string
	for l := range strings.Lines(text) {
		l = strings.TrimSpace(l)
		if !strings.HasPrefix(l, "- ") && !strings.HasPrefix(l, "* ") {
			continue
		}
		m := line.FindStringSubmatch(l)
		if m == nil || !Valid(m[1]) {
			return nil, fmt.Errorf("%s: %q must have the form \"- go.dev: why\", with one exact host", File, l)
		}
		out = append(out, m[1])
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// Add appends a site to the list.
func Add(text, name, why string) string {
	return strings.TrimRight(text, "\n") + "\n" + separator(text) + "- " + name + ": " + strings.Join(strings.Fields(why), " ") + "\n"
}

// separator keeps the first item apart from the text above it.
func separator(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if strings.HasPrefix(lines[len(lines)-1], "- ") {
		return ""
	}
	return "\n"
}

// Linked returns the hosts of the addresses in a text.
func Linked(text string) []string {
	var out []string
	for _, m := range link.FindAllStringSubmatch(text, -1) {
		out = append(out, strings.ToLower(strings.TrimRight(m[1], ".,;")))
	}
	slices.Sort(out)
	return slices.Compact(out)
}
