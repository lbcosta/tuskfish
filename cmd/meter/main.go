// Command meter records errors and cost per feature, with and without tuskfish.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/lbcosta/tuskfish/internal/ask"
	"github.com/lbcosta/tuskfish/internal/meter"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir, err := meter.DefaultDir()
	if err == nil {
		cli := meter.CLI{Dir: dir, Ask: ask.New(os.Stdin, os.Stdout), Out: os.Stdout}
		err = cli.Run(ctx, os.Args[1:])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ERROR:", err)
		stop()
		os.Exit(1)
	}
}
