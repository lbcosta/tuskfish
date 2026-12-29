package flow

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/config"
)

// The screens name the agent's role. Which program runs it is a setting.
func TestTheScreensDoNotNameTheProgramBehindAnAgent(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if text, ok := n.(*ast.BasicLit); ok && (strings.Contains(text.Value, "Gemini") || strings.Contains(text.Value, "Claude")) {
				t.Errorf("%s shows the program instead of the role: %s", name, text.Value)
			}
			return true
		})
	}
}

func TestEveryAgentHasATitle(t *testing.T) {
	for _, a := range append(append([]string{}, config.ClaudeAgents...), config.GeminiAgents...) {
		if strings.HasPrefix(config.Title(a), "agent") {
			t.Error("without a title:", a)
		}
	}
}
