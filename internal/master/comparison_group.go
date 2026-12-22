package master

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/MoonWX/oss-transfer/internal/cluster"
	"github.com/MoonWX/oss-transfer/internal/comparison"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/task"
)

// Keep the most recent run per source task. The active index is committed
// together with it and is empty when no group needs background work.
// Individual results remain in the ordinary Agent history.
const comparisonGroups = "comparison-groups"

type comparisonGroup struct {
	ID       string           `json:"id"`
	TaskID   int64            `json:"taskId"`
	Token    string           `json:"token"`
	Mode     string           `json:"mode"`
	Checkers int              `json:"checkers,omitempty"`
	Active   bool             `json:"active"`
	Parts    []comparisonPart `json:"parts"`
}

type comparisonPart struct {
	TaskID     int64  `json:"taskId"`
	Node       string `json:"node,omitempty"`
	ID         string `json:"id,omitempty"`
	Status     string `json:"status"`
	Reason     string `json:"reason,omitempty"`
	Compared   int64  `json:"compared"`
	Matched    int64  `json:"matched"`
	Unverified bool   `json:"unverified,omitempty"`
	// When delivery was uncertain a retry may only query the existing ID.
	Probe bool `json:"probe,omitempty"`
}

type groupInput struct {
	Token    string           `json:"token"`
	Mode     string           `json:"mode"`
	Checkers int              `json:"checkers"`
	Nodes    map[int64]string `json:"nodes"`
	Retry    int64            `json:"retryTaskId"`
	Previous string           `json:"previous"`
}

func groupKey(id int64) string { return strconv.FormatInt(id, 10) }

func saveGroup(tx *state.Tx, g comparisonGroup) error {
	k := groupKey(g.TaskID)
	if err := tx.Put(comparisonGroups, k, g); err != nil {
		return err
	}
	if !g.Active {
		return tx.Delete(comparisonGroups, "active/"+k)
	}
	return tx.Put(comparisonGroups, "active/"+k, g.TaskID)
}

func (c *comparisonAPI) group(id int64) (g comparisonGroup, err error) {
	err = c.server.store.View(func(tx *state.Tx) error {
		_, e := tx.Get(comparisonGroups, groupKey(id), &g)
		return e
	})
	return
}

func (c *comparisonAPI) readGroup(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	p, err := c.server.tasks.repo.Get(id)
	if err != nil || p.Purged || p.Deleted {
		fail(w, 404, "Task not found")
		return
	}
	// Deleting or expiring an individual result invalidates its row. Do not
	// persist this projection over a concurrent progress update.
	var g comparisonGroup
	err = c.server.store.View(func(tx *state.Tx) error {
		if _, e := tx.Get(comparisonGroups, groupKey(id), &g); e != nil {
			return e
		}
		for i := range g.Parts {
			part := &g.Parts[i]
			if part.ID == "" || part.Status == "PENDING" || part.Status == "RUNNING" {
				continue
			}
			ok, e := tx.Get(comparisonAssignmentsBucket, part.ID, &struct{}{})
			if e != nil {
				return e
			}
			if !ok {
				part.Probe = false
				part.unavailable("UNAVAILABLE")
			}
		}
		return nil
	})
	if err != nil {
		fail(w, 500, "Cannot read task")
		return
	}
	if g.ID == "" {
		writeJSON(w, 200, map[string]any{"success": true, "data": nil})
		return
	}
	writeJSON(w, 200, map[string]any{"success": true, "data": g})
}

func (c *comparisonAPI) startGroup(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	var in groupInput
	if !readLimitedJSON(w, r, &in, 1<<20) {
		return
	}
	tree, ok := c.scopeTree(w, id)
	if !ok {
		return
	}
	plan, err := c.planGroup(r.Context(), tree)
	if err != nil || in.Token != plan.Token || tree[0].ID != id {
		fail(w, 409, "The comparison plan changed. Refresh and try again")
		return
	}
	if in.Checkers < 0 || in.Checkers > comparison.MaxCheckers || in.Mode != comparison.SizeOnly && in.Mode != "content" && in.Mode != "metadata" {
		fail(w, 400, "invalid comparison request")
		return
	}
	prev, err := c.group(id)
	if err != nil {
		fail(w, 500, "Cannot read task")
		return
	}
	if prev.Active || in.Previous != prev.ID || in.Retry != 0 && (prev.ID == "" || prev.Token != plan.Token || prev.Mode != in.Mode || prev.Checkers != in.Checkers || len(plan.Targets) != len(prev.Parts)) {
		fail(w, 409, "The comparison plan changed. Refresh and try again")
		return
	}
	runID, err := comparisonID()
	if err != nil {
		fail(w, 500, "Cannot create comparison")
		return
	}
	g := comparisonGroup{ID: runID, TaskID: id, Token: plan.Token, Mode: in.Mode, Checkers: in.Checkers}
	foundRetry := false
	for i, t := range plan.Targets {
		if in.Retry != 0 && in.Retry != t.TaskID {
			g.Parts = append(g.Parts, prev.Parts[i])
			continue
		}
		if in.Retry != 0 {
			foundRetry = true
		}
		part := comparisonPart{TaskID: t.TaskID, Status: "PENDING", Node: in.Nodes[t.TaskID]}
		delete(in.Nodes, t.TaskID)
		if t.Expected == 0 {
			part.Status = "EMPTY"
			g.Parts = append(g.Parts, part)
			continue
		}
		if t.Bucket == "" {
			if in.Mode == "metadata" {
				fail(w, 400, "Metadata comparison requires two storage buckets")
				return
			}
			if part.Node == "" && len(t.Nodes) == 1 && !t.Unchecked && !t.Nodes[0].Unverified {
				part.Node = t.Nodes[0].ID
			}
			if part.Node != "" {
				n := slices.IndexFunc(t.Nodes, func(b comparisonBinding) bool { return b.ID == part.Node })
				if n < 0 {
					fail(w, 400, "Choose a node bound to this task")
					return
				}
				part.Unverified = t.Unchecked || t.Nodes[n].Unverified
			} else if len(t.Nodes) > 0 {
				// A completely offline destination must not prevent other parts.
				online, e := c.server.onlineAgents()
				if e != nil {
					fail(w, 500, "Cannot read Agent state")
					return
				}
				markComparisonNodes(t.Nodes, online)
				if slices.ContainsFunc(t.Nodes, func(b comparisonBinding) bool { return b.Available }) {
					fail(w, 400, "Choose an execution node for the local directory")
					return
				}
			}
		} else if part.Node != "" {
			fail(w, 400, "invalid comparison request")
			return
		}
		if in.Retry != 0 && prev.Parts[i].Probe {
			part = prev.Parts[i]
			part.Status, part.Reason = "RUNNING", ""
		} else {
			part.ID, err = comparisonID()
			if err != nil {
				fail(w, 500, "Cannot create comparison")
				return
			}
		}
		g.Parts = append(g.Parts, part)
		g.Active = true
	}
	if !g.Active || len(in.Nodes) > 0 || in.Retry != 0 && !foundRetry {
		fail(w, 400, "invalid comparison request")
		return
	}
	err = c.server.store.Update(func(tx *state.Tx) error {
		var current comparisonGroup
		if _, e := tx.Get(comparisonGroups, groupKey(id), &current); e != nil {
			return e
		}
		if current.ID != prev.ID || current.Active {
			return task.ErrConflict
		}
		return saveGroup(tx, g)
	})
	if errors.Is(err, task.ErrConflict) {
		fail(w, 409, "The comparison plan changed. Refresh and try again")
		return
	}
	if err != nil {
		fail(w, 500, "Cannot save comparison")
		return
	}
	c.wakeGroups()
	writeJSON(w, 202, map[string]any{"success": true, "data": g})
}

func (c *comparisonAPI) wakeGroups() {
	select {
	case c.groupWake <- struct{}{}:
	default:
	}
}

// One target at a time per group. This also works when several destinations
// share the same Agent, which accepts just one running comparison. Different
// groups can run concurrently. Nothing polls the database while idle.
func (c *comparisonAPI) groupLoop(ctx context.Context) {
	// Do not make other groups wait for a slow inventory sync. The queue
	// contains each source task at most once, including in-flight work.
	const workers = 4
	type result struct {
		id      int64
		advance bool
	}
	done := make(chan result, workers)
	var wg sync.WaitGroup
	defer wg.Wait()
	queued := make(map[int64]bool)
	var ready []int64
	var poll <-chan time.Time
	scan := true
	for ctx.Err() == nil {
		if scan {
			scan = false
			err := c.server.store.View(func(tx *state.Tx) error {
				return tx.Scan(comparisonGroups, "active/", "", int(^uint(0)>>1), func(_ string, raw json.RawMessage) error {
					var id int64
					if err := json.Unmarshal(raw, &id); err != nil {
						return err
					}
					if !queued[id] {
						queued[id] = true
						ready = append(ready, id)
					}
					return nil
				})
			})
			if err != nil {
				log.Printf("read comparison groups: %v", err)
			}
			if poll == nil && (len(queued) > 0 || err != nil) {
				poll = time.After(2 * time.Second)
			}
		}
		for len(ready) > 0 && len(queued)-len(ready) < workers {
			id := ready[0]
			ready = ready[1:]
			wg.Go(func() {
				advance, err := c.stepGroup(ctx, id)
				if err != nil && ctx.Err() == nil {
					log.Printf("advance comparison group %d: %v", id, err)
				}
				done <- result{id, advance}
			})
		}
		select {
		case <-ctx.Done():
			return
		case <-c.groupWake:
			scan = true
		case <-poll:
			scan, poll = true, nil
		case r := <-done:
			if r.advance {
				ready = append(ready, r.id)
			} else {
				delete(queued, r.id)
			}
		}
	}
}

// Advance immediately after a transition. Once a comparison is running,
// unchanged progress waits for the next poll and never writes to disk.
func (c *comparisonAPI) stepGroup(ctx context.Context, id int64) (bool, error) {
	g, err := c.group(id)
	if err != nil || !g.Active {
		return false, err
	}
	i := slices.IndexFunc(g.Parts, func(p comparisonPart) bool { return p.Status == "PENDING" || p.Status == "RUNNING" })
	if i < 0 {
		return false, task.ErrConflict
	}
	part := &g.Parts[i]
	old := *part
	if part.Status == "RUNNING" {
		c.pollPart(ctx, part)
	} else {
		c.launchPart(ctx, &g, i)
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if old == *part {
		return false, nil
	}
	g.Active = slices.ContainsFunc(g.Parts, func(p comparisonPart) bool { return p.Status == "PENDING" || p.Status == "RUNNING" })
	// No HTTP handler may replace an active group and the loop has exactly
	// one worker for this root. Do not write on every progress poll.
	if err = c.server.store.Update(func(tx *state.Tx) error { return saveGroup(tx, g) }); err != nil {
		return false, err
	}
	return g.Active, nil
}

func (p *comparisonPart) unavailable(reason string) {
	p.Status, p.Reason = "UNVERIFIED", reason
	p.Compared, p.Matched = 0, 0
	if !p.Probe {
		p.ID = ""
	}
}

func (p *comparisonPart) observe(progress comparison.Progress) {
	if progress.ID != p.ID || progress.Selection == nil || progress.Selection.Partition == nil || progress.Selection.Partition.TargetTaskID != p.TaskID {
		p.unavailable("UNKNOWN")
		return
	}
	switch progress.Status {
	case comparison.StateRunning, comparison.StateCanceling:
		p.Status, p.Reason = "RUNNING", ""
	case comparison.StateCompleted:
		p.Status, p.Reason = "COMPLETED", ""
		p.Compared, p.Matched = progress.Compared, progress.Matched
		differences := progress.Different + progress.Missing + progress.Extra + progress.BothMissing + progress.ETagMismatch
		if progress.Errors != 0 || progress.Changed != 0 || progress.Compared != progress.Selection.Partition.Expected ||
			progress.Matched < 0 || progress.Matched > progress.Compared || progress.Compared-progress.Matched != differences {
			p.Status, p.Reason = "UNVERIFIED", "INCOMPLETE"
		}
		p.Probe = false
	case comparison.StateFailed, comparison.StateCanceled, comparison.StateInterrupted:
		p.Status, p.Reason, p.Probe = "UNVERIFIED", "STOPPED", false
	default:
		p.unavailable("UNKNOWN")
	}
}

func (c *comparisonAPI) pollPart(ctx context.Context, part *comparisonPart) {
	_, node, err := c.comparisonNode(part.ID)
	if errors.Is(err, comparison.ErrNotFound) || errors.Is(err, errComparisonNodeRemoved) {
		part.Probe = false
		part.unavailable("UNAVAILABLE")
		return
	}
	online := false
	if err == nil {
		online, err = c.comparisonOnline(node)
	}
	if err != nil || !online {
		part.unavailable("OFFLINE")
		return
	}
	protocol := comparison.PartitionProtocol
	page, err := c.fetchComparisonRows(ctx, node.Session(), &protocol, comparison.RowsQuery{ID: part.ID, Limit: 1}, comparisonCallTimeout)
	if err != nil {
		if comparisonGone(err) {
			part.Probe = false
			part.unavailable("UNAVAILABLE")
		} else {
			part.unavailable("UNKNOWN")
		}
		return
	}
	part.observe(page.Progress)
}

func (c *comparisonAPI) launchPart(ctx context.Context, g *comparisonGroup, i int) {
	p := &g.Parts[i]
	var assigned bool
	err := c.server.store.View(func(tx *state.Tx) error {
		var a comparisonAssignment
		var e error
		assigned, e = tx.Get(comparisonAssignmentsBucket, p.ID, &a)
		return e
	})
	if err != nil {
		p.unavailable("UNKNOWN")
		return
	}
	// Recovery after a Master restart or a lost commit. Never reassign an
	// admitted request just because the response did not reach the Master.
	if assigned {
		p.Probe = true
		c.pollPart(ctx, p)
		return
	}
	tree, err := c.server.tasks.repo.ComparisonTree(g.TaskID)
	if err != nil {
		p.unavailable("STALE")
		return
	}
	plan, err := c.planGroup(ctx, tree)
	if err != nil || plan.Token != g.Token || i >= len(tree) || tree[i].ID != p.TaskID {
		p.unavailable("STALE")
		return
	}
	target := plan.Targets[i]
	request, err := plan.request(tree[i], target, *p, g.Mode, g.Checkers)
	if err != nil {
		p.unavailable("STORAGE")
		return
	}
	online, err := c.server.onlineAgents()
	if err != nil || target.Bucket == "" && p.Node == "" {
		p.unavailable("OFFLINE")
		return
	}
	input := comparisonInput{Node: p.Node, TaskID: &g.TaskID}
	candidates, err := input.candidates(&request, target.Nodes, online)
	if err != nil || len(candidates) == 0 {
		p.unavailable("OFFLINE")
		return
	}
	if !comparisonRootSafe(request) || comparison.Validate(request) != nil {
		p.unavailable("STALE")
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	out := c.admit(callCtx, request, candidates, plan.snapshot, func(node cluster.Member) error {
		sync := func(m comparison.Manifest) error {
			for callCtx.Err() == nil {
				done, err := c.server.tasks.syncInventoryTo(callCtx, m.ID, m.TaskID, node.Session())
				if err != nil || done {
					return err
				}
			}
			return callCtx.Err()
		}
		if target.partition.Include != nil {
			if err := sync(*target.partition.Include); err != nil {
				return err
			}
		}
		for _, m := range target.partition.Exclude {
			if err := sync(m); err != nil {
				return err
			}
		}
		return nil
	})
	switch {
	case out.progress != nil:
		p.Probe = true
		p.observe(*out.progress)
	case out.uncertain != nil:
		p.Probe, p.Status = true, "RUNNING"
	case out.refused != nil && len(out.refused.outdated) > 0:
		p.unavailable("UPGRADE")
	case out.refused != nil && len(out.refused.busy) > 0:
		p.unavailable("BUSY")
	case out.refused != nil && len(out.refused.failed) > 0:
		p.unavailable("STORAGE")
	default:
		p.unavailable("UNAVAILABLE")
	}
}
