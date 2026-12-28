package ledger

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func filled(t *testing.T) Ledger {
	t.Helper()
	l := Ledger{filepath.Join(t.TempDir(), "ledger")}
	for _, k := range []string{"one", "two", "three"} {
		if _, err := l.Append(k, "07", "simple", map[string]string{"text": "ação <b>"}); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

func TestAppendAndRead(t *testing.T) {
	rs, err := filled(t).Read()
	if err != nil || len(rs) != 3 {
		t.Fatalf("got %d records, %v", len(rs), err)
	}
	var d map[string]string
	if err := rs[1].Decode(&d); err != nil || d["text"] != "ação <b>" || rs[1].Kind != "two" {
		t.Errorf("record 2 = %+v, %v", rs[1], err)
	}
}

func TestTamperingIsFound(t *testing.T) {
	cases := map[string]struct {
		change func([]byte) []byte
		line   int
	}{
		"edited": {func(b []byte) []byte { return bytes.Replace(b, []byte("two"), []byte("TWO"), 1) }, 2},
		"removed": {func(b []byte) []byte {
			ls := bytes.SplitAfter(b, []byte("\n"))
			return bytes.Join([][]byte{ls[0], ls[2]}, nil)
		}, 2},
		"incomplete": {func(b []byte) []byte { return b[:len(b)-20] }, 3},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			l := filled(t)
			b, _ := os.ReadFile(l.Path)
			os.WriteFile(l.Path, c.change(b), 0o600)
			_, err := l.Read()
			var broken BrokenError
			if !errors.As(err, &broken) || broken.Line != c.line {
				t.Errorf("Read error = %v, want break at line %d", err, c.line)
			}
			if _, err := l.Append("more", "", "", nil); err == nil {
				t.Error("Append accepted a broken ledger")
			}
		})
	}
}

func TestConcurrentAppends(t *testing.T) {
	l := Ledger{filepath.Join(t.TempDir(), "ledger")}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { l.Append("x", "", "", nil) })
	}
	wg.Wait()
	if rs, err := l.Read(); err != nil || len(rs) != 20 {
		t.Errorf("got %d records, %v", len(rs), err)
	}
}
