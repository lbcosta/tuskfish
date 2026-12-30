// Package feature keeps each feature's folder, branch and state.
package feature

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/lbcosta/tuskfish/internal/gitx"
	"github.com/lbcosta/tuskfish/internal/ledger"
	"github.com/lbcosta/tuskfish/internal/plan"
)

// The levels of a note. templates/prompts/notes.md says what each one means. A
// gap is not a note: it blocks the work.
const (
	Recommended = "Recommended"
	Optional    = "Optional"
)

// Notes lists the notes with their levels, the recommended ones first.
func (r Review) Notes() []string {
	var out []string
	for _, n := range r.Recommended {
		out = append(out, Recommended+": "+n)
	}
	for _, n := range r.Optional {
		out = append(out, Optional+": "+n)
	}
	return out
}

// Review is a reviewer's answer about one version of a document.
type Review struct {
	Hash        string   `json:"hash"`
	Blockers    []string `json:"blockers,omitempty"`
	Recommended []string `json:"recommended,omitempty"`
	Optional    []string `json:"observations,omitempty"` // the name in features that already exist
	Skipped     bool     `json:"skipped,omitempty"`
	LeftAside   int      `json:"left_aside,omitempty"` // notes that the maintainer did not mark
	// What the reviewer says the document means.
	Changes     string `json:"changes,omitempty"`
	StaysOut    string `json:"stays_out,omitempty"`
	HardestCase string `json:"hardest_case,omitempty"`
	// Understanding is the same in one block, in reviews recorded before the
	// three parts.
	Understanding string `json:"understanding,omitempty"`
	// Stale means that the text changed after the reading and nobody reads it
	// again: what is open is the maintainer's to decide.
	Stale bool `json:"stale,omitempty"`
}

// Swap is a change of words that tuskfish made in the spec without the
// maintainer, and the file that answers for it.
type Swap struct {
	File   string `json:"file"`
	Old    string `json:"old"`
	New    string `json:"new"`
	Source string `json:"source"`
	Why    string `json:"why"`
}

// Question is what only the maintainer can answer in the next interview.
type Question struct {
	Point string `json:"point"`
	Text  string `json:"text"`
	About string `json:"about,omitempty"` // the gap or note of the review, when it is one
}

// Settled is a gap that the maintainer agreed is not one, and the proof.
type Settled struct {
	ID    string `json:"id"`
	Gap   string `json:"gap"`
	File  string `json:"file"`
	Quote string `json:"quote"`
}

// State is what tuskfish remembers about a feature. It lives outside the
// repository, where no agent can reach it.
type State struct {
	ID     string `json:"id"`
	Slug   string `json:"slug"`
	Branch string `json:"branch"`
	Tree   string `json:"tree"`
	Base   string `json:"base"`            // commit of main where the branch started
	Head   string `json:"head"`            // last commit made by tuskfish
	Meter  string `json:"meter,omitempty"` // number of the request in the meter

	// Kind is empty for a feature. Request is the sentence that the other kinds
	// of work start from, and Subject is what their pull request is titled.
	Kind    string `json:"kind,omitempty"`
	Request string `json:"request,omitempty"`
	Subject string `json:"subject,omitempty"`

	ChatUSD float64 `json:"chat_usd,omitempty"` // cost of the interview already recorded

	SpecRounds   int       `json:"spec_rounds"`
	SpecReview   *Review   `json:"spec_review,omitempty"`
	ApprovedSpec string    `json:"approved_spec,omitempty"` // hash
	Gaps         int       `json:"gaps,omitempty"`          // how many gaps the reader reported so far
	Settled      []Settled `json:"settled,omitempty"`

	SkipReview  bool       `json:"skip_review,omitempty"`  // the draw turned off the Spec Reviewer
	Swaps       []Swap     `json:"swaps,omitempty"`        // made without the maintainer, not approved yet
	Questions   []Question `json:"questions,omitempty"`    // they wait for the interview
	SettledHash string     `json:"settled_hash,omitempty"` // text that was already settled

	Plan         *plan.Plan    `json:"plan,omitempty"`
	PlanSpec     string        `json:"plan_spec,omitempty"` // hash of the spec it came from
	PlanFiles    []string      `json:"plan_files,omitempty"`
	ApprovedPlan string        `json:"approved_plan,omitempty"` // hash
	PlanFeedback string        `json:"plan_feedback,omitempty"` // why the maintainer refused the last one
	Tasks        []plan.Task   `json:"tasks,omitempty"`
	Lookups      []plan.Lookup `json:"lookups,omitempty"`  // research the Planner asked for
	NoSites      []string      `json:"no_sites,omitempty"` // sites the maintainer refused

	Red          string   `json:"red,omitempty"`           // commit of the current acceptance tests
	TestFeedback string   `json:"test_feedback,omitempty"` // why the tests must change
	Edited       []Edited `json:"edited,omitempty"`        // earlier tests that the tests agent changed

	Analysis       *Review `json:"analysis,omitempty"`
	AnalysisRounds int     `json:"analysis_rounds,omitempty"`
	AnalysisOK     bool    `json:"analysis_ok,omitempty"` // no blocker, or the maintainer accepted them

	Done     []string       `json:"done,omitempty"`     // tasks committed in this plan
	Built    []string       `json:"built,omitempty"`    // criteria that passed, in any plan of this feature
	Disputes map[string]int `json:"disputes,omitempty"` // tests refused by the Builder, per task

	WantPaths []string `json:"want_paths,omitempty"` // sensitive files that wait for the maintainer
	Paths     []string `json:"paths,omitempty"`      // sensitive files the maintainer allowed
	NoPaths   []string `json:"no_paths,omitempty"`   // sensitive files the maintainer refused
	Lines     int      `json:"lines,omitempty"`      // code lines the maintainer accepted above the limit

	Verified    string  `json:"verified,omitempty"` // commit that passed Verify
	Stages      []Stage `json:"stages,omitempty"`   // the last Verify, step by step
	VerifyLoops int     `json:"verify_loops,omitempty"`
	GapTests    int     `json:"gap_tests,omitempty"` // tests written for gaps, to number the files

	Declared []Declared `json:"declared,omitempty"` // what the agents found or left open

	Choices []Choice `json:"choices,omitempty"` // notes the maintainer decided about

	Shipped string `json:"shipped,omitempty"` // commit sent and sealed
	Stopped string `json:"stopped,omitempty"` // why the last run ended early
	PR      int    `json:"pr,omitempty"`
	Issue   int    `json:"issue,omitempty"`
	Cleaned bool   `json:"cleaned,omitempty"` // merged, and its folder and branches removed
}

// Kinds of what an agent declares.
const (
	ExistingDefect = "existing defect"
	LeftOpen       = "left open"
)

// Declared is something that an agent says outside its task: a defect that the
// code already had, or something that stays to be done.
type Declared struct {
	Kind string `json:"kind"`
	From string `json:"from"`           // the agent's name on the screen
	Task string `json:"task,omitempty"` // empty for what the plan declared
	Text string `json:"text"`
}

// Choice is one note that the maintainer turned into work or refused.
type Choice struct {
	From   string `json:"from"`
	Text   string `json:"text"`
	Picked bool   `json:"picked"`
}

// Kinds of work, besides a feature.
const (
	Small = "small"
	Fix   = "fix"
	Wide  = "wide"
)

// HasSpec says whether the work has a spec that the maintainer approves. For a
// small or a wide change, the sentence that they typed is the approval.
func (s State) HasSpec() bool { return s.Kind != Small && s.Kind != Wide }

// Stage is one step of Verify and what it found.
type Stage struct {
	Name    string   `json:"name"`
	Result  string   `json:"result"`
	Why     string   `json:"why,omitempty"`   // for a stage that did not run
	Notes   []string `json:"notes,omitempty"` // for the maintainer; they did not stop the feature
	Seconds int      `json:"seconds"`
}

// Results of a stage.
const (
	Passed  = "passed"
	Failed  = "failed"
	Skipped = "did not run"
)

// Edited is an earlier test that the tests agent changed. It may fail until
// the feature is ready, and the pull request lists it.
type Edited struct {
	Where string `json:"where"` // file and declaration
	Dir   string `json:"dir"`
	Test  string `json:"test,omitempty"`
}

// Name is the feature's folder in specs/, such as 001-edit-expense.
func (s State) Name() string { return s.ID + "-" + s.Slug }

// Folder is where the feature's documents live, relative to the project.
func (s State) Folder() string { return "specs/" + s.Name() }

// Spec is the path of spec.md, relative to the project.
func (s State) Spec() string { return s.Folder() + "/spec.md" }

// Task returns a task by its ID.
func (s State) Task(id string) (plan.Task, bool) {
	for _, t := range s.Tasks {
		if t.ID == id {
			return t, true
		}
	}
	return plan.Task{}, false
}

// Feature is an open feature.
type Feature struct {
	State
	Dir string // state folder
}

// Repo is the feature's own working tree.
func (f *Feature) Repo() gitx.Repo { return gitx.Repo{Dir: f.Tree} }

// Ledger holds the measurements of each step.
func (f *Feature) Ledger() ledger.Ledger {
	return ledger.Ledger{Path: filepath.Join(f.Dir, "ledger.jsonl")}
}

// Record adds one line to the feature's ledger.
func (f *Feature) Record(kind string, data any) error {
	_, err := f.Ledger().Append(kind, f.ID, "tuskfish", data)
	return err
}

// Reload reads the state again, to keep what another command saved meanwhile.
func (f *Feature) Reload() error {
	b, err := os.ReadFile(filepath.Join(f.Dir, "state.json"))
	if err != nil {
		return err
	}
	var s State
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("state of feature %s: %w", f.ID, err)
	}
	f.State = s
	return nil
}

// Save writes the state. The rename makes a crash leave the old state, never half of the new.
func (f *Feature) Save() error {
	b, err := json.MarshalIndent(f.State, "", " ")
	if err != nil {
		return err
	}
	path := filepath.Join(f.Dir, "state.json")
	if err := os.WriteFile(path+".new", b, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

// Store holds the features of one project.
type Store struct {
	Repo gitx.Repo // main working tree
	Dir  string    // state of this project
}

var (
	slugForm = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+){0,5}$`)
	numbered = regexp.MustCompile(`^(\d{3})-`)
)

// NewStore returns the store of a project under the state folder.
func NewStore(repo gitx.Repo, owner, name, state string) (Store, error) {
	dir := filepath.Join(state, owner+"-"+name)
	return Store{Repo: repo, Dir: dir}, os.MkdirAll(dir, 0o700)
}

// Lock makes sure that only one command works on this project's features.
func (s Store) Lock() (release func(), err error) {
	f, err := os.OpenFile(filepath.Join(s.Dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, errors.New("tuskfish is already working on this project. Wait until it finishes")
	}
	return func() { _ = f.Close() }, nil
}

// Create starts a feature from the current main of GitHub, in a folder beside
// the project, so the maintainer's own folder is never touched.
func (s Store) Create(ctx context.Context, slug string) (*Feature, error) {
	if !slugForm.MatchString(slug) {
		return nil, errors.New("the short name uses lowercase letters without accents, numbers and hyphens, with up to six words: edit-expense")
	}
	if _, err := s.Repo.Git(ctx, "fetch", "--quiet", "origin", "main"); err != nil {
		return nil, fmt.Errorf("could not fetch main: %w", err)
	}
	base, err := s.Repo.Git(ctx, "rev-parse", "FETCH_HEAD")
	if err != nil {
		return nil, err
	}
	n, err := s.next(ctx, base)
	if err != nil {
		return nil, err
	}
	f := &Feature{State: State{ID: fmt.Sprintf("%03d", n), Slug: slug, Base: base, Head: base}}
	f.Branch = "feature/" + f.Name()
	f.Tree = filepath.Join(s.Repo.Dir+"-features", f.Name())
	f.Dir = filepath.Join(s.Dir, f.ID)
	if err := os.Mkdir(f.Dir, 0o700); err != nil {
		return nil, err
	}
	if _, err := s.Repo.Git(ctx, "worktree", "add", "--quiet", "-b", f.Branch, f.Tree, base); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(f.Tree, f.Folder()), 0o750); err != nil {
		return nil, err
	}
	return f, f.Save()
}

// next is one more than the highest number in main or in any open feature.
func (s Store) next(ctx context.Context, base string) (int, error) {
	inMain, err := s.Repo.Git(ctx, "ls-tree", "--name-only", base, "specs/")
	if err != nil {
		return 0, err
	}
	highest := 0
	for f := range strings.SplitSeq(inMain, "\n") {
		if m := numbered.FindStringSubmatch(filepath.Base(f)); m != nil {
			highest = max(highest, atoi(m[1]))
		}
	}
	open, err := os.ReadDir(s.Dir)
	for _, e := range open {
		highest = max(highest, atoi(e.Name()))
	}
	return highest + 1, err
}

func atoi(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

// All reads every feature of the project, in the order of their numbers.
func (s Store) All() ([]*Feature, error) {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil, err
	}
	var all []*Feature
	for _, e := range entries {
		if _, err := os.Stat(filepath.Join(s.Dir, e.Name(), "state.json")); err != nil || atoi(e.Name()) == 0 {
			continue
		}
		f, err := s.Open(e.Name())
		if err != nil {
			return nil, err
		}
		all = append(all, f)
	}
	return all, nil
}

// Open reads a feature by its number. 1, 01 and 001 are the same.
func (s Store) Open(id string) (*Feature, error) {
	f := &Feature{Dir: filepath.Join(s.Dir, fmt.Sprintf("%03d", atoi(id)))}
	b, err := os.ReadFile(filepath.Join(f.Dir, "state.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("feature %s not found. To start one: tuskfish chat", id)
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &f.State); err != nil {
		return nil, fmt.Errorf("the state of feature %s is damaged: %w", id, err)
	}
	return f, nil
}
