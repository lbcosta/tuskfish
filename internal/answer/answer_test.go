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
		``:                                "vazia",
		`all good`:                        "JSON",
		`{"ok":true}`:                     "falta gaps",
		`{"ok":true,"gaps":null}`:         "falta gaps",
		`{"ok":"yes","gaps":[]}`:          "tipo errado",
		`{"ok":true,"gaps":[{"id":"1"}]}`: "falta gaps[0].kind",
		`{"ok":true,"gaps":[{"id":"1","kind":"c"}]}`: "não aceita",
		`{"ok":true,"gaps":{}}`:                      "lista",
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
