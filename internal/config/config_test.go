package config

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/templates"
)

func template(t *testing.T) string {
	t.Helper()
	b, err := fs.ReadFile(templates.Files, "project/workflow.yaml.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Replace(string(b), "{{.Maintainer}}", "someone", 1)
}

func TestParseRefuses(t *testing.T) {
	good := template(t)
	if _, err := Parse([]byte(good)); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ old, new, want string }{
		"misspelled key":  {"max_loops:", "max_lops:", "max_lops"},
		"missing limit":   {"  max_loops: 2", "  max_loops: 0", "verify.max_loops"},
		"unknown effort":  {"effort: medium", "effort: huge", "models.builder.effort"},
		"unknown agent":   {"  builder: {", "  biulder: {", "models.biulder"},
		"no maintainer":   {"maintainer: someone", "maintainer: ''", "maintainer"},
		"no model chosen": {"  goldfish-spec: { model: choose-one }\n", "", "models.goldfish-spec"},
	} {
		text := strings.Replace(good, c.old, c.new, 1)
		if text == good {
			t.Fatalf("%s: the template changed, fix the test", name)
		}
		if _, err := Parse([]byte(text)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
