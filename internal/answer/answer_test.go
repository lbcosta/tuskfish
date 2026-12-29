package answer

import (
	"strings"
	"testing"
)

type gap struct {
	ID   string `json:"id"`
	Kind string `json:"kind" enum:"a,b"`
}
type reply struct {
	OK   bool  `json:"ok"`
	Gaps []gap `json:"gaps" doc:"what is missing"`
}

func TestParse(t *testing.T) {
	for text, want := range map[string]string{
		`{"ok":true,"gaps":[{"id":"1","kind":"a"}]}`:     "",
		"Sure:\n```json\n{\"ok\":true,\"gaps\":[]}\n```": "",
		``:                                "empty",
		`all good`:                        "JSON",
		`{"ok":true}`:                     "missing gaps",
		`{"ok":true,"gaps":null}`:         "missing gaps",
		`{"ok":"yes","gaps":[]}`:          "wrong type",
		`{"ok":true,"gaps":[{"id":"1"}]}`: "missing gaps[0].kind",
		`{"ok":true,"gaps":[{"id":"1","kind":"c"}]}`: "does not accept",
		`{"ok":true,"gaps":{}}`:                      "list",
	} {
		_, err := Parse[reply](text)
		if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", text, err, want)
		}
	}
}

func TestSchema(t *testing.T) {
	const want = `{"additionalProperties":false,"properties":{"gaps":{"description":"what is missing","items":{"additionalProperties":false,"properties":{"id":{"type":"string"},"kind":{"enum":["a","b"],"type":"string"}},"required":["id","kind"],"type":"object"},"type":"array"},"ok":{"type":"boolean"}},"required":["ok","gaps"],"type":"object"}`
	if got := Schema[reply](); got != want {
		t.Error(got)
	}
}
