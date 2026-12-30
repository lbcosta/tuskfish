package flow

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lbcosta/tuskfish/internal/feature"
	"github.com/lbcosta/tuskfish/internal/github"
)

func TestStatusSaysHowThePullRequestEnded(t *testing.T) {
	for answer, want := range map[string]string{
		`{"html_url":"https://hub/5","state":"closed","merged":true}`:  "is finished: the pull request was merged",
		`{"html_url":"https://hub/5","state":"closed","merged":false}`: "closed without a merge",
		`{"html_url":"https://hub/5","state":"open","merged":false}`:   "CI: ",
	} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(answer)) }))
		var out bytes.Buffer
		f := &Flow{Out: &out, Feature: &feature.Feature{State: feature.State{PR: 5}}, GitHub: github.Client{Token: "x", Owner: "someone", Name: "app", API: s.URL}}
		err := f.Status(t.Context())
		s.Close()
		if err != nil || !strings.Contains(out.String(), want) {
			t.Errorf("want %q, got %v:\n%s", want, err, out.String())
		}
	}
}
