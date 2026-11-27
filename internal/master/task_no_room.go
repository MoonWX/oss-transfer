package master

import (
	"errors"
	"fmt"

	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/task"
)

// noRoomMessage says that an Agent holds as many unfinished child tasks as it
// takes. Child tasks assigned to it stay assigned and are sent as it finishes
// others; a task's stopped child tasks count until the task is deleted.
const noRoomMessage = "Agent %s has no room for more unfinished child tasks for now (stopped tasks count until deleted); more work is sent as room frees"

// agentQueueFull reports an Agent's refusal of a child task for lack of room
// for unfinished child tasks (execution.ErrCapacity). The child task stays
// assigned to that Agent and waits: this is not a failure.
func agentQueueFull(err error) bool {
	var agentErr *AgentError
	return errors.As(err, &agentErr) && agentErr.Status == 429 && agentErr.Message == execution.ErrCapacity.Error()
}

// noteNoRoom records, for the rest of a task's step, that a node has no room
// for more of the task's unfinished child tasks: the step sends it nothing
// that would add one.
func (t *taskRuntime) noteNoRoom(parent int64, node string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.noRoom == nil {
		t.noRoom = map[int64]map[string]bool{}
	}
	if t.noRoom[parent] == nil {
		t.noRoom[parent] = map[string]bool{}
	}
	t.noRoom[parent][node] = true
}

// hasNoRoom reports a node that noteNoRoom recorded in this step.
func (t *taskRuntime) hasNoRoom(parent int64, node string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.noRoom[parent][node]
}

// takeNoRoom returns and forgets the nodes noteNoRoom recorded for a task.
func (t *taskRuntime) takeNoRoom(parent int64) map[string]bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	nodes := t.noRoom[parent]
	delete(t.noRoom, parent)
	return nodes
}

// noRoomProblems are the runtime notes for nodes without room, in the task's
// node order. Like the other waits, they do not end the step.
func (t *taskRuntime) noRoomProblems(p task.Parent, nodes map[string]bool) error {
	if len(nodes) == 0 {
		return nil
	}
	displays := t.server.nodeDisplaySnapshot()
	var problems []error
	for _, node := range p.ActiveNodes() {
		if nodes[node.ID] {
			problems = append(problems, fmt.Errorf(noRoomMessage, displays.lookup(node.ID, node.Address).DisplayLabel))
		}
	}
	return errors.Join(problems...)
}

// redeliveryAddsUnfinished reports whether delivering a child task again adds
// to its node's unfinished child tasks: the node no longer has it, or has
// finished it with failures, which a resumed task retries. A child task the
// node still has unfinished, or has completed, adds nothing.
func redeliveryAddsUnfinished(missing bool, record execution.Record) bool {
	return missing || record.Status == execution.Failed || record.Status == execution.PartialFailed || record.Status == execution.Deleted
}
