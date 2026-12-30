// Command images publishes the images of the checks, for the CI of the projects
// to download them. The release workflow runs it.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/lbcosta/tuskfish/internal/sandbox"
)

func main() {
	d := sandbox.Docker{Log: os.Stderr}
	for _, name := range []string{sandbox.Checks, sandbox.Semgrep} {
		line, err := d.Publish(context.Background(), name)
		if err != nil {
			fmt.Fprintln(os.Stderr, "ERROR:", err)
			os.Exit(1)
		}
		fmt.Println(line)
	}
}
