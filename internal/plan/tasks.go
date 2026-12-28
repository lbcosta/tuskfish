package plan

import (
	"fmt"
	"slices"
	"strings"
)

// Task is the smallest unit of work. It becomes one commit.
type Task struct {
	ID        string   `json:"id"`
	Type      string   `json:"type"`
	Origin    string   `json:"origin"`
	Covers    []string `json:"covers,omitempty"`
	Seam      string   `json:"seam,omitempty"`
	DependsOn []string `json:"depends_on,omitempty"`
	Goal      string   `json:"goal,omitempty"`
}

// TaskID returns the ID of the nth task, counting from 1.
func TaskID(n int) string { return fmt.Sprintf("T-%02d", n) }

// Tasks splits the plan. Upkeep comes first, and each criterion joins others
// of the same seam that are ready at the same time, up to the limit. It
// expects a plan without problems.
func (p Plan) Tasks(maxCriteria int) []Task {
	var tasks []Task
	for _, u := range p.Upkeep {
		tasks = append(tasks, Task{ID: TaskID(len(tasks) + 1), Type: u.Type, Origin: "plan", Seam: u.Seam, Goal: u.Goal})
	}
	owner := map[string]string{}
	for len(owner) < len(p.Criteria) {
		group := p.nextGroup(owner, maxCriteria)
		if len(group) == 0 {
			break // only a plan with a cycle gets here
		}
		t := Task{ID: TaskID(len(tasks) + 1), Type: "feat", Origin: "plan", Seam: group[0].Seam}
		for _, r := range group {
			t.Covers = append(t.Covers, r.Criterion)
			for _, d := range r.DependsOn {
				t.DependsOn = append(t.DependsOn, owner[d])
			}
		}
		slices.Sort(t.DependsOn)
		t.DependsOn = slices.Compact(t.DependsOn)
		for _, r := range group {
			owner[r.Criterion] = t.ID
		}
		tasks = append(tasks, t)
	}
	return tasks
}

func (p Plan) nextGroup(owner map[string]string, limit int) []Row {
	var group []Row
	for _, r := range p.Criteria {
		ready := owner[r.Criterion] == "" && !slices.ContainsFunc(r.DependsOn, func(d string) bool { return owner[d] == "" })
		if ready && len(group) < limit && (len(group) == 0 || group[0].Seam == r.Seam) {
			group = append(group, r)
		}
	}
	return group
}

// RenderTasks writes tasks.md.
func RenderTasks(tasks []Task) string {
	var b strings.Builder
	b.WriteString("# Tasks\n\nWritten by tuskfish from the plan. Do not edit.\n")
	for _, t := range tasks {
		_, _ = fmt.Fprintf(&b, "\n## %s · %s\n\n- Origin: %s\n- Covers: %s\n- Seam: %s\n- Depends on: %s\n", t.ID, t.Type, t.Origin, list(t.Covers), list(nonEmpty(t.Seam)), list(t.DependsOn))
		if t.Goal != "" {
			_, _ = fmt.Fprintf(&b, "- Goal: %s\n", oneLine(t.Goal))
		}
	}
	return b.String()
}

func nonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	return []string{s}
}

func list(v []string) string {
	if len(v) == 0 {
		return "none"
	}
	return strings.Join(v, ", ")
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
