package flow

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strings"

	"github.com/lbcosta/tuskfish/internal/plan"
	"github.com/lbcosta/tuskfish/internal/sites"
	"github.com/lbcosta/tuskfish/internal/workspace"
)

func (f *Flow) sitesList() (text string, allowed []string, err error) {
	text, err = workspace.Read(f.Feature.Tree, sites.File)
	if errors.Is(err, fs.ErrNotExist) {
		return "# Sites that agents may read\n", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	allowed, err = sites.Parse(text)
	return text, allowed, err
}

// undecided lists the sites of the pending research that the maintainer has
// neither allowed nor refused.
func (f *Flow) undecided() ([]plan.Site, error) {
	_, allowed, err := f.sitesList()
	var out []plan.Site
	for _, l := range f.Feature.Lookups {
		for _, s := range l.Sites {
			known := slices.Contains(allowed, s.Host) || slices.Contains(f.Feature.NoSites, s.Host) ||
				slices.ContainsFunc(out, func(o plan.Site) bool { return o.Host == s.Host })
			if !known {
				out = append(out, s)
			}
		}
	}
	return out, err
}

// waitSites stops while the Planner needs a site that is not in the list.
func (f *Flow) waitSites() error {
	open, err := f.undecided()
	if err != nil || len(open) == 0 {
		return err
	}
	return f.stop("approve", "The Planner needs to research before planning, on sites that are not in %s:\n%s", sites.File, bullets(f.questions()))
}

func (f *Flow) questions() []string {
	var out []string
	for _, l := range f.Feature.Lookups {
		var hosts []string
		for _, s := range l.Sites {
			hosts = append(hosts, s.Host)
		}
		out = append(out, l.Question+" ("+strings.Join(hosts, ", ")+")")
	}
	return out
}

// approveSites asks about each site and adds the accepted ones to the list,
// which arrives in main with the feature's pull request.
func (f *Flow) approveSites(ctx context.Context, open []plan.Site) error {
	text, _, err := f.sitesList()
	if err != nil {
		return err
	}
	f.show("The Planner wants to research for feature %s:\n%s", f.Feature.ID, bullets(f.questions()))
	f.show("\nA site you allow goes to %s and is not asked again.\n", sites.File)
	var yes, no []string
	for _, s := range open {
		f.show("%s: %s", s.Host, oneLine(s.Why))
		ok, err := f.Ask.Sure("Allow https://" + s.Host + "?")
		if err != nil {
			return err
		}
		if ok {
			yes, text = append(yes, s.Host), sites.Add(text, s.Host, s.Why)
		} else {
			no = append(no, s.Host)
		}
	}
	if len(yes) > 0 {
		if err := workspace.Write(f.Feature.Tree, sites.File, text); err != nil {
			return err
		}
		if err := f.commit(ctx, "docs: allow "+strings.Join(yes, ", ")+" for research", sites.File); err != nil {
			return err
		}
	}
	f.Feature.NoSites = append(f.Feature.NoSites, no...)
	if err := f.Feature.Record("approval", map[string]any{"what": "sites", "allowed": yes, "refused": no}); err != nil {
		return err
	}
	return f.Feature.Save()
}

// researchRequest tells the Planner which sites it can open.
func (f *Flow) researchRequest(allowed []string) string {
	text := "\n\nSites you can open: " + orNone(allowed) + "."
	if len(f.Feature.NoSites) > 0 {
		text += "\nSites the maintainer refused: " + orNone(f.Feature.NoSites) + "."
	}
	if len(f.Feature.Lookups) > 0 {
		text += "\nYou asked for this research, and the maintainer chose the sites above. Do it now and write the plan:\n" + bullets(f.questions())
	}
	return text
}

func orNone(list []string) string {
	if len(list) == 0 {
		return "none"
	}
	return strings.Join(list, ", ")
}
