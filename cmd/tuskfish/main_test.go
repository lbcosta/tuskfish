package main

import (
	"bytes"
	"errors"
	"testing"

	"github.com/lbcosta/tuskfish/internal/flow"
)

func TestAStopIsNotSaidTwice(t *testing.T) {
	for want, err := range map[string]error{
		"STOPPED\n": flow.Stop{Reason: "a gap", Next: "tuskfish chat 001", Shown: true},
		"STOPPED: a gap\nTo go on: tuskfish chat 001\n": flow.Stop{Reason: "a gap", Next: "tuskfish chat 001"},
		"ERROR: broke\n": errors.New("broke"),
	} {
		var out bytes.Buffer
		report(&out, err)
		if out.String() != want {
			t.Errorf("%q, want %q", out.String(), want)
		}
	}
}
