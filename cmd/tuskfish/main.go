// Command tuskfish leads a feature from the request to the pull request.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/lbcosta/tuskfish/internal/ask"
	"github.com/lbcosta/tuskfish/internal/cli"
	"github.com/lbcosta/tuskfish/internal/flow"
	"github.com/lbcosta/tuskfish/internal/sandbox"
	"github.com/lbcosta/tuskfish/internal/screen"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	out := screen.Links(os.Stdout)
	c := cli.CLI{Ask: ask.New(os.Stdin, out), Out: out, Docker: sandbox.Docker{Log: os.Stdout}}
	if err := c.Run(ctx, os.Args[1:]); err != nil {
		word := "ERROR"
		if _, ok := errors.AsType[flow.Stop](err); ok {
			word = "STOPPED"
		}
		_, _ = fmt.Fprintf(screen.Links(os.Stderr), "%s: %v\n", word, err)
		stop()
		os.Exit(1)
	}
}
