// Command gen writes the sample project of the measurement. Temporary.
package main

import (
	"io/fs"
	"log"
	"os"
	"strings"

	"github.com/lbcosta/tuskfish/internal/scaffold"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

func main() {
	out := os.Args[1]
	files := os.DirFS("internal/e2e/sample/app")
	err := fs.WalkDir(files, ".", func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := fs.ReadFile(files, p)
		if err != nil {
			return err
		}
		return workspace.Write(out, strings.TrimSuffix(p, ".txt"), string(b))
	})
	if err != nil {
		log.Fatal(err)
	}
	if _, _, err := scaffold.Write(out, scaffold.Project, scaffold.Values{Maintainer: "someone", Version: "v0"}); err != nil {
		log.Fatal(err)
	}
}
