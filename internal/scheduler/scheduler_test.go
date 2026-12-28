package scheduler

import (
	"testing"
	"time"

	"base/internal/model"
)

// TestSortByPriority 回归：priority 降序、同优先级按创建时间升序（先到先得）。
// 调度公平性核心：低优任务不得插队到高优任务之前。
func TestSortByPriority(t *testing.T) {
	base := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	tasks := []*model.Task{
		{ID: "low-late", Priority: 1, CreatedAt: base.Add(2 * time.Minute)},
		{ID: "high-late", Priority: 10, CreatedAt: base.Add(2 * time.Minute)},
		{ID: "high-early", Priority: 10, CreatedAt: base},
		{ID: "mid", Priority: 5, CreatedAt: base.Add(time.Minute)},
	}
	sortByPriority(tasks)

	want := []string{"high-early", "high-late", "mid", "low-late"}
	for i, w := range want {
		if tasks[i].ID != w {
			t.Fatalf("position %d = %q, want %q (order: %v)", i, tasks[i].ID, w, taskIDs(tasks))
		}
	}
}

// TestSortByPriorityStable 回归：priority 与创建时间全同时保持稳定（不乱序）。
func TestSortByPriorityStable(t *testing.T) {
	base := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	tasks := []*model.Task{
		{ID: "a", Priority: 5, CreatedAt: base},
		{ID: "b", Priority: 5, CreatedAt: base},
		{ID: "c", Priority: 5, CreatedAt: base},
	}
	sortByPriority(tasks)
	if tasks[0].ID != "a" || tasks[1].ID != "b" || tasks[2].ID != "c" {
		t.Fatalf("equal keys must keep stable order: %v", taskIDs(tasks))
	}
}

func taskIDs(tasks []*model.Task) []string {
	out := make([]string, len(tasks))
	for i, t := range tasks {
		out[i] = t.ID
	}
	return out
}
