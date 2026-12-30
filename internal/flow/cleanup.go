package flow

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/lbcosta/tuskfish/internal/github"
)

// Cleanup removes what a feature leaves behind once its pull request is
// merged: the folder, the branches and the notice issue. It never removes what
// would be lost, and never the state folder, which holds the records. It says
// what it did or why not. What a failure leaves is done on the next try, since
// every step looks at what is still there.
func (f *Flow) Cleanup(ctx context.Context) error {
	if f.Feature.PR == 0 || f.Feature.Cleaned {
		return nil
	}
	p, err := f.GitHub.Pull(ctx, f.Feature.PR)
	if err != nil || !p.Merged {
		return err
	}
	why, err := f.kept(ctx, p)
	if err == nil && why != "" {
		f.show("Feature %s was merged, but its folder stays: %s", f.Feature.ID, why)
		return nil
	}
	var moved bool
	if err == nil {
		moved, err = f.remove(ctx)
	}
	f.tidied(moved, err)
	return err
}

// tidied says how the removal of a merged feature went.
func (f *Flow) tidied(moved bool, err error) {
	id := f.Feature.ID
	switch {
	case err != nil:
		f.show("Feature %s was merged, but the cleanup did not finish: %s. It is tried again on the next tuskfish status %s.", id, err, id)
	case moved:
		f.show("Feature %s was merged. Removed its folder, its local branch and its notice issue. Its branch on GitHub stays: it has a commit that tuskfish did not send. The records stay in %s.", id, f.Feature.Dir)
	default:
		f.show("Feature %s was merged. Removed its folder, its branches and its notice issue. The records stay in %s.", id, f.Feature.Dir)
	}
}

// kept says why the folder and the branch of a merged feature must stay. It is
// empty when nothing in them would be lost.
func (f *Flow) kept(ctx context.Context, p github.Pull) (string, error) {
	why, err := f.inFolder(ctx)
	if err != nil || why != "" {
		return why, err
	}
	branch, err := f.localBranch(ctx)
	switch {
	case err != nil:
		return "", err
	case branch != "" && branch != f.Feature.Shipped:
		return foreignCommit, nil
	case f.Feature.Shipped == "" || f.Feature.Shipped != p.Head.SHA:
		return "the pull request has a commit that is not here", nil
	}
	return f.unmeasured()
}

const foreignCommit = "its branch has a commit that is not in the pull request"

// inFolder looks for what only the feature's folder has.
func (f *Flow) inFolder(ctx context.Context) (string, error) {
	there, err := exists(f.Feature.Tree)
	if err != nil || !there {
		return "", err
	}
	changed, err := f.Feature.Repo().Git(ctx, "status", "--porcelain", "--untracked-files=all")
	if err != nil || changed != "" {
		return "it has changes that are not committed", err
	}
	head, err := f.Feature.Repo().Git(ctx, "rev-parse", "HEAD")
	if err != nil || head != f.Feature.Shipped {
		return foreignCommit, err
	}
	return "", nil
}

// unmeasured keeps a measured feature until the meter has its code, which it
// reads from the folder.
func (f *Flow) unmeasured() (string, error) {
	if f.Feature.Meter == "" {
		return "", nil
	}
	there, err := exists(filepath.Join(f.MeterDir, "records", f.Feature.Meter+"-tuskfish", "feature.bundle"))
	if err != nil || there {
		return "", err
	}
	return "the meter did not keep its records yet. Run: meter finish " + f.Feature.Meter + " tuskfish -repo " + f.Main.Dir, nil
}

func exists(path string) (bool, error) {
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// localBranch is the commit of the feature's branch, empty when it is gone.
func (f *Flow) localBranch(ctx context.Context) (string, error) {
	return f.Main.Git(ctx, "for-each-ref", "--format=%(objectname)", "refs/heads/"+f.Feature.Branch)
}

// remove takes everything away. moved says that the branch on GitHub has
// another commit, and stayed.
func (f *Flow) remove(ctx context.Context) (moved bool, err error) {
	if err := f.removeLocal(ctx); err != nil {
		return false, err
	}
	sha, err := f.GitHub.Branch(ctx, f.Feature.Branch)
	if err == nil && sha == f.Feature.Shipped {
		err = f.GitHub.DeleteBranch(ctx, f.Feature.Branch)
	}
	if err == nil {
		err = f.farewell(ctx)
	}
	if err != nil {
		return false, err
	}
	f.Feature.Cleaned = true
	return sha != "" && sha != f.Feature.Shipped, f.Feature.Save()
}

// removeLocal never forces git: a folder with work in it is refused.
func (f *Flow) removeLocal(ctx context.Context) error {
	there, err := exists(f.Feature.Tree)
	if err != nil {
		return err
	}
	// For a folder that is already gone, git only forgets it, or has nothing to do.
	if _, err := f.Main.Git(ctx, "worktree", "remove", f.Feature.Tree); err != nil && there {
		return err
	}
	branch, err := f.localBranch(ctx)
	if err != nil || branch == "" {
		return err
	}
	_, err = f.Main.Git(ctx, "branch", "-D", f.Feature.Branch)
	return err
}

// farewell closes the notice issue. Closing first means that a try that fails
// in the middle does not leave the comment twice.
func (f *Flow) farewell(ctx context.Context) error {
	if f.Feature.Issue == 0 {
		return nil
	}
	if err := f.GitHub.CloseIssue(ctx, f.Feature.Issue); err != nil {
		return err
	}
	return f.GitHub.Comment(ctx, f.Feature.Issue, "Feature "+f.Feature.ID+" was merged. tuskfish removed what it left behind and closed this issue.")
}
