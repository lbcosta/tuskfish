package flow

import (
	"context"

	"github.com/lbcosta/tuskfish/internal/workspace"
)

// modules downloads the packages the project uses and adds the ones that the
// approved plan brings. No agent edits go.mod.
func (f *Flow) modules(ctx context.Context) error {
	repo := f.Feature.Repo()
	gomod, err := repo.Show(ctx, "HEAD", "go.mod")
	if err != nil {
		return err
	}
	if gomod == "" {
		return f.stop("run", "The project has no go.mod. This version of tuskfish only builds Go projects.")
	}
	gosum, err := repo.Show(ctx, "HEAD", "go.sum")
	if err != nil {
		return err
	}
	var add []string
	for _, p := range f.Feature.Plan.Packages {
		add = append(add, p.Path+"@"+p.Version)
	}
	newMod, newSum, err := f.Checks.Download(ctx, gomod, gosum, add...)
	if err != nil || (newMod == gomod && newSum == gosum) {
		return err
	}
	if err := workspace.Write(f.Feature.Tree, "go.mod", newMod); err != nil {
		return err
	}
	if err := workspace.Write(f.Feature.Tree, "go.sum", newSum); err != nil {
		return err
	}
	return f.commit(ctx, "chore: add the packages of feature "+f.Feature.ID, "go.mod", "go.sum")
}
