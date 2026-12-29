// Package meter records, for each feature and each flow, what the measurement
// protocol needs: requests, cost, interventions, rework and saved versions.
// It never shows one flow against the other before the final verdict.
package meter

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/lbcosta/tuskfish/internal/agent"
	"github.com/lbcosta/tuskfish/internal/config"
	"github.com/lbcosta/tuskfish/internal/ledger"
	"github.com/lbcosta/tuskfish/internal/telemetry"
)

// The two flows under comparison.
const (
	Tuskfish = "tuskfish"
	Simple   = "simple"
)

// Phases of the protocol.
const (
	Pilot    = "pilot"
	App      = "app"
	Tiebreak = "tiebreak"
	Extra    = "extra"
)

// Store is the private data folder.
type Store struct {
	Dir string
	Log ledger.Ledger
	Now func() time.Time
	// Pick returns a uniform random number below n.
	Pick func(n int) (int, error)
	// Agents opens the meter's own sessions, and Join lets them reach a saved
	// version. Without Agents, the quota stays blank.
	Agents *agent.Runner
	Join   func(ctx context.Context, container string) error
}

func pick(n int) (int, error) {
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0, err
	}
	return int(v.Int64()), nil
}

func newStore(dir string) *Store {
	return &Store{Dir: dir, Log: ledger.Ledger{Path: filepath.Join(dir, "ledger.jsonl")}, Now: time.Now, Pick: pick}
}

func (s *Store) path(parts ...string) string {
	return filepath.Join(append([]string{s.Dir}, parts...)...)
}

type initData struct {
	PricesSHA string `json:"prices_sha256"`
}

func sha(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// Create makes the data folder and freezes the price table in it.
func Create(dir string) (*Store, error) {
	if err := private(dir); err != nil {
		return nil, err
	}
	s := newStore(dir)
	if _, err := os.Stat(s.Log.Path); !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("the folder %s already has measurements", dir)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(s.path("prices.json"), telemetry.DefaultPrices, 0o600); err != nil {
		return nil, err
	}
	_, err := s.Log.Append("init", "", "", initData{sha(telemetry.DefaultPrices)})
	return s, err
}

// private refuses a data folder inside a repository that has a remote on
// GitHub which is public, or whose visibility cannot be confirmed.
func private(dir string) error {
	at := dir
	for {
		if _, err := os.Stat(at); err == nil {
			break
		}
		at = filepath.Dir(at)
	}
	out, err := exec.Command("git", "-C", at, "remote", "get-url", "origin").Output()
	url := strings.TrimSpace(string(out))
	if err != nil || url == "" {
		return nil
	}
	vis, err := exec.Command("gh", "repo", "view", url, "--json", "visibility", "--jq", ".visibility").Output()
	if err != nil || strings.TrimSpace(string(vis)) != "PRIVATE" {
		return fmt.Errorf("the folder %s is in a repository that could not be confirmed as private (%s). The measurements must not be public", dir, url)
	}
	return nil
}

// Open loads an existing data folder and checks the chain and the prices.
func Open(dir string) (*Store, error) {
	s := newStore(dir)
	rs, err := s.Log.Read()
	if err != nil {
		return nil, fmt.Errorf("the record was changed: %w", err)
	}
	if len(rs) == 0 {
		return nil, fmt.Errorf("there are no measurements in %s. Run first: meter init", dir)
	}
	var d initData
	if err := rs[0].Decode(&d); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(s.path("prices.json"))
	if err != nil {
		return nil, err
	}
	if sha(b) != d.PricesSHA {
		return nil, errors.New("the price table changed after it was frozen")
	}
	return s, nil
}

func (s *Store) prices() (telemetry.Prices, error) {
	b, err := os.ReadFile(s.path("prices.json"))
	if err != nil {
		return telemetry.Prices{}, err
	}
	return telemetry.ParsePrices(b)
}

// events returns the telemetry of one version of a feature.
func (s *Store) events(feature, flow string) ([]telemetry.Event, error) {
	f, err := os.Open(s.path("telemetry.jsonl"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck // read only
	all, err := telemetry.ReadEvents(f)
	if err != nil {
		return nil, err
	}
	var out []telemetry.Event
	for _, e := range all {
		if e.Attrs["feature"] == feature && e.Attrs["flow"] == flow {
			out = append(out, e)
		}
	}
	return out, nil
}

// Request is the original request. It is written before any agent answers
// and never changes.
type Request struct {
	Want    string `json:"want"`
	Purpose string `json:"purpose"`
	Done    string `json:"done"`
	Avoid   string `json:"avoid"`
	Phase   string `json:"phase"`
	Small   bool   `json:"small,omitempty"` // text, style: measured apart
}

// Change is a request that came after the original one.
type Change struct {
	ID          string `json:"id"`
	Text        string `json:"text"`
	Contradicts string `json:"contradicts,omitempty"` // sentence of the original request
	When        string `json:"when"`
}

// Moments when a change can show up. The second version gets it at the same one.
const (
	DuringPlan = "plan"
	DuringPR   = "pr"
	AfterMerge = "after-merge"
)

// Correction is something the maintainer asked to fix after the PR opened.
type Correction struct {
	Text  string `json:"text"`
	Class string `json:"class"` // rework, new or unknown
}

// Usage sums the model calls of one version.
type Usage struct {
	USD           *float64 `json:"usd"` // nil: missing, never estimated
	Problem       string   `json:"problem,omitempty"`
	Calls         int      `json:"calls"`
	Interventions int      `json:"interventions"`
	Models        []string `json:"models"` // step, model and effort
}

// Finish closes one version of a feature.
type Finish struct {
	Commit    string   `json:"commit"`
	Delivered bool     `json:"delivered"`
	Reason    string   `json:"reason,omitempty"`
	Broken    bool     `json:"broken,omitempty"` // the app does not open
	Missing   []string `json:"missing"`          // what is missing to use it today; nil: "I don't know"
	Usage     Usage    `json:"usage"`
	Quota     *float64 `json:"quota,omitempty"` // weekly points in use at the end
}

type start struct {
	Commit string   `json:"commit"`
	Second bool     `json:"second"`
	Quota  *float64 `json:"quota,omitempty"` // weekly points in use at the start
}

type reading struct {
	On bool `json:"on"`
}

type order struct {
	TuskfishFirst string   `json:"tuskfish_first"`
	Features      []string `json:"features"`
}

// Version is one feature built with one flow.
type Version struct {
	Started     *time.Time
	Second      bool
	Quota       *float64
	Finished    *time.Time
	Finish      Finish
	Corrections []Correction
}

// Feature is everything recorded about one request.
type Feature struct {
	ID      string
	Request Request
	Changes []Change
	Reading *bool
	Flows   map[string]*Version
	Script  *scriptData
	Exam    *examData
	Dropped string // why the maintainer gave it up in both flows
}

type (
	firstData struct {
		Extra bool `json:"extra"`
	}
	acceptData struct {
		Yes bool `json:"yes"`
	}
	dropData struct {
		Why string `json:"why"`
	}
)

func (f *Feature) counted() bool {
	return !f.Request.Small && f.Request.Phase != Pilot && f.Dropped == ""
}

// State is the ledger replayed.
type State struct {
	Order    []string
	Features map[string]*Feature
	Drawn    map[string]order // by phase
	Models   map[string]config.Model
	Harder   bool
	Limit    *limitData
	First    *firstData
	Accept   *acceptData
	Totals   bool // the maintainer has seen the totals
	Judged   map[string]map[string][]Judgment
}

func (st *State) version(r ledger.Record) *Version {
	f := st.Features[r.Feature]
	if f.Flows[r.Flow] == nil {
		f.Flows[r.Flow] = &Version{}
	}
	return f.Flows[r.Flow]
}

type apply func(*State, ledger.Record) error

func into[T any](set func(*State, ledger.Record, T)) apply {
	return func(st *State, r ledger.Record) error {
		var v T
		if err := r.Decode(&v); err != nil {
			return err
		}
		set(st, r, v)
		return nil
	}
}

var replay = map[string]apply{
	"init": func(*State, ledger.Record) error { return nil },
	"request": into(func(st *State, r ledger.Record, v Request) {
		st.Order = append(st.Order, r.Feature)
		st.Features[r.Feature] = &Feature{ID: r.Feature, Request: v, Flows: map[string]*Version{}}
	}),
	"change": into(func(st *State, r ledger.Record, v Change) {
		st.Features[r.Feature].Changes = append(st.Features[r.Feature].Changes, v)
	}),
	"reading": into(func(st *State, r ledger.Record, v reading) { st.Features[r.Feature].Reading = &v.On }),
	"order":   into(func(st *State, r ledger.Record, v order) { st.Drawn[r.Feature] = v }),
	"start": into(func(st *State, r ledger.Record, v start) {
		at := r.At
		ver := st.version(r)
		ver.Started, ver.Second, ver.Quota = &at, v.Second, v.Quota
	}),
	"correction": into(func(st *State, r ledger.Record, v Correction) {
		ver := st.version(r)
		ver.Corrections = append(ver.Corrections, v)
	}),
	"finish": into(func(st *State, r ledger.Record, v Finish) {
		at := r.At
		ver := st.version(r)
		ver.Finished, ver.Finish = &at, v
	}),
	"package": func(*State, ledger.Record) error { return nil },
	"script":  into(func(st *State, r ledger.Record, v scriptData) { st.Features[r.Feature].Script = &v }),
	"exam":    into(func(st *State, r ledger.Record, v examData) { st.Features[r.Feature].Exam = &v }),
	"models":  into(func(st *State, _ ledger.Record, v map[string]config.Model) { st.Models = v }),
	"harder":  func(st *State, _ ledger.Record) error { st.Harder = true; return nil },
	"first":   into(func(st *State, _ ledger.Record, v firstData) { st.First = &v }),
	"accept":  into(func(st *State, _ ledger.Record, v acceptData) { st.Accept = &v }),
	"totals":  func(st *State, _ ledger.Record) error { st.Totals = true; return nil },
	"drop":    into(func(st *State, r ledger.Record, v dropData) { st.Features[r.Feature].Dropped = v.Why }),
	"judgment": into(func(st *State, r ledger.Record, v Judgment) {
		if st.Judged[r.Feature] == nil {
			st.Judged[r.Feature] = map[string][]Judgment{}
		}
		st.Judged[r.Feature][r.Flow] = append(st.Judged[r.Feature][r.Flow], v)
	}),
	"limit": into(func(st *State, _ ledger.Record, v limitData) { st.Limit = &v }),
}

// State replays the ledger.
func (s *Store) State() (*State, error) {
	rs, err := s.Log.Read()
	if err != nil {
		return nil, err
	}
	st := &State{Features: map[string]*Feature{}, Drawn: map[string]order{}, Judged: map[string]map[string][]Judgment{}}
	for _, r := range rs {
		do := replay[r.Kind]
		if do == nil {
			return nil, fmt.Errorf("record of an unknown type: %s", r.Kind)
		}
		if err := do(st, r); err != nil {
			return nil, err
		}
	}
	return st, nil
}

func (st *State) feature(id string) (*Feature, error) {
	if f := st.Features[id]; f != nil {
		return f, nil
	}
	return nil, fmt.Errorf("there is no request with number %s", id)
}

// writeJSON is for files the maintainer may want to read.
func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o600)
}
