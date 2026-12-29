package cli

import (
	"context"
	"errors"
	"testing"

	"github.com/lbcosta/tuskfish/internal/flow"
)

func TestStepped(t *testing.T) {
	for _, c := range []struct {
		args []string
		step bool
		bad  bool
	}{
		{args: []string{"001"}}, {args: []string{"-step", "001"}, step: true},
		{args: nil, bad: true}, {args: []string{"-step"}, step: true, bad: true}, {args: []string{"-stop", "001"}, bad: true},
		{args: []string{"001", "-step"}, bad: true},
	} {
		id, step, err := stepped(c.args, "run")
		if (err != nil) != c.bad || step != c.step || (!c.bad && id != "001") {
			t.Error(c.args, id, step, err)
		}
	}
}

func TestOnlyUnexpectedStopsNotify(t *testing.T) {
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	for _, c := range []struct {
		ctx  context.Context
		err  error
		want bool
	}{
		{t.Context(), nil, false}, {t.Context(), errors.New("broke"), true}, {t.Context(), flow.Stop{Reason: "Approve it."}, true},
		{t.Context(), flow.Stop{ByHand: true}, false}, {gone, errors.New("broke"), false},
	} {
		if got := unexpected(c.ctx, c.err); got != c.want {
			t.Error(c.err, got)
		}
	}
}
