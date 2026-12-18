package master

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/agentservice"
	"github.com/MoonWX/oss-transfer/internal/agenttransport"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/task"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

func progressMasterFixture(t *testing.T, nodes int) (*agentHTTPFixture, task.Parent) {
	t.Helper()
	f := newAgentHTTPFixture(t)
	spec := task.Spec{Direction: "OSS_TO_OSS", Source: execution.Endpoint{Kind: "S3", Ref: "test", Bucket: "source"}, Destination: execution.Endpoint{Kind: "S3", Ref: "test", Bucket: "target"}, ConflictPolicy: "SKIP", DistributionMode: "BALANCED"}
	for i := range nodes {
		node := task.Node{ID: fmt.Sprintf("node-%d", i), EnrollmentID: "enrollment", Address: fmt.Sprintf("10.0.0.%d", i+1)}
		spec.Nodes = append(spec.Nodes, node)
		if err := f.master.agents.broker.Activate(nodeSession(node)); err != nil {
			t.Fatal(err)
		}
	}
	p, _, err := f.master.tasks.repo.Create(spec, "live-progress")
	if err != nil {
		t.Fatal(err)
	}
	// Start the fixture one minute ago so averages can be checked without sleeps.
	started := time.Now().Add(-time.Minute)
	p.StartedAt, p.ActiveTime = &started, &execution.ActiveTime{StartedAt: &started}
	if err := f.db.Update(func(tx *state.Tx) error {
		return tx.Put("master-tasks", fmt.Sprintf("%020d", p.ID), p)
	}); err != nil {
		t.Fatal(err)
	}
	return f, p
}

func TestClosingProgressKeepsSharedSample(t *testing.T) {
	f, p := progressMasterFixture(t, 1)
	rt := f.master.tasks
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rt.sampleRates(ctx, p)
	if len(rt.transferHistory(p)) != 0 {
		t.Fatal("cancelled step recorded an artificial gap")
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	serveProgressAgent(t, f, p.Spec.Nodes[0], func(cmd agenttransport.Command) (any, error) {
		if cmd.Operation != "task_metrics" {
			return nil, fmt.Errorf("unexpected operation %s", cmd.Operation)
		}
		cancel() // operator closed the file drawer while the Agent was replying
		return agentservice.TaskRateSnapshot{ParentID: p.ID, Generation: p.Generation, BytesPerSecond: 1024}, nil
	})
	r := httptest.NewRequest("GET", "/api/master/tasks/1/progress", nil).WithContext(ctx)
	r.SetPathValue("id", fmt.Sprint(p.ID))
	f.master.taskProgressHTTP(httptest.NewRecorder(), r)
	if points := rt.transferHistory(p); len(points) != 1 || points[0].Speed == nil || *points[0].Speed != 1024 {
		t.Fatalf("cancelled file view spoiled shared sample: %v", points)
	}
}

func assignProgressChild(t *testing.T, f *agentHTTPFixture, p task.Parent, number int, objects []transferstore.Object) task.Child {
	t.Helper()
	c, err := f.master.tasks.repo.Assign(p.ID, p.Generation, number, objects)
	if err != nil {
		t.Fatal(err)
	}
	var size int64
	for _, object := range objects {
		size += object.Size
	}
	record := execution.Record{Job: c.Job, Attempt: 1, Status: execution.Running, UpdatedAt: time.Now(), StartedAt: p.StartedAt,
		ActiveTime: &execution.ActiveTime{StartedAt: p.StartedAt}, Counters: execution.Counters{Total: int64(len(objects)), TotalBytes: size}}
	if err := f.master.tasks.repo.Observe(p.ID, p.Generation, number, record); err != nil {
		t.Fatal(err)
	}
	c.Record = &record
	return c
}

func childProgressSample(c task.Child, active int, transferred int64) execution.ChildProgress {
	return execution.ChildProgress{ChildID: c.Job.ChildID, Number: c.Job.Number, Generation: c.Job.Generation, Assignment: c.Job.Assignment,
		Attempt: 1, ActiveObjects: active, InFlightBytes: transferred}
}

// Exercise command correlation, enrollment ownership and JSON decoding through
// the same broker used by real Agent RPCs, without starting a transfer worker.
func serveProgressAgent(t *testing.T, f *agentHTTPFixture, node task.Node, respond func(agenttransport.Command) (any, error)) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		for {
			command, err := f.master.agents.broker.Poll(ctx, nodeSession(node))
			if err != nil {
				done <- err
				return
			}
			if err = f.master.agents.broker.Confirm(nodeSession(node), agenttransport.Receipt{RequestID: command.RequestID, DeliveryID: command.DeliveryID}); err != nil {
				done <- err
				return
			}
			value, err := respond(command)
			if err != nil {
				done <- err
				return
			}
			payload, err := json.Marshal(value)
			if err == nil {
				err = f.master.agents.broker.Complete(nodeSession(node), agenttransport.Result{RequestID: command.RequestID, DeliveryID: command.DeliveryID, Response: agenttransport.Response{Status: 200, Payload: payload}})
			}
			if err != nil {
				done <- err
				return
			}
		}
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	})
}

func progressMetrics(p task.Parent, reports ...execution.ChildProgress) agentservice.TaskRateSnapshot {
	return agentservice.TaskRateSnapshot{ParentID: p.ID, Generation: p.Generation, ProgressSupported: true, Progress: reports}
}

// averageWithin checks a view's live average against clock readings taken
// before and after building it. Elapsed time only grows, and the view truncates
// it to whole milliseconds, so the exact value lies in this bracket however
// slowly the views were built.
func averageWithin(got, bytes float64, before, after time.Duration) bool {
	lo := bytes / after.Seconds()
	hi := bytes / (before - time.Millisecond).Seconds()
	return got >= lo*(1-1e-9) && got <= hi*(1+1e-9)
}

func TestLiveProgressAverageBeforeAnyObjectCompletesAndAfterPartialFailure(t *testing.T) {
	f, p := progressMasterFixture(t, 1)
	const large int64 = 350 << 30
	c := assignProgressChild(t, f, p, 1, []transferstore.Object{{Key: "large", Size: large}, {Key: "small", Size: 1 << 30}})
	sample := childProgressSample(c, 1, 50<<30)
	serveProgressAgent(t, f, c.Node, func(command agenttransport.Command) (any, error) {
		if command.Operation != "task_metrics" {
			return nil, fmt.Errorf("unexpected operation %s", command.Operation)
		}
		return progressMetrics(p, sample), nil
	})
	f.master.tasks.sampleRates(context.Background(), p)
	p, err := f.master.tasks.repo.Get(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	before := time.Since(*p.StartedAt)
	rows := []map[string]any{f.master.taskView(p), f.master.childView(p, c)}
	after := time.Since(*p.StartedAt)
	for _, row := range rows {
		if row["putObjectSize"] != int64(0) || row["averageSpeedIncludesInFlight"] != true {
			t.Fatalf("in-flight bytes were credited as completed, or average remained durable-only: %+v", row)
		}
		got, ok := row["averageSpeedBytesPerSecond"].(float64)
		if !ok || !averageWithin(got, float64(sample.InFlightBytes), before, after) {
			t.Fatalf("large file average = %v, want %v bytes over %v..%v", row["averageSpeedBytesPerSecond"], sample.InFlightBytes, before, after)
		}
	}
	// Failed/incomplete bytes must disappear from the final average even while
	// the last live sample remains fresh in the metrics cache.
	finished := time.Now()
	record := *c.Record
	record.Status, record.UpdatedAt, record.FinishedAt = execution.PartialFailed, finished, &finished
	record.ActiveTime = &execution.ActiveTime{ElapsedMillis: finished.Sub(*p.StartedAt).Milliseconds()}
	record.Counters.Succeeded, record.Counters.SucceededBytes = 1, 1<<30
	record.Counters.Failed, record.Counters.FailedBytes = 1, large
	if err := f.master.tasks.repo.Observe(p.ID, p.Generation, 1, record); err != nil {
		t.Fatal(err)
	}
	if err := f.master.tasks.repo.ScanProgress(p.ID, p.Generation, 2, large+1<<30, 1, true, ""); err != nil {
		t.Fatal(err)
	}
	if ready, err := f.master.tasks.repo.FinishIfReady(p.ID, p.Generation); err != nil || !ready {
		t.Fatal("fixture did not finish", ready, err)
	}
	p, err = f.master.tasks.repo.Get(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	c.Record = &record
	for _, row := range []map[string]any{f.master.taskView(p), f.master.childView(p, c)} {
		got, ok := row["averageSpeedBytesPerSecond"].(float64)
		if !ok || got <= 0 || got > float64(1<<30)/59 || row["averageSpeedIncludesInFlight"] == true {
			t.Fatalf("terminal average retained in-flight bytes: %+v", row)
		}
	}
}

func TestLiveProgressMetricsDoNotDoubleCountCompletionDuringRPC(t *testing.T) {
	f, p := progressMasterFixture(t, 1)
	const large int64 = 350 << 30
	c := assignProgressChild(t, f, p, 1, []transferstore.Object{{Key: "large", Size: large}})
	other := assignProgressChild(t, f, p, 2, []transferstore.Object{{Key: "other", Size: 100}})
	serveProgressAgent(t, f, c.Node, func(command agenttransport.Command) (any, error) {
		if command.Operation != "task_metrics" {
			return nil, fmt.Errorf("unexpected operation %s", command.Operation)
		}
		// The Agent took its sample before the normal observer credited completion.
		record := *c.Record
		record.Status, record.UpdatedAt = execution.Completed, time.Now()
		record.Counters.Succeeded, record.Counters.SucceededBytes = 1, large
		if err := f.master.tasks.repo.Observe(p.ID, p.Generation, 1, record); err != nil {
			return nil, err
		}
		return progressMetrics(p, childProgressSample(c, 1, large/2), childProgressSample(other, 1, 50)), nil
	})
	f.master.tasks.sampleRates(context.Background(), p)
	p, err := f.master.tasks.repo.Get(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	entry, fresh := f.master.tasks.progressSnapshot(p)
	if !fresh || entry.progress == nil || entry.progress.TotalBytes != large+50 || len(entry.progress.Children) != 1 || entry.progress.Children[0].Progress.ChildID != other.Job.ChildID {
		t.Fatalf("completion was double counted or discarded another active child: %+v", entry.progress)
	}
	before := time.Since(*p.StartedAt)
	row := f.master.taskView(p)
	after := time.Since(*p.StartedAt)
	if got, ok := row["averageSpeedBytesPerSecond"].(float64); !ok || !averageWithin(got, float64(large+50), before, after) {
		t.Fatalf("average after ledger advance = %v, want %v bytes over %v..%v", row["averageSpeedBytesPerSecond"], large+50, before, after)
	}
}

func TestTaskSpeedFreshnessMatchesWhileFileProgressExpiresEarlier(t *testing.T) {
	f, p := progressMasterFixture(t, 1)
	c := assignProgressChild(t, f, p, 1, []transferstore.Object{{Key: "large", Size: 350 << 30}})
	sample := childProgressSample(c, 1, 50<<30)
	serveProgressAgent(t, f, c.Node, func(command agenttransport.Command) (any, error) {
		if command.Operation != "task_metrics" {
			return nil, fmt.Errorf("unexpected operation %s", command.Operation)
		}
		reply := progressMetrics(p, sample)
		reply.BytesPerSecond = 1234
		reply.Children = map[string]float64{c.Job.ChildID: 1234}
		return reply, nil
	})
	f.master.tasks.sampleRates(context.Background(), p)
	original, fresh := f.master.tasks.rateSnapshot(p)
	if !fresh || original.progress == nil {
		t.Fatal("initial aggregate missing")
	}
	// Ages sit mid-band (file progress fresh for 3 s, task speed for
	// taskRateMaxAge) so a multi-second stall cannot move a case across a limit.
	for _, age := range []time.Duration{0, 6500 * time.Millisecond, 20 * time.Second} {
		t.Run(age.String(), func(t *testing.T) {
			entry := original
			entry.observed = time.Now().Add(-age)
			f.master.tasks.mu.Lock()
			f.master.tasks.rates[p.ID] = entry
			f.master.tasks.mu.Unlock()
			before := time.Since(*p.StartedAt)
			rows := []map[string]any{f.master.taskView(p), f.master.childView(p, c)}
			after := time.Since(*p.StartedAt)
			for _, row := range rows {
				average, hasAverage := row["averageSpeedBytesPerSecond"].(float64)
				if age > taskRateMaxAge {
					if row["currentSpeedBytesPerSecond"] != nil || hasAverage {
						t.Fatalf("expired task speeds remain visible: %+v", row)
					}
					continue
				}
				if row["currentSpeedBytesPerSecond"] != float64(1234) || !hasAverage || !averageWithin(average, float64(sample.InFlightBytes), before, after) {
					t.Fatalf("one task speed expired before the other: %+v", row)
				}
			}
			if _, fresh := f.master.tasks.progressSnapshot(p); fresh != (age < 3*time.Second) {
				t.Fatalf("file progress freshness changed at %s", age)
			}
		})
	}
	// A current byte sample cannot repair unknown accumulated execution time.
	f.master.tasks.mu.Lock()
	f.master.tasks.rates[p.ID] = original
	f.master.tasks.mu.Unlock()
	p.ActiveTime.Incomplete = true
	c.Record.ActiveTime.Incomplete = true
	for _, row := range []map[string]any{f.master.taskView(p), f.master.childView(p, c)} {
		if value, exists := row["averageSpeedBytesPerSecond"]; exists || row["durationIncomplete"] != true {
			t.Fatalf("incomplete timing produced an average: %v, %+v", value, row)
		}
	}
}

func TestLiveProgressAverageIsUnknownWhenSupportedSampleExpiresOrRefreshFails(t *testing.T) {
	f, p := progressMasterFixture(t, 1)
	c := assignProgressChild(t, f, p, 1, []transferstore.Object{{Key: "large", Size: 350 << 30}})
	var staleResponse atomic.Bool
	serveProgressAgent(t, f, c.Node, func(command agenttransport.Command) (any, error) {
		if command.Operation != "task_metrics" {
			return nil, fmt.Errorf("unexpected operation %s", command.Operation)
		}
		reply := progressMetrics(p, childProgressSample(c, 1, 50<<30))
		if staleResponse.Load() {
			reply.Generation++
		}
		return reply, nil
	})
	f.master.tasks.sampleRates(context.Background(), p)
	original, fresh := f.master.tasks.progressSnapshot(p)
	if !fresh || original.progress == nil {
		t.Fatal("initial live sample missing")
	}
	for _, test := range []struct {
		name   string
		change func(*taskRateCache)
	}{
		{"expired", func(entry *taskRateCache) { entry.observed = time.Now().Add(-11 * time.Second) }},
		{"invalid", func(entry *taskRateCache) { entry.valid = false }},
		{"unavailable projection", func(entry *taskRateCache) { entry.progress = nil }},
		{"generation changed", func(entry *taskRateCache) { entry.generation++ }},
	} {
		t.Run(test.name, func(t *testing.T) {
			entry := original
			test.change(&entry)
			f.master.tasks.mu.Lock()
			f.master.tasks.rates[p.ID] = entry
			f.master.tasks.mu.Unlock()
			for _, row := range []map[string]any{f.master.taskView(p), f.master.childView(p, c)} {
				if value, exists := row["averageSpeedBytesPerSecond"]; exists {
					t.Fatalf("unavailable sample displayed an average of %v", value)
				}
			}
		})
	}
	// Older Agents deliberately retain their completed-object average. A newer
	// Agent failing to refresh must not be mistaken for that older capability.
	f.master.tasks.mu.Lock()
	legacy := original
	legacy.progressSupported, legacy.progress = false, nil
	f.master.tasks.rates[p.ID] = legacy
	f.master.tasks.mu.Unlock()
	if got := f.master.taskView(p)["averageSpeedBytesPerSecond"]; got != float64(0) {
		t.Fatalf("legacy Agent average changed: %v", got)
	}
	original.attempted = time.Now().Add(-2 * time.Second)
	f.master.tasks.mu.Lock()
	f.master.tasks.rates[p.ID] = original
	f.master.tasks.mu.Unlock()
	staleResponse.Store(true)
	f.master.tasks.sampleRates(context.Background(), p)
	row := f.master.taskView(p)
	if value, exists := row["averageSpeedBytesPerSecond"]; exists {
		t.Fatalf("failed refresh reset supported progress to a misleading average of %v", value)
	}
}

func TestFailedMetricsRefreshRetainsKnownProgressCapability(t *testing.T) {
	f, p := progressMasterFixture(t, 2)
	c := assignProgressChild(t, f, p, 1, []transferstore.Object{{Key: "large", Size: 350 << 30}})
	var failRefresh atomic.Bool
	for index, node := range p.Spec.Nodes {
		serveProgressAgent(t, f, node, func(command agenttransport.Command) (any, error) {
			if command.Operation != "task_metrics" {
				return nil, fmt.Errorf("unexpected operation %s", command.Operation)
			}
			reply := progressMetrics(p)
			if index == 0 {
				reply.Progress = []execution.ChildProgress{childProgressSample(c, 1, 50<<30)}
			}
			if failRefresh.Load() {
				// Only a complete collection may establish legacy capability.
				// One peer omits progress, while the other sends a stale reply.
				reply.ProgressSupported = false
				if index == 1 {
					reply.Generation++
				}
			}
			return reply, nil
		})
	}
	f.master.tasks.sampleRates(context.Background(), p)
	original, fresh := f.master.tasks.rateSnapshot(p)
	if !fresh || !original.progressSupported || original.progress == nil {
		t.Fatal("initial supported sample missing")
	}
	original.attempted = time.Now().Add(-2 * time.Second)
	f.master.tasks.mu.Lock()
	f.master.tasks.rates[p.ID] = original
	f.master.tasks.mu.Unlock()
	failRefresh.Store(true)
	f.master.tasks.sampleRates(context.Background(), p)
	entry, fresh := f.master.tasks.rateSnapshot(p)
	if fresh || !entry.progressSupported {
		t.Fatalf("failed collection lost known progress capability: %+v", entry)
	}
	for _, row := range []map[string]any{f.master.taskView(p), f.master.childView(p, c)} {
		if value, exists := row["averageSpeedBytesPerSecond"]; exists || row["currentSpeedBytesPerSecond"] != nil {
			t.Fatalf("failed collection showed a misleading speed: %v, %+v", value, row)
		}
	}
}

type progressHTTPData struct {
	Supported     bool               `json:"supported"`
	Partial       bool               `json:"partial"`
	Items         []fileProgressView `json:"items"`
	Total         int                `json:"total"`
	HasMore       bool               `json:"hasMore"`
	BasisReported bool               `json:"basisReported"`
}

func getProgressHTTP(t *testing.T, f *agentHTTPFixture, p task.Parent, query string) (int, progressHTTPData) {
	t.Helper()
	status, body := request(t, f.http.Client(), "GET", fmt.Sprintf("%s/api/master/tasks/%d/progress%s", f.http.URL, p.ID, query), f.admin, nil)
	raw, err := json.Marshal(body["data"])
	if err != nil {
		t.Fatal(err)
	}
	var data progressHTTPData
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	return status, data
}

func TestLiveProgressHTTPBoundsDetailsWithoutWritingHistory(t *testing.T) {
	f, p := progressMasterFixture(t, 1)
	var objects []transferstore.Object
	var items []execution.ObjectProgress
	for i := range 128 {
		key := fmt.Sprintf("object-%03d", i)
		objects = append(objects, transferstore.Object{Key: key, Size: 1 << 30})
		items = append(items, execution.ObjectProgress{ItemID: key, SourceKey: key, DestinationKey: "copy/" + key, Size: 1 << 30, TransferredBytes: 1 << 29, Stage: "TRANSFERRING"})
	}
	c := assignProgressChild(t, f, p, 1, objects)
	sample := childProgressSample(c, 128, 128<<29)
	serveProgressAgent(t, f, c.Node, func(command agenttransport.Command) (any, error) {
		switch command.Operation {
		case "task_metrics":
			return progressMetrics(p, sample), nil
		case "task_progress":
			var input struct {
				ParentID   int64  `json:"parentId"`
				Generation uint64 `json:"generation"`
				ChildID    string `json:"childId"`
			}
			if err := json.Unmarshal(command.Payload, &input); err != nil {
				return nil, err
			}
			if input.ParentID != p.ID || input.Generation != p.Generation || input.ChildID != c.Job.ChildID {
				return nil, fmt.Errorf("wrong Agent progress request: %+v", input)
			}
			return fileProgressReply{Supported: true, Child: &sample, Items: items}, nil
		default:
			return nil, fmt.Errorf("unexpected operation %s", command.Operation)
		}
	})
	before, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		status, parent := getProgressHTTP(t, f, p, "")
		if status != 200 || !parent.Supported || parent.Partial || len(parent.Items) != 20 || parent.Total != 128 || !parent.HasMore {
			t.Fatal("parent preview was not bounded", status, parent)
		}
		status, child := getProgressHTTP(t, f, p, "?childNumber=1&generation=1")
		if status != 200 || child.Partial || len(child.Items) != 128 || child.Total != 128 || child.HasMore {
			t.Fatal("child detail omitted active objects", status, child)
		}
		if item := child.Items[127]; item.ChildTaskID != c.Job.ChildID || item.SubtaskNumber != 1 || item.ExecutionNodeLabel != c.Node.Address || item.TransferredBytes != 1<<29 {
			t.Fatalf("wrong progress or node identity: %+v", item)
		}
	}
	after, err := os.ReadFile(f.path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("viewing live progress wrote to the task database", err)
	}
	status, _ := request(t, f.http.Client(), "GET", fmt.Sprintf("%s/api/master/tasks/%d/progress", f.http.URL, p.ID), "", nil)
	if status != 401 {
		t.Fatalf("file paths were exposed without authentication: HTTP %d", status)
	}
}

func TestLiveProgressHTTPRejectsStaleRepliesAndConcurrentOwnershipChanges(t *testing.T) {
	for _, scenario := range []string{"old-generation-reply", "old-assignment-reply", "resume-during-rpc", "takeover-during-rpc", "oversized-reply"} {
		t.Run(scenario, func(t *testing.T) {
			f, p := progressMasterFixture(t, 2)
			c := assignProgressChild(t, f, p, 1, []transferstore.Object{{Key: "large", Size: 100}})
			sample := childProgressSample(c, 1, 50)
			for _, node := range p.Spec.Nodes {
				serveProgressAgent(t, f, node, func(command agenttransport.Command) (any, error) {
					if command.Operation == "task_metrics" {
						if node.ID == c.Node.ID {
							return progressMetrics(p, sample), nil
						}
						return progressMetrics(p), nil
					}
					if command.Operation != "task_progress" || node.ID != c.Node.ID {
						return nil, fmt.Errorf("unexpected progress command on %s: %s", node.ID, command.Operation)
					}
					replySample := sample
					files := []execution.ObjectProgress{{ItemID: "old-attempt", SourceKey: "private/old-key", Size: 100, TransferredBytes: 50, Stage: "TRANSFERRING"}}
					switch scenario {
					case "old-generation-reply":
						replySample.Generation++
					case "old-assignment-reply":
						replySample.Assignment++
					case "resume-during-rpc":
						if _, err := f.master.tasks.repo.Stop(p.ID); err != nil {
							return nil, err
						}
						if err := f.master.tasks.repo.Stopped(p.ID, p.Generation); err != nil {
							return nil, err
						}
						if _, err := f.master.tasks.repo.Resume(p.ID); err != nil {
							return nil, err
						}
					case "takeover-during-rpc":
						if _, err := f.master.tasks.repo.EnableFailover(p.ID, p.Generation, false); err != nil {
							return nil, err
						}
						if _, err := f.master.tasks.repo.BeginFailover(p.ID, p.Generation, c.Node.ID); err != nil {
							return nil, err
						}
						available := map[string]bool{}
						for _, candidate := range p.Spec.Nodes {
							available[candidate.ID] = candidate.ID != c.Node.ID
						}
						moved, _, err := f.master.tasks.repo.PrepareFailover(p.ID, p.Generation, c.Node.ID, available)
						if err != nil || len(moved) != 1 {
							return nil, fmt.Errorf("takeover fixture failed: moved %d: %w", len(moved), err)
						}
					case "oversized-reply":
						for i := 1; i < 129; i++ {
							file := files[0]
							file.ItemID = fmt.Sprint(i)
							files = append(files, file)
						}
					}
					return fileProgressReply{Supported: true, Child: &replySample, Items: files}, nil
				})
			}
			status, data := getProgressHTTP(t, f, p, "?generation=1")
			wantStatus := 200
			if scenario == "resume-during-rpc" {
				wantStatus = 409
			}
			if status != wantStatus || len(data.Items) != 0 {
				t.Fatalf("obsolete file progress escaped ownership fence: HTTP %d %+v", status, data)
			}
			if status == 200 && (data.Total != 0 || data.HasMore || !data.Partial) {
				t.Fatalf("rejected file progress left a stale total: %+v", data)
			}
		})
	}
}

// A node that does not answer task_metrics no longer voids what the others
// said: their children keep their speeds, progress and file lists, the task's
// progress becomes a lower bound that names the silent node, and only the
// task's own speed is unknown.
func TestSilentNodeLeavesOtherNodesProgressAndIsNamed(t *testing.T) {
	f, p := progressMasterFixture(t, 2)
	a := assignProgressChild(t, f, p, 1, []transferstore.Object{{Key: "a-large", Size: 100 << 30}})
	b := assignProgressChild(t, f, p, 2, []transferstore.Object{{Key: "b-large", Size: 100 << 30}})
	if a.Node.ID == b.Node.ID {
		t.Fatal("fixture assigned both children to one node")
	}
	sample := childProgressSample(a, 1, 40<<30)
	files := []execution.ObjectProgress{{ItemID: "a-large", SourceKey: "a-large", DestinationKey: "a-large", Size: 100 << 30, TransferredBytes: 40 << 30, Stage: "TRANSFERRING"}}
	for _, node := range p.Spec.Nodes {
		serveProgressAgent(t, f, node, func(command agenttransport.Command) (any, error) {
			if node.ID != a.Node.ID {
				// A reply for another generation does not count, as no
				// reply at all would after the node's timeout.
				reply := progressMetrics(p, childProgressSample(b, 1, 30<<30))
				reply.Generation++
				return reply, nil
			}
			switch command.Operation {
			case "task_metrics":
				reply := progressMetrics(p, sample)
				reply.BytesPerSecond, reply.Children = 1234, map[string]float64{a.Job.ChildID: 1234}
				return reply, nil
			case "task_progress":
				return fileProgressReply{Supported: true, Child: &sample, Items: files}, nil
			}
			return nil, fmt.Errorf("unexpected operation %s", command.Operation)
		})
	}
	f.master.tasks.sampleRates(context.Background(), p)
	p, err := f.master.tasks.repo.Get(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	names := func(value any) []string {
		var labels []string
		nodes, _ := value.([]map[string]any)
		for _, node := range nodes {
			labels = append(labels, fmt.Sprint(node["executionNodeIp"]))
		}
		return labels
	}
	silent := b.Node.Address
	parent := f.master.taskView(p)
	if parent["liveProgress"] != "PARTIAL" || parent["transferredBytes"] != int64(40<<30) || parent["currentSpeedBytesPerSecond"] != nil || fmt.Sprint(names(parent["unreportedNodes"])) != "["+silent+"]" {
		t.Fatalf("task progress: %v %v %v %v", parent["liveProgress"], parent["transferredBytes"], parent["currentSpeedBytesPerSecond"], parent["unreportedNodes"])
	}
	if value, exists := parent["averageSpeedBytesPerSecond"]; exists {
		t.Fatalf("the task's average left out a node: %v", value)
	}
	healthy := f.master.childView(p, a)
	if _, average := healthy["averageSpeedBytesPerSecond"].(float64); healthy["liveProgress"] != "LIVE" || healthy["transferredBytes"] != int64(40<<30) || healthy["currentSpeedBytesPerSecond"] != float64(1234) || !average || healthy["unreportedNodes"] != nil {
		t.Fatalf("a child on a reporting node lost its data: %+v", healthy)
	}
	quiet := f.master.childView(p, b)
	if quiet["liveProgress"] != "STALE" || quiet["currentSpeedBytesPerSecond"] != nil || fmt.Sprint(names(quiet["unreportedNodes"])) != "["+silent+"]" {
		t.Fatalf("a child on the silent node: %+v", quiet)
	}
	progress := func(query string) map[string]any {
		t.Helper()
		status, body := request(t, f.http.Client(), "GET", fmt.Sprintf("%s/api/master/tasks/%d/progress%s", f.http.URL, p.ID, query), f.admin, nil)
		if status != 200 {
			t.Fatal(status, body)
		}
		return body["data"].(map[string]any)
	}
	unreported := func(data map[string]any) string {
		var labels []string
		for _, node := range data["unreportedNodes"].([]any) {
			labels = append(labels, fmt.Sprint(node.(map[string]any)["executionNodeIp"]))
		}
		return fmt.Sprint(labels)
	}
	if data := progress(fmt.Sprintf("?childNumber=%d", a.Job.Number)); data["partial"] != false || len(data["items"].([]any)) != 1 || data["unreportedNodes"] != nil {
		t.Fatalf("files of a child on a reporting node: %+v", data)
	}
	if data := progress(fmt.Sprintf("?childNumber=%d", b.Job.Number)); data["partial"] != true || len(data["items"].([]any)) != 0 || unreported(data) != "["+silent+"]" {
		t.Fatalf("files of a child on the silent node: %+v", data)
	}
	if data := progress(""); data["partial"] != true || len(data["items"].([]any)) != 1 || unreported(data) != "["+silent+"]" {
		t.Fatalf("files of the task: %+v", data)
	}
}

// An Agent's optional file fields are checked one by one: an unknown phase or
// basis is dropped, and source reads outside the object are not shown, while
// the row itself stays.
func TestFileProgressValidatesPhaseAndBytes(t *testing.T) {
	f, p := progressMasterFixture(t, 1)
	objects := []transferstore.Object{{Key: "a", Size: 100}, {Key: "b", Size: 100}, {Key: "c", Size: 100}, {Key: "d", Size: 100}}
	c := assignProgressChild(t, f, p, 1, objects)
	sample := childProgressSample(c, 4, 200)
	items := []execution.ObjectProgress{
		{ItemID: "a", SourceKey: "a", Size: 100, TransferredBytes: 50, Stage: "TRANSFERRING", ReadBytes: 80, Phase: execution.PhaseRetryWait, Basis: execution.BasisTarget},
		{ItemID: "b", SourceKey: "b", Size: 100, TransferredBytes: 50, Stage: "TRANSFERRING", ReadBytes: 101, Phase: "VERIFYING", Basis: "NETWORK"},
		{ItemID: "c", SourceKey: "c", Size: 100, TransferredBytes: 100, Stage: "FINALIZING", ReadBytes: -1},
		{ItemID: "d", SourceKey: "d", Size: 100, Stage: "TRANSFERRING", Phase: execution.PhaseUploadBuffer, Basis: execution.BasisSource},
	}
	serveProgressAgent(t, f, c.Node, func(command agenttransport.Command) (any, error) {
		switch command.Operation {
		case "task_metrics":
			return progressMetrics(p, sample), nil
		case "task_progress":
			return fileProgressReply{Supported: true, Child: &sample, Items: items}, nil
		}
		return nil, fmt.Errorf("unexpected operation %s", command.Operation)
	})
	status, data := getProgressHTTP(t, f, p, "?childNumber=1&generation=1")
	if status != 200 || data.Partial || len(data.Items) != 4 {
		t.Fatalf("rows dropped: %d %+v", status, data)
	}
	// Files keep the basis their Agent reported, so a client can tell an
	// older Agent's file (none) from one an older Master passed on.
	if !data.BasisReported {
		t.Fatal("the reply does not say it reports each file's basis")
	}
	want := []struct {
		read         int64
		phase, basis string
	}{
		{80, execution.PhaseRetryWait, execution.BasisTarget},
		{0, "", ""},
		{0, "", ""},
		{0, execution.PhaseUploadBuffer, execution.BasisSource},
	}
	for i, item := range data.Items {
		if item.ReadBytes != want[i].read || item.Phase != want[i].phase || item.Basis != want[i].basis || item.TransferredBytes != items[i].TransferredBytes || item.Stage != items[i].Stage {
			t.Fatalf("row %d: %+v, want %+v", i, item.ObjectProgress, want[i])
		}
	}
}

// transferBasis says what the current speed and live bytes count: TARGET
// when every node counts bytes sent to the destination, SOURCE when every
// node is an older Agent counting source reads, MIXED otherwise. A child's
// basis is its node's; without a fresh sample there is none.
func TestTransferBasisMixed(t *testing.T) {
	f, p := progressMasterFixture(t, 2)
	children := []task.Child{
		assignProgressChild(t, f, p, 1, []transferstore.Object{{Key: "a", Size: 100}}),
		assignProgressChild(t, f, p, 2, []transferstore.Object{{Key: "b", Size: 100}}),
	}
	var bases [2]atomic.Value
	for i, node := range p.Spec.Nodes {
		bases[i].Store("")
		serveProgressAgent(t, f, node, func(command agenttransport.Command) (any, error) {
			if command.Operation != "task_metrics" {
				return nil, fmt.Errorf("unexpected operation %s", command.Operation)
			}
			metrics := progressMetrics(p)
			metrics.Basis = bases[i].Load().(string)
			return metrics, nil
		})
	}
	nodeBasis := func(node task.Node) string {
		if node.ID == p.Spec.Nodes[0].ID {
			return bases[0].Load().(string)
		}
		return bases[1].Load().(string)
	}
	for _, tc := range []struct{ first, second, want string }{
		{execution.BasisTarget, "", "MIXED"},
		{execution.BasisTarget, execution.BasisTarget, execution.BasisTarget},
		{"", "", execution.BasisSource},
	} {
		bases[0].Store(tc.first)
		bases[1].Store(tc.second)
		f.master.tasks.mu.Lock()
		delete(f.master.tasks.rates, p.ID)
		f.master.tasks.mu.Unlock()
		f.master.tasks.sampleRates(context.Background(), p)
		exported := f.master.taskView(p)
		if got := exported["transferBasis"]; got != tc.want {
			t.Fatalf("%+v: task basis %v", tc, got)
		}
		// Export JSON saves the row as it is; importing it starts afresh.
		encoded, _ := json.Marshal([]any{exported})
		response := httptest.NewRecorder()
		if _, ok := readTaskRows(response, httptest.NewRequest("POST", "/api/master/import", bytes.NewReader(encoded))); !ok {
			t.Fatalf("%+v: exported running task not importable: %s", tc, response.Body.String())
		}
		for _, c := range children {
			want := execution.BasisSource
			if nodeBasis(c.Node) == execution.BasisTarget {
				want = execution.BasisTarget
			}
			if got := f.master.childView(p, c)["transferBasis"]; got != want {
				t.Fatalf("%+v: child %s on %s basis %v, want %s", tc, c.Job.ChildID, c.Node.ID, got, want)
			}
		}
	}
	// A stale sample and an ended task show no basis, as they show no speed.
	f.master.tasks.mu.Lock()
	entry := f.master.tasks.rates[p.ID]
	entry.observed = time.Now().Add(-taskRateMaxAge - time.Second)
	f.master.tasks.rates[p.ID] = entry
	f.master.tasks.mu.Unlock()
	if row := f.master.taskView(p); row["transferBasis"] != nil || row["currentSpeedBytesPerSecond"] != nil {
		t.Fatalf("stale sample: %v %v", row["transferBasis"], row["currentSpeedBytesPerSecond"])
	}
	p.Status = "STOPPED"
	if row := f.master.taskView(p); row["transferBasis"] != nil {
		t.Fatalf("ended task kept a basis: %v", row["transferBasis"])
	}
}
