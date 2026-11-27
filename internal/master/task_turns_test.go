package master

import (
	"testing"

	"github.com/MoonWX/oss-transfer/internal/task"
)

// turnTasks lists tasks 1..n as the active list does, a page at a time.
func turnTasks(n int) func(after int64) ([]task.Parent, error) {
	return func(after int64) ([]task.Parent, error) {
		var page []task.Parent
		for id := after + 1; id <= int64(n) && len(page) < stepPage; id++ {
			page = append(page, task.Parent{ID: id})
		}
		return page, nil
	}
}

// simulateTurns runs ticks whose steps finish at once, and counts each task's
// steps.
func simulateTurns(t *testing.T, n, ticks int) (map[int64]int, int) {
	t.Helper()
	steps, passes := map[int64]int{}, 0
	var cursor int64
	for range ticks {
		start, next, err := planStepTurns(stepTurn{list: turnTasks(n), running: func(int64) bool { return false }, passed: func() { passes++ }}, cursor, maxTaskSteps)
		if err != nil {
			t.Fatal(err)
		}
		if len(start) != min(n, maxTaskSteps) {
			t.Fatalf("a tick started %d steps", len(start))
		}
		for _, p := range start {
			steps[p.ID]++
		}
		cursor = next
	}
	return steps, passes
}

// Tasks take turns for the steps: none waits for tasks with lower IDs.
func TestEveryActiveTaskGetsAStepInTurn(t *testing.T) {
	steps, _ := simulateTurns(t, 12, 3)
	low, high := 3, 0
	for id := int64(1); id <= 12; id++ {
		low, high = min(low, steps[id]), max(high, steps[id])
	}
	if low < 2 || high-low > 1 {
		t.Fatal(steps)
	}
	steps, passes := simulateTurns(t, 40, 5)
	for id := int64(1); id <= 40; id++ {
		if steps[id] != 1 {
			t.Fatal(id, steps)
		}
	}
	if passes != 1 {
		t.Fatal("passes over the list:", passes)
	}
}

// A task whose step still runs is passed over without losing the place of
// the tasks after it, and one tick goes round the list at most once.
func TestStepTurnsPassOverRunningSteps(t *testing.T) {
	running := map[int64]bool{3: true, 4: true}
	turn := stepTurn{list: turnTasks(10), running: func(id int64) bool { return running[id] }}
	// Tasks 3 and 4 have their steps; task 5 comes first next time.
	start, next, err := planStepTurns(turn, 0, 2)
	if err != nil || len(start) != 2 || start[0].ID != 1 || start[1].ID != 2 || next != 4 {
		t.Fatal(len(start), next, err)
	}
	start, next, err = planStepTurns(turn, next, 2)
	if err != nil || len(start) != 2 || start[0].ID != 5 || start[1].ID != 6 || next != 6 {
		t.Fatal(len(start), next, err)
	}
	// Eight free steps and ten tasks, two of them running: every other task
	// once, then the tick ends.
	start, next, err = planStepTurns(turn, 6, 8)
	if err != nil || len(start) != 8 || start[0].ID != 7 || start[7].ID != 6 {
		t.Fatal(len(start), next, err)
	}
	start, _, err = planStepTurns(turn, 9, 0)
	if err != nil || len(start) != 0 {
		t.Fatal(start, err)
	}
}
