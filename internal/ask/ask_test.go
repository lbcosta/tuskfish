package ask

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestAnswers(t *testing.T) {
	a := New(strings.NewReader("\n  hi \none\ntwo\n\n7\n2\nYES\n"), io.Discard)
	if s, err := a.Text("?"); s != "hi" || err != nil {
		t.Errorf("Text = %q, %v", s, err)
	}
	if s, err := a.Paragraph("?"); s != "one\ntwo" || err != nil {
		t.Errorf("Paragraph = %q, %v", s, err)
	}
	if i, err := a.Choice("?", "a", "b"); i != 1 || err != nil {
		t.Errorf("Choice = %d, %v", i, err)
	}
	if ok, err := a.Yes("?"); !ok || err != nil {
		t.Errorf("Yes = %v, %v", ok, err)
	}
	if ok, err := a.Yes("?"); ok || !errors.Is(err, ErrClosed) {
		t.Errorf("closed input gave %v, %v", ok, err)
	}
}
