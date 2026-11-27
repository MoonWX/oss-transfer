package master

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/agentservice"
	"github.com/MoonWX/oss-transfer/internal/agenttransport"
	"github.com/MoonWX/oss-transfer/internal/discovery"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/task"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

// fakeAgents answers the task commands of a task's nodes from memory: a
// scanner with batches of one object each, and child records each node keeps
// as it accepts them. refuse, when set, makes a node refuse a child task for
// lack of room (HTTP 429, execution.ErrCapacity).
type fakeAgents struct {
	t       *testing.T
	p       task.Parent
	mu      sync.Mutex
	batches int64
	acked   int64
	acks    int
	records map[string]map[string]execution.Record // node -> child -> record
	accepts map[string][]string                    // node -> children accepted or refused, in order
	refuse  func(node string, job execution.Job) bool
	// report, when set, adds to each children_get reply.
	report func(node string, reply *agentservice.ChildRecordsResponse)
}

func serveFakeAgents(t *testing.T, broker *agenttransport.Broker, p task.Parent, batches int64) *fakeAgents {
	t.Helper()
	agents := &fakeAgents{t: t, p: p, batches: batches, records: map[string]map[string]execution.Record{}, accepts: map[string][]string{}}
	ctx, cancel := context.WithCancel(context.Background())
	var workers sync.WaitGroup
	for _, node := range p.Spec.Nodes {
		agents.records[node.ID] = map[string]execution.Record{}
		workers.Add(1)
		go func() {
			defer workers.Done()
			for {
				command, err := broker.Poll(ctx, nodeSession(node))
				if err != nil {
					return
				}
				if err := broker.Confirm(nodeSession(node), agenttransport.Receipt{RequestID: command.RequestID, DeliveryID: command.DeliveryID}); err != nil {
					return
				}
				status, value := agents.answer(node.ID, command)
				payload, err := json.Marshal(value)
				if err != nil {
					t.Error(err)
					return
				}
				if err := broker.Complete(nodeSession(node), agenttransport.Result{RequestID: command.RequestID, DeliveryID: command.DeliveryID, Response: agenttransport.Response{Status: status, Payload: payload}}); err != nil {
					return
				}
			}
		}()
	}
	t.Cleanup(func() { cancel(); workers.Wait() })
	return agents
}

func (a *fakeAgents) answer(node string, command agenttransport.Command) (int, any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch command.Operation {
	case "scan_batches":
		return 404, map[string]string{"code": "unknown_operation"}
	case "scan_batch":
		var control agentservice.ScanRequest
		if err := json.Unmarshal(command.Payload, &control); err != nil {
			return 400, map[string]string{"message": err.Error()}
		}
		number := control.Number + 1
		if number > a.batches {
			return 200, map[string]any{"found": false}
		}
		return 200, map[string]any{"found": true, "batch": discovery.Batch{ParentID: a.p.ID, Generation: a.p.Generation, Epoch: a.p.ScannerEpoch(), Number: number, Objects: []transferstore.Object{{Key: fmt.Sprintf("object-%d", number), Size: 1}}}}
	case "scan_ack":
		var control agentservice.ScanRequest
		if err := json.Unmarshal(command.Payload, &control); err != nil {
			return 400, map[string]string{"message": err.Error()}
		}
		a.acked = max(a.acked, control.Number)
		a.acks++
		return 200, discovery.State{Spec: discovery.Spec{ParentID: a.p.ID}, Generation: a.p.Generation, Epoch: a.p.ScannerEpoch(), AckedThrough: a.acked}
	case "child_accept":
		var request agentservice.ChildAcceptRequest
		if err := json.Unmarshal(command.Payload, &request); err != nil {
			return 400, map[string]string{"message": err.Error()}
		}
		a.accepts[node] = append(a.accepts[node], request.Job.ChildID)
		if a.refuse != nil && a.refuse(node, request.Job) {
			return 429, map[string]string{"code": "operation_failed", "message": execution.ErrCapacity.Error()}
		}
		record := execution.Record{Job: request.Job, Status: execution.Waiting, Attempt: 1, Counters: execution.Counters{Total: int64(len(request.Job.Items))}}
		a.records[node][request.Job.ChildID] = record
		return 200, map[string]any{"childId": request.Job.ChildID, "generation": request.Job.Generation, "status": record.Status}
	case "children_get":
		var request agentservice.ChildRecordsRequest
		if err := json.Unmarshal(command.Payload, &request); err != nil {
			return 400, map[string]string{"message": err.Error()}
		}
		reply := agentservice.ChildRecordsResponse{}
		for _, id := range request.ChildIDs {
			row := agentservice.ChildRecord{ChildID: id}
			if record, ok := a.records[node][id]; ok {
				row.Record = &record
			} else {
				row.Missing = true
			}
			reply.Children = append(reply.Children, row)
		}
		if a.report != nil {
			a.report(node, &reply)
		}
		return 200, reply
	case "child_get":
		var request map[string]string
		if err := json.Unmarshal(command.Payload, &request); err != nil {
			return 400, map[string]string{"message": err.Error()}
		}
		record, ok := a.records[node][request["childId"]]
		if !ok {
			return 404, map[string]string{"message": execution.ErrNotFound.Error()}
		}
		return 200, record
	}
	return 404, map[string]string{"code": "unknown_operation"}
}

// accepted lists the children a node was asked to accept, refused or not.
func (a *fakeAgents) accepted(node string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.accepts[node]...)
}

func (a *fakeAgents) setRecord(node string, record execution.Record) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.records[node][record.Job.ChildID] = record
}

func (a *fakeAgents) forget(node, child string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.records[node], child)
}

func (a *fakeAgents) setRefuse(refuse func(node string, job execution.Job) bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.refuse = refuse
}

func (a *fakeAgents) ackedThrough() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.acked
}

// scanAcks counts the scan acknowledgements the scanner received.
func (a *fakeAgents) scanAcks() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.acks
}
