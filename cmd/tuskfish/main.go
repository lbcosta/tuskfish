// Command tuskfish leads a feature from the request to the pull request.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/lbcosta/tuskfish/internal/ask"
	"github.com/lbcosta/tuskfish/internal/cli"
	"github.com/lbcosta/tuskfish/internal/flow"
	"github.com/lbcosta/tuskfish/internal/sandbox"
	"github.com/lbcosta/tuskfish/internal/screen"
)

// report writes why a command ended without finishing.
func report(w io.Writer, err error) {
	word := "ERROR"
	if stop, ok := errors.AsType[flow.Stop](err); ok {
		word = "STOPPED"
		if stop.Shown {
			_, _ = fmt.Fprintln(w, word)
			return
		}
	}
	_, _ = fmt.Fprintf(w, "%s: %v\n", word, err)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	out := screen.Links(os.Stdout)
	c := cli.CLI{Ask: ask.New(os.Stdin, out), Out: out, Docker: sandbox.Docker{Log: os.Stdout}}
	if err := c.Run(ctx, os.Args[1:]); err != nil {
		report(screen.Links(os.Stderr), err)
		stop()
		os.Exit(1)
	}
}
