package meter

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/lbcosta/tuskfish/internal/agent"
	"github.com/lbcosta/tuskfish/internal/config"
)

const (
	minPoints = 10  // points of the weekly quota before the conversion is worth anything
	maxShare  = 50. // the limit of the protocol: half of the weekly quota per feature
)

// weekly opens the smallest possible session and returns how much of the
// weekly quota is in use, in points from 0 to 100. nil means it was not told.
func (s *Store) weekly(ctx context.Context) (*float64, error) {
	if s.Agents == nil {
		return nil, nil
	}
	models, err := s.models()
	if err != nil {
		return nil, err
	}
	var last *agent.Quota
	r := *s.Agents
	r.Record = func(_ string, v any) error {
		if out, ok := v.(agent.Outcome); ok && out.Quota != nil {
			last = out.Quota
		}
		return nil
	}
	dir, err := os.MkdirTemp("", "tuskfish-meter-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	low := config.Model{Model: models["builder"].Model, Effort: "low"}
	_, _, err = agent.Ask[struct {
		OK bool `json:"ok"`
	}](ctx, &r, agent.Session{Prompt: "Answer that it is ok.", Step: "meter-quota", Dir: dir, ReadOnly: []string{"."}, Model: low, Minutes: 2, Turns: 5})
	if last == nil {
		return nil, err
	}
	points := last.SevenDays * 100
	return &points, nil
}

// Quota is weekly for callers that go on without it.
func (s *Store) Quota(ctx context.Context) *float64 {
	points, err := s.weekly(ctx)
	if err != nil {
		return nil
	}
	return points
}

// points is how much of the weekly quota one version spent. A week that ended
// in the middle leaves it blank.
func (v *Version) points() (float64, bool) {
	if v == nil || v.Quota == nil || v.Finish.Quota == nil || *v.Finish.Quota < *v.Quota {
		return 0, false
	}
	return *v.Finish.Quota - *v.Quota, true
}

type limitData struct {
	USD      float64  `json:"usd"`
	Points   float64  `json:"points"`
	Spent    float64  `json:"spent_usd"`
	Features []string `json:"features"`
}

// FreezeLimit converts half of the weekly quota into dollars of the price
// table. It adds up the last two pilot features and, while there are fewer
// than 10 points, the first counted ones.
func (s *Store) FreezeLimit() (float64, error) {
	st, err := s.State()
	if err != nil {
		return 0, err
	}
	if st.Limit != nil {
		return st.Limit.USD, nil
	}
	two, err := st.lastPilots()
	if err != nil {
		return 0, err
	}
	var d limitData
	for _, f := range two {
		d.add(f)
	}
	for _, id := range st.Order {
		if f := st.Features[id]; d.Points < minPoints && f.counted() {
			d.add(f)
		}
	}
	if d.Points < minPoints {
		return 0, fmt.Errorf("only %.0f quota points were measured, and the conversion needs %d. It goes on with the next features", d.Points, minPoints)
	}
	if d.Spent == 0 {
		return 0, errors.New("there is measured quota, but no cost")
	}
	d.USD = d.Spent / d.Points * maxShare
	_, err = s.Log.Append("limit", "", "", d)
	return d.USD, err
}

func (d *limitData) add(f *Feature) {
	for _, flow := range []string{Tuskfish, Simple} {
		v := f.Flows[flow]
		p, ok := v.points()
		if !ok || v.Finish.Usage.USD == nil {
			continue
		}
		d.Points += p
		d.Spent += *v.Finish.Usage.USD
		d.Features = append(d.Features, f.ID+"-"+flow)
	}
}
