// Package repoguard keeps instructions meant for other projects from being
// loaded by the agents that build this one.
package repoguard

import (
	"path"
	"slices"
	"strings"
)

// Names that Claude Code, Antigravity or similar tools load on their own.
var (
	activeFiles = []string{
		"agents.md", "agents.override.md", "claude.md", "claude.local.md", "gemini.md", "skill.md",
		".mcp.json", "mcp_config.json", "hooks.json", "plugin.json", "marketplace.json",
		".cursorrules", ".windsurfrules", "copilot-instructions.md",
	}
	activeDirs = []string{".claude", ".claude-plugin", ".agents", ".agent", ".gemini", ".antigravity", ".cursor"}
	// The only instruction file allowed under its real name.
	allowed = []string{"AGENTS.md"}
)

// Misplaced returns the paths that a tool would load by itself although they
// are not the building rules. Paths are slash-separated and relative to the
// repository root. Names are compared without case, because some file systems
// ignore it.
func Misplaced(paths []string) []string {
	var bad []string
	for _, p := range paths {
		if !slices.Contains(allowed, p) && active(p) {
			bad = append(bad, p)
		}
	}
	return bad
}

func active(p string) bool {
	lower := strings.ToLower(p)
	if slices.Contains(activeFiles, path.Base(lower)) {
		return true
	}
	return slices.ContainsFunc(strings.Split(lower, "/"), func(part string) bool {
		return slices.Contains(activeDirs, part)
	})
}
