package agentservice

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/MoonWX/oss-transfer/internal/agenttransport"
	"github.com/MoonWX/oss-transfer/internal/execution"
)

type ChildRecordsRequest struct {
	ChildIDs []string `json:"childIds"`
}
type ChildRecord struct {
	ChildID string            `json:"childId"`
	Record  *execution.Record `json:"record,omitempty"`
	Missing bool              `json:"missing,omitempty"`
}
type ChildRecordsResponse struct {
	Children []ChildRecord `json:"children"`
	// Execution is what this Agent's run slots and unfinished child tasks
	// stand at, read with the records. Masters before it ignore it; a Master
	// takes an Agent to report it only from a reply that carries it.
	Execution *ChildExecution `json:"execution,omitempty"`
}

// ChildExecution is an Agent's run slots and its unfinished child tasks of
// every task against their bound, with the queued and running child tasks of
// each task the request named.
type ChildExecution struct {
	MaxConcurrentChildren int              `json:"maxConcurrentChildren"`
	MaxUnfinishedChildren int64            `json:"maxUnfinishedChildren"`
	UnfinishedChildren    int64            `json:"unfinishedChildren"`
	Parents               []ParentChildren `json:"parents"`
}

// ParentChildren counts one task's child tasks on an Agent: those waiting for
// a run slot, of any generation, and those running.
type ParentChildren struct {
	ParentID        int64 `json:"parentId"`
	QueuedChildren  int   `json:"queuedChildren"`
	RunningChildren int   `json:"runningChildren"`
}

// childExecution reads what the reply's Execution reports for the tasks of
// the requested children.
func (s *Service) childExecution(ctx context.Context, ids []string) (*ChildExecution, error) {
	var parents []int64
	seen := map[int64]bool{}
	for _, id := range ids {
		text, _, _ := strings.Cut(id, "-")
		parent, err := strconv.ParseInt(text, 10, 64)
		if err != nil || parent < 1 || seen[parent] {
			continue
		}
		seen[parent] = true
		parents = append(parents, parent)
	}
	loads, err := s.Jobs.Loads(ctx, parents)
	if err != nil {
		return nil, err
	}
	_, slots := s.Engine.Concurrency()
	execution := &ChildExecution{MaxConcurrentChildren: slots, MaxUnfinishedChildren: loads.MaxUnfinished, UnfinishedChildren: loads.Unfinished, Parents: make([]ParentChildren, 0, len(parents))}
	for _, parent := range parents {
		load := loads.Parents[parent]
		execution.Parents = append(execution.Parents, ParentChildren{ParentID: parent, QueuedChildren: load.Queued, RunningChildren: load.Running})
	}
	return execution, nil
}

func (s *Service) childRecords(ctx context.Context, command agenttransport.Command) (agenttransport.Response, error) {
	var request ChildRecordsRequest
	if err := decode(command.Payload, &request); err != nil {
		return badRequest(err)
	}
	if len(request.ChildIDs) == 0 || len(request.ChildIDs) > 16 {
		return badRequest(errors.New("child record page must contain 1 to 16 IDs"))
	}
	responsePage := ChildRecordsResponse{Children: make([]ChildRecord, 0, len(request.ChildIDs))}
	for _, id := range request.ChildIDs {
		if id == "" || len(id) > 256 {
			return badRequest(errors.New("invalid child ID"))
		}
	}
	size := 512
	if s.Jobs != nil {
		execution, err := s.childExecution(ctx, request.ChildIDs)
		if err != nil {
			return response(nil, err)
		}
		raw, err := json.Marshal(execution)
		if err != nil {
			return response(nil, err)
		}
		responsePage.Execution, size = execution, max(size, 64+len(raw))
	}
	for _, id := range request.ChildIDs {
		record, err := s.Engine.Get(ctx, id)
		row := ChildRecord{ChildID: id}
		if errors.Is(err, execution.ErrNotFound) {
			row.Missing = true
		} else if err != nil {
			return response(nil, err)
		} else {
			row.Record = &record
		}
		raw, err := json.Marshal(row)
		if err != nil {
			return response(nil, err)
		}
		if size+len(raw)+1 > 4<<20 {
			if len(responsePage.Children) == 0 {
				return agenttransport.Response{Status: 413, Payload: json.RawMessage(`{"code":"batch_item_too_large"}`)}, nil
			}
			break
		}
		responsePage.Children = append(responsePage.Children, row)
		size += len(raw) + 1
	}
	return response(responsePage, nil)
}
