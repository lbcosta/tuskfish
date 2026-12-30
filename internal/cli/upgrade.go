package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/scaffold"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

func (c *CLI) upgrade(ctx context.Context, _ []string) error {
	repo, err := gitx.Open(ctx, ".")
	if err != nil {
		return err
	}
	return c.upgradeTo(ctx, repo, pinned())
}

// upgradeTo brings the files of tuskfish in the project to those of one
// version. It commits nothing, so the maintainer reads the difference.
func (c *CLI) upgradeTo(ctx context.Context, repo gitx.Repo, version string) error {
	owner, err := upgradable(ctx, repo, version)
	if err != nil {
		return err
	}
	v := scaffold.Values{Maintainer: owner, Version: version}
	if v.SHA256, err = c.checksum(ctx, version); err != nil {
		return err
	}
	changes, err := upgradeFiles(repo.Dir, v)
	for _, line := range changes {
		c.say("%s\n", line)
	}
	if err != nil {
		return err
	}
	if len(changes) == 0 {
		c.say("This project is already up to date.\n")
		return nil
	}
	c.say("\nNothing was committed. Left for you:\n1. Read the changes: git diff\n2. If you had changed one of the replaced files, put your part back\n3. Send them to main in a pull request made with your own account: the agents' account cannot change the CI\n")
	return nil
}

// upgradable refuses before anything is touched, and returns the owner of the
// project.
func upgradable(ctx context.Context, repo gitx.Repo, version string) (string, error) {
	if version == config.Unchosen {
		return "", errors.New("this tuskfish was built from changes that are not in any commit, so the CI of the project could not install it")
	}
	status, err := repo.Git(ctx, "status", "--porcelain")
	if err != nil {
		return "", err
	}
	if status != "" {
		return "", errors.New("there are changes that are not committed. Commit them first, so that you can see what the upgrade does")
	}
	owner, _, err := repo.GitHub(ctx)
	return owner, err
}

// upgradeFiles returns one line for each change, including those made before a
// failure.
func upgradeFiles(root string, v scaffold.Values) ([]string, error) {
	var lines []string
	add := func(word string, what []string) {
		for _, w := range what {
			lines = append(lines, word+w)
		}
	}
	changes, err := upgradeSettings(root)
	add("upgraded  ", changes)
	if err != nil {
		return lines, err
	}
	renamed, err := renameAgents(root)
	add("upgraded  ", renamed)
	if err != nil {
		return lines, err
	}
	replaced, err := scaffold.Replace(root, v)
	add("replaced  ", replaced)
	if err != nil {
		return lines, err
	}
	created, _, err := scaffold.Write(root, scaffold.Project, v)
	add("created   ", created)
	return lines, err
}

func upgradeSettings(root string) ([]string, error) {
	old, err := workspace.Read(root, config.File)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New(config.File + " is missing. Run: tuskfish init")
	}
	if err != nil {
		return nil, err
	}
	text, changes := config.Upgrade(old)
	if len(changes) == 0 {
		return nil, nil
	}
	return changes, workspace.Write(root, config.File, text)
}

func renameAgents(root string) ([]string, error) {
	var lines []string
	for _, r := range config.Renamed {
		old, now := ".agents/agents/"+r.Old+".md", ".agents/agents/"+r.New+".md"
		err := os.Rename(filepath.Join(root, old), filepath.Join(root, now))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return lines, err
		}
		lines = append(lines, old+" is now "+now)
	}
	return lines, nil
}
