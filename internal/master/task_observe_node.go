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

func (t *taskRuntime) observeNode(ctx context.Context, p task.Parent, children []task.Child, stopOnError bool) ([]task.Observation, error) {
	var observations []task.Observation
	var problems []error
	legacy := false
	pass := t.newRangedPass()
	for offset := 0; offset < len(children); {
		if err := ctx.Err(); err != nil {
			return observations, errors.Join(append(problems, err)...)
		}
		group := children[offset:min(offset+16, len(children))]
		var rows []agentservice.ChildRecord
		if !legacy && len(group) > 1 {
			request := agentservice.ChildRecordsRequest{}
			for _, child := range group {
				request.ChildIDs = append(request.ChildIDs, child.Job.ChildID)
			}
			var page agentservice.ChildRecordsResponse
			callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			issued := t.now()
			err := t.server.agentCall(callCtx, nodeSession(group[0].Node), "children_get", false, request, &page)
			cancel()
			if batchReadFallback(err) {
				legacy = true
			} else if err != nil {
				return observations, errors.Join(append(problems, err)...)
			} else {
				t.reportSlots(group[0].Node.ID, issued, page.Execution)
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
			record, err := t.observeOne(ctx, pass, p, child, row)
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
	request, err := t.acceptRequest(callCtx, pass, p, child)
	if err != nil {
		return nil, err
	}
	err = t.server.agentCall(callCtx, nodeSession(child.Node), "child_accept", true, request, nil)
	var agentErr *AgentError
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
