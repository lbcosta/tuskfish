// Package gosrc reads Go source files the way the checks need it.
package gosrc

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"strings"
)

// Decls returns the source of every top-level declaration except imports. The
// key is the declared name; repeated names, such as init, get a number.
func Decls(name, src string) (map[string]string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, d := range file.Decls {
		key := declName(d)
		if key == "" {
			continue
		}
		for n := 2; out[key] != ""; n++ {
			key = fmt.Sprintf("%s#%d", declName(d), n)
		}
		out[key] = src[fset.Position(d.Pos()).Offset:fset.Position(d.End()).Offset]
	}
	return out, nil
}

func declName(d ast.Decl) string {
	switch d := d.(type) {
	case *ast.FuncDecl:
		if d.Recv != nil && len(d.Recv.List) > 0 {
			return typeName(d.Recv.List[0].Type) + "." + d.Name.Name
		}
		return d.Name.Name
	case *ast.GenDecl:
		if d.Tok == token.IMPORT {
			return ""
		}
		var names []string
		for _, s := range d.Specs {
			names = append(names, specNames(s)...)
		}
		return strings.Join(append([]string{d.Tok.String()}, names...), " ")
	}
	return ""
}

func specNames(s ast.Spec) []string {
	var out []string
	switch s := s.(type) {
	case *ast.TypeSpec:
		out = append(out, s.Name.Name)
	case *ast.ValueSpec:
		for _, n := range s.Names {
			out = append(out, n.Name)
		}
	}
	return out
}

func typeName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.StarExpr:
		return typeName(e.X)
	case *ast.IndexExpr:
		return typeName(e.X)
	case *ast.IndexListExpr:
		return typeName(e.X)
	case *ast.Ident:
		return e.Name
	}
	return "?"
}

// Stub says whether a file only declares things: every function body is empty,
// one return or one panic. It lets the tests compile before the code exists.
func Stub(name, src string) error {
	file, err := parser.ParseFile(token.NewFileSet(), name, src, parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	for _, d := range file.Decls {
		if f, ok := d.(*ast.FuncDecl); ok && !trivial(f.Body) {
			return fmt.Errorf("func %s has an implementation", f.Name.Name)
		}
	}
	literal := false
	ast.Inspect(file, func(n ast.Node) bool {
		if _, ok := n.(*ast.FuncLit); ok {
			literal = true
		}
		return true
	})
	if literal {
		return errors.New("it has a function literal")
	}
	return nil
}

func trivial(b *ast.BlockStmt) bool {
	if b == nil || len(b.List) == 0 {
		return true
	}
	if len(b.List) > 1 {
		return false
	}
	switch s := b.List[0].(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.ExprStmt:
		call, ok := s.X.(*ast.CallExpr)
		if !ok {
			return false
		}
		id, ok := call.Fun.(*ast.Ident)
		return ok && id.Name == "panic"
	}
	return false
}

var moduleLine = regexp.MustCompile(`(?m)^module\s+"?([^\s"]+)`)

// Module returns the module path of a go.mod.
func Module(gomod string) (string, error) {
	m := moduleLine.FindStringSubmatch(gomod)
	if m == nil {
		return "", errors.New("go.mod does not say the name of the module")
	}
	return m[1], nil
}
