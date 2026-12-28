package spec

import (
	"slices"
	"strings"
	"testing"
)

const good = `# Corrigir gastos

Objetivo: corrigir erros.

Para o usuário: dá para corrigir um gasto.

## Histórias

- US-01: Como pessoa, quero corrigir.

## Restrições

- CON-01: Só o último.

## Critérios de aceite

- AC-01 (US-01, funcional): Mostra "Salvar" (com aspas).
  Continua aqui.
- **AC-02** (US-01, não funcional: segurança): Sem falha grave.
`

func TestGoodSpec(t *testing.T) {
	s := Parse(good)
	if p := s.Problems(9); len(p) > 0 {
		t.Fatal(p)
	}
	if !slices.Equal(s.Functional(), []string{"AC-01"}) || s.Criteria[1].Step != "segurança" || s.ForUser != "dá para corrigir um gasto." {
		t.Errorf("%+v", s)
	}
	if !strings.Contains(s.Criteria[0].Text, "Continua aqui") {
		t.Error("lost the second line:", s.Criteria[0].Text)
	}
}

func TestBadSpecs(t *testing.T) {
	for want, change := range map[string][2]string{
		"Para o usuário":   {"Para o usuário:", "Para quem usa:"},
		"US-09":            {"(US-01, funcional)", "(US-09, funcional)"},
		"não conheço":      {"não funcional: segurança", "não funcional: fé"},
		"não diz se é":     {"(US-01, funcional)", "(US-01)"},
		"precisa ter a":    {" (US-01, funcional):", ":"},
		"duas vezes":       {"**AC-02**", "AC-01"},
		"nenhuma história": {"- US-01: Como", "- Como"},
		"está vazio":       {" Sem falha grave.", ""},
	} {
		text := strings.Replace(good, change[0], change[1], 1)
		if p := strings.Join(Parse(text).Problems(9), "\n"); !strings.Contains(p, want) {
			t.Errorf("want %q, got %q", want, p)
		}
	}
	if p := Parse(good).Problems(1); len(p) != 1 || !strings.Contains(p[0], "Divida") {
		t.Error(p)
	}
	if len(Parse("").Problems(9)) == 0 {
		t.Error("an empty spec passed")
	}
}
