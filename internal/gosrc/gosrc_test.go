package gosrc

import "testing"

func TestDecls(t *testing.T) {
	src := "package x\n\nimport \"testing\"\n\nvar a, b = 1, 2\n\ntype T[K any] struct{}\n\nfunc (t *T[K]) Do() {}\n\nfunc init() {}\nfunc init() { a = 3 }\n\n// Doc.\nfunc TestX(t *testing.T) { t.Log(a) }\n"
	got, err := Decls("x_test.go", src)
	if err != nil || len(got) != 6 {
		t.Fatal(got, err)
	}
	for k, want := range map[string]string{"var a b": "var a, b = 1, 2", "T.Do": "func (t *T[K]) Do() {}", "init#2": "func init() { a = 3 }", "TestX": "func TestX(t *testing.T) { t.Log(a) }"} {
		if got[k] != want {
			t.Errorf("%s: %q", k, got[k])
		}
	}
	if _, err := Decls("x.go", "package"); err == nil {
		t.Error("broken source must be an error")
	}
}

func TestStub(t *testing.T) {
	for src, want := range map[string]bool{
		"func A() {}": true,
		"func A() (int, error) { return 0, nil }":         true,
		"func A() { panic(\"not ready\") }":               true,
		"type A interface{ B() }":                         true,
		"func A() int { x := 1; return x }":               false,
		"func A() { println() }":                          false,
		"func A() func() { return func() { println() } }": false,
		"var A = func() int { return 1 }":                 false,
	} {
		if err := Stub("a.go", "package a\n"+src+"\n"); (err == nil) != want {
			t.Errorf("%s: %v", src, err)
		}
	}
}

func TestModule(t *testing.T) {
	if m, err := Module("// x\nmodule example.com/app // y\n\ngo 1.27\n"); err != nil || m != "example.com/app" {
		t.Error(m, err)
	}
	if _, err := Module("go 1.27\n"); err == nil {
		t.Error("want an error")
	}
}
