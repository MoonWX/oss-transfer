package master

import (
	"context"
	"errors"
	"time"

	"github.com/MoonWX/oss-transfer/internal/agentservice"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/task"
)

func batchReadFallback(err error) bool {
	var problem *AgentError
	return errors.As(err, &problem) && (problem.Status == 404 && problem.Message == "unknown_operation" || problem.Status == 413 && problem.Message == "batch_item_too_large")
}

// nodeRedelivery is what one observation of a node's children knows of the
// task's child tasks there, for redeliveries that add unfinished ones: how
// many the node last reported queued and running for the task, plus those
// redelivered since. Known only from a node that reports them.
type nodeRedelivery struct {
	reporting bool
	live      int64
}

func (t *taskRuntime) observeNode(ctx context.Context, p task.Parent, children []task.Child, stopOnError bool) ([]task.Observation, error) {
	var observations []task.Observation
	var problems []error
	legacy := false
	const fullPage = 16
	pageSize := fullPage
	pass := t.newRangedPass()
	redelivery := &nodeRedelivery{}
	for offset := 0; offset < len(children); {
		if err := ctx.Err(); err != nil {
			return observations, errors.Join(append(problems, err)...)
		}
		group := children[offset:min(offset+pageSize, len(children))]
		var rows []agentservice.ChildRecord
		if !legacy && (len(group) > 1 || pageSize < fullPage) {
			request := agentservice.ChildRecordsRequest{}
			for _, child := range group {
				request.ChildIDs = append(request.ChildIDs, child.Job.ChildID)
			}
			var page agentservice.ChildRecordsResponse
			callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			issued := t.now()
			err := t.server.agentCall(callCtx, nodeSession(group[0].Node), "children_get", false, request, &page)
			cancel()
			// A busy Agent may miss the deadline serializing several large
			// records. Retry just this read once per node per step at half
			// size, retaining execution limits even for a one-record page.
			// Never repeat child_accept or extend the enclosing step.
			if pageSize == fullPage && p.Status == "RUNNING" && errors.Is(err, context.DeadlineExceeded) &&
				ctx.Err() == nil && !t.server.agents.broker.PollInterrupted(nodeSession(group[0].Node)) {
				pageSize = (len(group) + 1) / 2
				continue
			}
			if batchReadFallback(err) {
				legacy = true
			} else if err != nil {
				return observations, errors.Join(append(problems, err)...)
			} else {
				t.reportSlots(group[0].Node.ID, issued, page.Execution)
				*redelivery = nodeRedelivery{}
				if page.Execution != nil {
					redelivery.reporting = true
					for _, parent := range page.Execution.Parents {
						if parent.ParentID == p.ID {
							redelivery.live = int64(parent.QueuedChildren + parent.RunningChildren)
						}
					}
				}
				if len(page.Children) == 0 || len(page.Children) > len(group) {
					return observations, task.ErrConflict
				}
				for i, row := range page.Children {
					if row.ChildID != group[i].Job.ChildID || row.Missing == (row.Record != nil) || row.Record != nil && row.Record.Job.ChildID != row.ChildID {
						return observations, task.ErrConflict
					}
				}
				rows = page.Children
				group = group[:len(rows)]
			}
		}
		for index, child := range group {
			var row *agentservice.ChildRecord
			if rows != nil {
				row = &rows[index]
			}
			record, err := t.observeChild(ctx, pass, p, child, row, redelivery)
			if err != nil {
				problems = append(problems, err)
				if stopOnError || ctx.Err() != nil {
					return observations, errors.Join(problems...)
				}
			} else if record != nil {
				observations = append(observations, task.Observation{Number: child.Job.Number, Record: *record})
			}
		}
		offset += len(group)
	}
	return observations, errors.Join(append(problems, ctx.Err())...)
}

func (t *taskRuntime) observeOne(ctx context.Context, pass *rangedPass, p task.Parent, child task.Child, row *agentservice.ChildRecord) (*execution.Record, error) {
	return t.observeChild(ctx, pass, p, child, row, nil)
}

// observeChild reads one child task's record and delivers it again where the
// node has an older or no record. A redelivery that adds an unfinished child
// task to a node that reports (redelivery) stays within the task's window
// there and the node's reserve and bound, as dispatch does; otherwise the
// child task stays outstanding for a later observation.
func (t *taskRuntime) observeChild(ctx context.Context, pass *rangedPass, p task.Parent, child task.Child, row *agentservice.ChildRecord, redelivery *nodeRedelivery) (*execution.Record, error) {
	if p.HandoffPending(child.Job.Number) {
		return nil, nil
	}
	var record execution.Record
	var err error
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if row == nil {
		err = t.server.agentCall(callCtx, nodeSession(child.Node), "child_get", false, map[string]string{"childId": child.Job.ChildID}, &record)
	} else if row.Missing {
		err = &AgentError{Status: 404}
	} else {
		record = *row.Record
	}
	if err == nil && (record.Job.ChildID != child.Job.ChildID || record.Job.Generation == 0) {
		return nil, task.ErrConflict
	}
	missing := agentStatus(err, 404)
	if !missing && !(err == nil && (record.Job.Generation < p.Generation || record.Job.Assignment < child.Job.Assignment)) {
		if err != nil {
			return nil, err
		}
		return &record, nil
	}
	if p.Status != "RUNNING" {
		return nil, nil
	}
	adds := redeliveryAddsUnfinished(missing, record)
	if adds && t.hasNoRoom(p.ID, child.Node.ID) {
		return nil, nil // The node refused another child task in this step.
	}
	var promise *slotPromise
	if adds && redelivery != nil && redelivery.reporting {
		var admitted, wait bool
		if promise, admitted, wait = t.admitRedelivery(child.Node.ID, redelivery.live); !admitted {
			if wait {
				t.noteNoRoom(p.ID, child.Node.ID)
			}
			return nil, nil
		}
	}
	request, err := t.acceptRequest(callCtx, pass, p, child)
	if err != nil {
		t.settlePromise(promise, true)
		return nil, err
	}
	err = t.server.agentCall(callCtx, nodeSession(child.Node), "child_accept", true, request, nil)
	var agentErr *AgentError
	refused := errors.As(err, &agentErr)
	t.settlePromise(promise, refused)
	if promise != nil && !refused {
		redelivery.live++
	}
	if child.Job.SharedLocalSource && errors.As(err, &agentErr) && agentErr.Message == agentservice.ErrSharedVerificationRequired.Error() {
		return nil, nil
	}
	if agentQueueFull(err) {
		// The node waits for room; it is still available, and observing its
		// other children goes on.
		t.noteNoRoom(p.ID, child.Node.ID)
		return nil, nil
	}
	return nil, err
}
