package master

import "github.com/MoonWX/oss-transfer/internal/task"

// stepPage is how many active tasks one listing reads; maxTaskSteps is how
// many task steps run at once.
const (
	stepPage     = 32
	maxTaskSteps = 8
)

// stepTurn is what one tick of the task runtime sees: list reads up to
// stepPage active tasks after a task ID, in ID order; running reports a task
// whose step still runs; seen hears of each task listed, and passed of each
// time the listing reaches its end, which completes a pass over every active
// task.
type stepTurn struct {
	list    func(after int64) ([]task.Parent, error)
	running func(id int64) bool
	idle    func(task.Parent) bool
	seen    func(id int64)
	passed  func()
}

// planStepTurns picks the tasks whose steps start in one tick. It goes on
// after cursor, in ID order, and wraps around to the first task at most once;
// it passes over tasks whose step still runs and takes the others until the
// free steps are taken. next is where the following tick goes on: just before
// the first task that found no free step, which then comes first. Every
// active task so gets a step within as many step times as there are active
// tasks per free step, rather than the tasks with the lowest IDs taking every
// step that frees.
func planStepTurns(turn stepTurn, cursor int64, free int) (start []task.Parent, next int64, err error) {
	from, wrapped := cursor, false
	next = cursor
	for {
		parents, err := turn.list(next)
		if err != nil {
			return start, cursor, err
		}
		for _, p := range parents {
			if wrapped && p.ID > from {
				return start, next, nil // Every active task had its turn.
			}
			if turn.seen != nil {
				turn.seen(p.ID)
			}
			if turn.running(p.ID) || (turn.idle != nil && turn.idle(p)) {
				next = p.ID
				continue
			}
			if free <= 0 {
				return start, next, nil
			}
			start = append(start, p)
			free--
			next = p.ID
		}
		if len(parents) < stepPage {
			if turn.passed != nil {
				turn.passed()
			}
			if wrapped || from == 0 {
				return start, 0, nil
			}
			wrapped, next = true, 0
		}
	}
}
