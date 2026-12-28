// Package answer turns a Go type into the JSON Schema sent to an agent and
// checks the agent's answer against the same type.
package answer

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// Schema describes T, whose fields carry `json`, and optionally `doc` and
// `enum`, tags. T may hold strings, bools, ints, slices and structs.
func Schema[T any]() string {
	b, _ := json.Marshal(schema(reflect.TypeFor[T](), "")) // maps of plain values always encode
	return string(b)
}

func schema(t reflect.Type, tag reflect.StructTag) map[string]any {
	s := map[string]any{}
	if d := tag.Get("doc"); d != "" {
		s["description"] = d
	}
	switch t.Kind() {
	case reflect.Bool:
		s["type"] = "boolean"
	case reflect.Int:
		s["type"] = "integer"
	case reflect.Slice:
		s["type"], s["items"] = "array", schema(t.Elem(), enumOnly(tag))
	case reflect.Struct:
		props, required := map[string]any{}, []string{}
		for f := range fields(t) {
			props[f.Tag.Get("json")] = schema(f.Type, f.Tag)
			required = append(required, f.Tag.Get("json"))
		}
		s["type"], s["properties"], s["required"], s["additionalProperties"] = "object", props, required, false
	default:
		s["type"] = "string"
		if e := tag.Get("enum"); e != "" {
			s["enum"] = strings.Split(e, ",")
		}
	}
	return s
}

func enumOnly(tag reflect.StructTag) reflect.StructTag {
	return reflect.StructTag(fmt.Sprintf(`enum:%q`, tag.Get("enum")))
}

func fields(t reflect.Type) func(func(reflect.StructField) bool) {
	return func(yield func(reflect.StructField) bool) {
		for i := range t.NumField() {
			if !yield(t.Field(i)) {
				return
			}
		}
	}
}

// Parse reads an answer. Every field must be there, with the right type. When
// text surrounds the JSON object, the last object that fits is used.
func Parse[T any](text string) (T, error) {
	var zero T
	v, first := parse[T](text)
	if first == nil {
		return v, nil
	}
	for i := len(text) - 1; i >= 0; i-- {
		if text[i] != '{' {
			continue
		}
		var raw json.RawMessage
		if json.NewDecoder(strings.NewReader(text[i:])).Decode(&raw) != nil {
			continue
		}
		if v, err := parse[T](string(raw)); err == nil {
			return v, nil
		}
	}
	return zero, first
}

func parse[T any](text string) (T, error) {
	var v T
	if strings.TrimSpace(text) == "" {
		return v, errors.New("resposta vazia")
	}
	var raw any
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		return v, errors.New("a resposta não é um JSON válido")
	}
	if p := problems(reflect.TypeFor[T](), "", raw, ""); len(p) > 0 {
		return v, errors.New("resposta incompleta: " + strings.Join(p, "; "))
	}
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		return v, fmt.Errorf("resposta com campo de tipo errado: %w", err)
	}
	return v, nil
}

func problems(t reflect.Type, tag reflect.StructTag, v any, path string) []string {
	switch t.Kind() {
	case reflect.Struct:
		m, ok := v.(map[string]any)
		if !ok {
			return []string{path + " devia ser um objeto"}
		}
		return structProblems(t, m, path)
	case reflect.Slice:
		list, ok := v.([]any)
		if !ok {
			return []string{path + " devia ser uma lista"}
		}
		var p []string
		for i, x := range list {
			p = append(p, problems(t.Elem(), enumOnly(tag), x, fmt.Sprintf("%s[%d]", path, i))...)
		}
		return p
	case reflect.String:
		s, ok := v.(string)
		if !ok {
			return []string{path + " devia ser um texto"}
		}
		if e := tag.Get("enum"); e != "" && !slices.Contains(strings.Split(e, ","), s) {
			return []string{fmt.Sprintf("%s não aceita %q", path, s)}
		}
	}
	return nil
}

func structProblems(t reflect.Type, m map[string]any, path string) []string {
	var p []string
	for f := range fields(t) {
		name := strings.TrimPrefix(path+"."+f.Tag.Get("json"), ".")
		x, ok := m[f.Tag.Get("json")]
		if !ok || x == nil {
			p = append(p, "falta "+name)
			continue
		}
		p = append(p, problems(f.Type, f.Tag, x, name)...)
	}
	return p
}
