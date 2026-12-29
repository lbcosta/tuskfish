package plan

import (
	"slices"
	"strings"
	"testing"
)

func changing(answer string) Plan {
	p := thePlan()
	p.DataModel, p.OldVersionReads = "A new field.", answer
	return p
}

func TestOldVersionOpensNewData(t *testing.T) {
	// An empty answer is what plans written before the question have.
	for answer, warns := range map[string]bool{"yes": false, "no": true, "not sure": true, "": true} {
		p := changing(answer)
		if got := slices.Contains(p.HardToRevert(), "changes the stored data"); got != warns {
			t.Errorf("%q: warns %v, want %v", answer, got, warns)
		}
	}
}

func TestDataModelNeedsTheAnswer(t *testing.T) {
	const want = "data_model without old_version_reads: say if the previous version still opens the new data"
	p := changing("no data change")
	if got := p.Problems(given()); !slices.Equal(got, []string{want}) {
		t.Error(got)
	}
	p.DataModel = ""
	if got := p.Problems(given()); len(got) > 0 {
		t.Error("no data changes, nothing to answer:", got)
	}
}

func TestApprovalStaysMandatory(t *testing.T) {
	for _, answer := range []string{"yes", "no", "not sure"} {
		if got := changing(answer).NeedsApproval(nil); !slices.Equal(got, []string{"changes the stored data"}) {
			t.Error(answer, got)
		}
	}
}

func TestTheAnswerGoesWithTheDataModel(t *testing.T) {
	const path = "specs/001-x/data-model.md"
	if got := changing("not sure").Files("001", "specs/001-x", 1)[path]; !strings.Contains(got, "Does the previous version still open the new data? not sure\n") {
		t.Error(got)
	}
	// Plans written before the question keep the same file, and so the same approval.
	if got := changing("").Files("001", "specs/001-x", 1)[path]; got != "# Data model\n\nA new field.\n" {
		t.Errorf("%q", got)
	}
}
