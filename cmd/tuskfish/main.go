// Command tuskfish leads a feature from the request to the pull request.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/lbcosta/tuskfish/internal/ask"
	"github.com/lbcosta/tuskfish/internal/cli"
	"github.com/lbcosta/tuskfish/internal/sandbox"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	c := cli.CLI{Ask: ask.New(os.Stdin, os.Stdout), Out: os.Stdout, Docker: sandbox.Docker{Log: os.Stdout}}
	if err := c.Run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "ERRO:", err)
		stop()
		os.Exit(1)
	}
}
