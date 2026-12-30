package flow

import (
	"context"
	"errors"
	"io/fs"
	"strings"

	"github.com/lbcosta/tuskfish/internal/spec"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

const notesName = "technical-notes.md"

func (f *Flow) notesPath() string { return f.Feature.Folder() + "/" + notesName }

// technicalNotes reads what the maintainer said about how to build, which
// stays out of the spec.
func (f *Flow) technicalNotes() ([]spec.Note, error) {
	text, err := workspace.Read(f.Feature.Tree, f.notesPath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	notes, problems := spec.Notes(text)
	if len(problems) > 0 {
		return nil, f.stop("chat", "The technical notes did not pass the check:\n- %s", strings.Join(problems, "\n- "))
	}
	return notes, nil
}

// toAnswer lists the notes the plan must answer. Without the file, they are
// the ones that the earlier plan answered.
func (f *Flow) toAnswer() ([]spec.Note, error) {
	notes, err := f.technicalNotes()
	if err != nil || len(notes) > 0 || f.Feature.Plan == nil {
		return notes, err
	}
	for _, a := range f.Feature.Plan.Notes {
		notes = append(notes, spec.Note{ID: a.Note, Text: a.Text})
	}
	return notes, nil
}

// takeNotes commits the notes of the last interview. New notes ask for a new plan.
func (f *Flow) takeNotes(ctx context.Context) error {
	changed, err := f.changed(ctx, f.notesPath())
	if err != nil || !changed {
		return err
	}
	if _, err := f.technicalNotes(); err != nil {
		return err
	}
	if err := f.commit(ctx, "docs: keep the technical notes of feature "+f.Feature.ID+" for the plan", f.notesPath()); err != nil {
		return err
	}
	f.Feature.PlanSpec = ""
	return f.Feature.Save()
}

// dropNotes deletes the notes once the plan is decided. Its answers stay in plan.md.
func (f *Flow) dropNotes(ctx context.Context) error {
	_, err := workspace.Read(f.Feature.Tree, f.notesPath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	f.sayRefusedNotes()
	if err := workspace.Remove(f.Feature.Tree, f.notesPath()); err != nil {
		return err
	}
	return f.commit(ctx, "docs: remove the technical notes of feature "+f.Feature.ID+", answered in the plan", f.notesPath())
}

func (f *Flow) sayRefusedNotes() {
	if list := f.Feature.Plan.RefusedNotes(); len(list) > 0 {
		f.show("\nThe Planner did not follow %d of your technical notes:\n%s", len(list), bullets(list))
	}
}

// changed says whether a file differs from the last commit.
func (f *Flow) changed(ctx context.Context, name string) (bool, error) {
	status, err := f.Feature.Repo().Git(ctx, "status", "--porcelain", "--untracked-files=all", "--", name)
	return status != "", err
}
