// Package github talks to GitHub with the agents' own account. That account is
// not the maintainer's, so the maintainer can approve what it opens.
package github

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/lbcosta/tuskfish/internal/gitx"
)

// Client works on one repository.
type Client struct {
	Token, Owner, Name string
	API                string // address of the API; empty means GitHub's
	Remote             string // address for pushes; empty means GitHub's
}

// Error is a refusal from GitHub.
type Error struct {
	Code    int
	Message string
}

func (e Error) Error() string { return fmt.Sprintf("GitHub refused (%d): %s", e.Code, e.Message) }

func (c Client) call(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	base := c.API
	if base == "" {
		base = "https://api.github.com"
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	client := http.Client{Timeout: 30 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("could not reach GitHub: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		var m struct{ Message string }
		_ = json.Unmarshal(b, &m) // without a message, the code is what we have
		return Error{res.StatusCode, m.Message}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

func (c Client) repo(path string) string { return "/repos/" + c.Owner + "/" + c.Name + path }

// Account returns the login of the token's owner.
func (c Client) Account(ctx context.Context) (string, error) {
	var u struct{ Login string }
	err := c.call(ctx, http.MethodGet, "/user", nil, &u)
	return u.Login, err
}

// CanPush says whether the account may write to the repository.
func (c Client) CanPush(ctx context.Context) (bool, error) {
	var r struct{ Permissions struct{ Push bool } }
	err := c.call(ctx, http.MethodGet, c.repo(""), nil, &r)
	return r.Permissions.Push, err
}

// Agent checks that the key belongs to an account that can write to the
// repository and is not the maintainer's: GitHub does not let who opens a pull
// request approve it.
func (c Client) Agent(ctx context.Context, maintainer string) (string, error) {
	account, err := c.Account(ctx)
	if err != nil {
		return "", err
	}
	if strings.EqualFold(account, maintainer) {
		return account, fmt.Errorf("the GitHub token belongs to your account, %s. Use the agents' account", account)
	}
	push, err := c.CanPush(ctx)
	if err != nil {
		return account, err
	}
	if !push {
		return account, fmt.Errorf("the account %s cannot write to %s/%s. Invite it as a collaborator and accept the invitation", account, c.Owner, c.Name)
	}
	return account, nil
}

// Push sends a branch. The token goes through the environment, where other
// users of the computer cannot see it.
func (c Client) Push(ctx context.Context, repo gitx.Repo, branch string) error {
	remote := c.Remote
	if remote == "" {
		remote = "https://github.com/" + c.Owner + "/" + c.Name + ".git"
	}
	login := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + c.Token))
	auth := repo.WithEnv("GIT_CONFIG_COUNT=2",
		"GIT_CONFIG_KEY_0=http.https://github.com/.extraheader", "GIT_CONFIG_VALUE_0=Authorization: Basic "+login,
		// Without the maintainer's saved password, a refused token is an error and not a push in their name.
		"GIT_CONFIG_KEY_1=credential.helper", "GIT_CONFIG_VALUE_1=")
	if _, err := auth.Git(ctx, "push", "--quiet", remote, "HEAD:refs/heads/"+branch); err != nil {
		return fmt.Errorf("could not push the branch %s: %w", branch, err)
	}
	return nil
}

// Pull is an open or closed pull request.
type Pull struct {
	Number int    `json:"number"`
	URL    string `json:"html_url"`
	State  string `json:"state"`
	Merged bool   `json:"merged"`
	Head   struct {
		SHA string `json:"sha"`
	} `json:"head"`
}

// Branch returns the commit of a branch, empty when there is no such branch.
func (c Client) Branch(ctx context.Context, name string) (string, error) {
	var ref struct{ Object struct{ SHA string } }
	err := c.call(ctx, http.MethodGet, c.repo("/git/ref/heads/"+name), nil, &ref)
	var refusal Error
	if errors.As(err, &refusal) && refusal.Code == http.StatusNotFound {
		return "", nil
	}
	return ref.Object.SHA, err
}

// DeleteBranch removes a branch. One that is already gone is not an error.
func (c Client) DeleteBranch(ctx context.Context, name string) error {
	err := c.call(ctx, http.MethodDelete, c.repo("/git/refs/heads/"+name), nil, nil)
	var refusal Error
	if errors.As(err, &refusal) && (refusal.Code == http.StatusNotFound || refusal.Message == "Reference does not exist") {
		return nil
	}
	return err
}

// CloseIssue closes an issue.
func (c Client) CloseIssue(ctx context.Context, number int) error {
	return c.call(ctx, http.MethodPatch, c.repo(fmt.Sprintf("/issues/%d", number)), map[string]string{"state": "closed"}, nil)
}

// PutPull creates the branch's pull request, or updates the one it has.
func (c Client) PutPull(ctx context.Context, branch, title, body string) (Pull, error) {
	var open []Pull
	if err := c.call(ctx, http.MethodGet, c.repo("/pulls?state=open&head="+url.QueryEscape(c.Owner+":"+branch)), nil, &open); err != nil {
		return Pull{}, err
	}
	var p Pull
	if len(open) > 0 {
		err := c.call(ctx, http.MethodPatch, c.repo(fmt.Sprintf("/pulls/%d", open[0].Number)), map[string]string{"title": title, "body": body}, &p)
		return p, err
	}
	err := c.call(ctx, http.MethodPost, c.repo("/pulls"), map[string]string{"title": title, "body": body, "head": branch, "base": "main"}, &p)
	return p, err
}

// Pull reads a pull request.
func (c Client) Pull(ctx context.Context, number int) (Pull, error) {
	var p Pull
	err := c.call(ctx, http.MethodGet, c.repo(fmt.Sprintf("/pulls/%d", number)), nil, &p)
	return p, err
}

// Required lists the checks that main demands before a merge. Without
// protection, the list is empty.
func (c Client) Required(ctx context.Context) ([]string, error) {
	var b struct {
		Protection struct {
			Enabled bool
			Checks  struct{ Contexts []string } `json:"required_status_checks"`
		}
	}
	err := c.call(ctx, http.MethodGet, c.repo("/branches/main"), nil, &b)
	if !b.Protection.Enabled {
		return nil, err
	}
	return b.Protection.Checks.Contexts, err
}

// Approvals says how many approvals main demands before a merge. It comes from
// GraphQL because the other API shows it only to administrators.
func (c Client) Approvals(ctx context.Context) (int, error) {
	in := map[string]any{
		"query":     `query($owner: String!, $name: String!) { repository(owner: $owner, name: $name) { ref(qualifiedName: "refs/heads/main") { refUpdateRule { requiredApprovingReviewCount } } } }`,
		"variables": map[string]string{"owner": c.Owner, "name": c.Name},
	}
	var out struct {
		Data struct {
			Repository struct {
				Ref struct {
					RefUpdateRule struct{ RequiredApprovingReviewCount int }
				}
			}
		}
		Errors []struct{ Message string }
	}
	if err := c.call(ctx, http.MethodPost, "/graphql", in, &out); err != nil {
		return 0, err
	}
	if len(out.Errors) > 0 {
		return 0, fmt.Errorf("GitHub did not say how main is protected: %s", out.Errors[0].Message)
	}
	return out.Data.Repository.Ref.RefUpdateRule.RequiredApprovingReviewCount, nil
}

// Seal is the name of the status that proves that Verify ran.
const Seal = "tuskfish/verify"

// PutSeal marks a commit as verified. main requires it for the merge.
func (c Client) PutSeal(ctx context.Context, commit, text string) error {
	if r := []rune(text); len(r) > 140 { // GitHub's limit
		text = string(r[:139]) + "…"
	}
	return c.call(ctx, http.MethodPost, c.repo("/statuses/"+commit), map[string]string{"state": "success", "context": Seal, "description": text}, nil)
}

// OpenIssue creates the issue where the maintainer gets the notices.
func (c Client) OpenIssue(ctx context.Context, title, body string) (int, error) {
	var i struct{ Number int }
	err := c.call(ctx, http.MethodPost, c.repo("/issues"), map[string]string{"title": title, "body": body}, &i)
	return i.Number, err
}

// Comment adds a comment to an issue or pull request.
func (c Client) Comment(ctx context.Context, number int, body string) error {
	return c.call(ctx, http.MethodPost, c.repo(fmt.Sprintf("/issues/%d/comments", number)), map[string]string{"body": body}, nil)
}

// CI is the state of the checks of a commit.
type CI int

// States of the CI. NotStarted is a job that GitHub refused to run, which says
// nothing about the code.
const (
	Pending CI = iota
	Green
	Red
	NotStarted
)

// CI reads the job that the project's workflow runs.
func (c Client) CI(ctx context.Context, commit, job string) (CI, string, error) {
	var r struct {
		Runs []struct {
			ID                       int64
			Name, Status, Conclusion string
			URL                      string `json:"html_url"`
			Output                   struct {
				Annotations int `json:"annotations_count"`
			}
		} `json:"check_runs"`
	}
	if err := c.call(ctx, http.MethodGet, c.repo("/commits/"+commit+"/check-runs?per_page=100"), nil, &r); err != nil {
		return Pending, "", err
	}
	for _, run := range r.Runs {
		if run.Name != job || run.Status != "completed" {
			continue
		}
		if run.Conclusion == "success" {
			return Green, run.URL, nil
		}
		refused, err := c.refused(ctx, run.ID)
		if refused {
			return NotStarted, run.URL, err
		}
		return Red, run.URL, err
	}
	return Pending, "", nil
}

// refused recognizes a job that never started, such as one without CI minutes.
func (c Client) refused(ctx context.Context, run int64) (bool, error) {
	var notes []struct{ Message string }
	if err := c.call(ctx, http.MethodGet, c.repo(fmt.Sprintf("/check-runs/%d/annotations", run)), nil, &notes); err != nil {
		var e Error
		if errors.As(err, &e) {
			return false, nil // no annotation to read: it is an ordinary failure
		}
		return false, err
	}
	for _, n := range notes {
		if strings.Contains(n.Message, "job was not started") {
			return true, nil
		}
	}
	return false, nil
}
