package master

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/storageconfig"
	"github.com/MoonWX/oss-transfer/internal/task"
)

// Limit both user input and the expansion of recovery trees. An invalid
// tree is never truncated to fit the batch.
const maxComparisonBatch = 1024
const comparisonBatches = "comparison-batches"
const recentComparisonBatches = 30
const comparisonPlanChanged = "The comparison plan changed. Refresh and try again"

type batchComparisonInput struct {
	TaskIDs  []int64          `json:"taskIds"`
	Token    string           `json:"token"`
	Mode     string           `json:"mode"`
	OneWay   bool             `json:"oneWay"`
	Checkers int              `json:"checkers"`
	Nodes    map[int64]string `json:"nodes"`
}

type comparisonBatchItem struct {
	TaskID            int64              `json:"taskId"`
	SourceKind        string             `json:"sourceKind"`
	SourceBucket      string             `json:"sourceBucket,omitempty"`
	SourcePrefix      string             `json:"sourcePrefix,omitempty"`
	DestinationPrefix string             `json:"destPrefix,omitempty"`
	Scope             string             `json:"scope"`
	Targets           []comparisonTarget `json:"targets"`
	plan              comparisonPlan
	previous          string
}

type skippedComparison struct {
	TaskID int64  `json:"taskId"`
	Reason string `json:"reason"`
}

type comparisonBatchPlan struct {
	Token   string                `json:"token"`
	Items   []comparisonBatchItem `json:"items"`
	Skipped []skippedComparison   `json:"skipped,omitempty"`
}

var errComparisonBatchLimit = errors.New("Too many tasks or destinations for one comparison")

// Resolve the whole selection again on submission. In particular a selected
// child and its original task (in any order, on any page) are one allocation.
func (c *comparisonAPI) planBatch(ctx context.Context, ids []int64) (comparisonBatchPlan, error) {
	result := comparisonBatchPlan{Items: []comparisonBatchItem{}}
	if len(ids) > maxComparisonBatch {
		return result, errComparisonBatchLimit
	}
	slices.Sort(ids)
	if len(ids) == 0 || ids[0] <= 0 {
		return result, task.ErrConflict
	}
	online, err := c.server.onlineAgents()
	if err != nil {
		return result, err
	}
	snapshot, err := storageconfig.NewMaster(c.server.store).Snapshot()
	if err != nil {
		return result, err
	}
	seen := make(map[int64]bool)
	var versions []string
	total := 0
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		skip := func(reason string) {
			result.Skipped = append(result.Skipped, skippedComparison{TaskID: id, Reason: reason})
		}
		tree, err := c.server.tasks.repo.ComparisonTree(id)
		if err != nil {
			switch {
			case errors.Is(err, task.ErrNotFound):
				skip("UNAVAILABLE")
			case errors.Is(err, task.ErrConflict):
				skip("STALE")
			default:
				return result, err
			}
			continue
		}
		root := tree[0]
		for _, p := range tree {
			seen[p.ID] = true
		}
		if len(tree) == 1 && root.Status != "COMPLETED" && !(root.Status == "PARTIAL_FAILED" && root.ScanComplete) {
			skip("UNFINISHED")
			continue
		}
		if _, err := comparisonDefinition(root); err != nil {
			skip("UNSUPPORTED")
			continue
		}
		prev, err := c.group(root.ID)
		if err != nil {
			return result, err
		}
		if prev.Active {
			skip("ACTIVE")
			continue
		}
		plan, err := c.planWithSnapshot(ctx, tree, snapshot)
		if err != nil {
			skip("STALE")
			continue
		}
		total += len(plan.Targets)
		if total > maxComparisonBatch {
			return result, errComparisonBatchLimit
		}
		// No URLs, credentials or manifests in the preview or the batch log.
		plan.base = plan.base.Summary()
		usable := false
		for _, t := range plan.Targets {
			markComparisonNodes(t.Nodes, online)
			if len(tree) > 1 && t.Expected == 0 {
				continue
			}
			local := t.Bucket == "" || plan.base.Source.Kind == "LOCAL"
			if !local && len(online) > 0 || local && slices.ContainsFunc(t.Nodes, func(b comparisonBinding) bool { return b.Available }) {
				usable = true
			}
		}
		if !usable {
			skip("OFFLINE")
			continue
		}
		versions = append(versions, plan.Token, prev.ID)
		result.Items = append(result.Items, comparisonBatchItem{
			TaskID: root.ID, SourceKind: plan.base.Source.Kind, SourceBucket: comparisonBucket(plan.base.Source), SourcePrefix: plan.base.SourcePrefix,
			DestinationPrefix: plan.base.DestinationPrefix, Scope: plan.base.PublicScope(), Targets: plan.Targets, plan: plan, previous: prev.ID,
		})
	}
	result.Token = inventoryDigest([]any{result.Items, result.Skipped, versions})
	return result, nil
}

func (c *comparisonAPI) comparisonBatchPlan(w http.ResponseWriter, r *http.Request, ids []int64) (comparisonBatchPlan, bool) {
	w.Header().Set("Cache-Control", "no-store")
	plan, err := c.planBatch(r.Context(), ids)
	switch {
	case err == nil:
		return plan, true
	case errors.Is(err, errComparisonBatchLimit):
		fail(w, 400, err.Error())
	case errors.Is(err, task.ErrConflict):
		fail(w, 400, "invalid comparison request")
	default:
		fail(w, 500, "Cannot read task")
	}
	return plan, false
}

func (c *comparisonAPI) previewBatch(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TaskIDs []int64 `json:"taskIds"`
	}
	if !readLimitedJSON(w, r, &in, 1<<16) {
		return
	}
	plan, ok := c.comparisonBatchPlan(w, r, in.TaskIDs)
	if !ok {
		return
	}
	writeJSON(w, 200, map[string]any{"success": true, "data": plan})
}

func (c *comparisonAPI) startBatch(w http.ResponseWriter, r *http.Request) {
	var in batchComparisonInput
	if !readLimitedJSON(w, r, &in, 1<<20) {
		return
	}
	if !validComparisonSettings(in.Mode, in.Checkers) {
		fail(w, 400, "invalid comparison request")
		return
	}
	plan, ok := c.comparisonBatchPlan(w, r, in.TaskIDs)
	if !ok {
		return
	}
	if plan.Token != in.Token || len(plan.Items) == 0 {
		fail(w, 409, comparisonPlanChanged)
		return
	}
	id, err := comparisonID()
	if err != nil {
		fail(w, 500, "Cannot create comparison")
		return
	}
	batch := comparisonBatch{ID: id, StartedAt: c.now().UTC(), Mode: in.Mode, Tasks: len(plan.Items)}
	groups := make([]comparisonGroup, 0, batch.Tasks)
	for _, item := range plan.Items {
		nodes := make(map[int64]string)
		for _, t := range item.Targets {
			if n, found := in.Nodes[t.TaskID]; found {
				if !slices.ContainsFunc(t.Nodes, func(b comparisonBinding) bool { return b.ID == n && b.Available }) {
					fail(w, 400, "Choose a node bound to this task")
					return
				}
				nodes[t.TaskID] = n
				delete(in.Nodes, t.TaskID)
			}
		}
		g, ok := c.prepareGroup(w, item.plan, comparisonGroup{}, groupInput{Mode: in.Mode, Checkers: in.Checkers, Nodes: nodes})
		if !ok {
			return
		}
		g.BatchID, g.OneWay = id, in.OneWay
		for i, t := range item.Targets {
			p := &g.Parts[i]
			root := t.Bucket
			if root == "" {
				for _, b := range t.Nodes {
					if b.ID == p.Node {
						root = b.Root
						break
					}
				}
			}
			if root != "" {
				p.Destination = root
				if item.DestinationPrefix != "" {
					p.Destination = strings.TrimSuffix(root, "/") + "/" + item.DestinationPrefix
				}
			}
			if p.Status != "EMPTY" {
				batch.Targets++
			}
		}
		groups = append(groups, g)
	}
	if len(in.Nodes) > 0 {
		fail(w, 400, "invalid comparison request")
		return
	}
	// The preview covers the last run of *each* selected root. A competing
	// submission cannot replace it halfway or enqueue only part of the batch.
	err = c.server.store.Update(func(tx *state.Tx) error {
		for i, g := range groups {
			if err := insertGroup(tx, g, plan.Items[i].previous); err != nil {
				return err
			}
		}
		return storeBatch(tx, batch)
	})
	if errors.Is(err, task.ErrConflict) {
		fail(w, 409, comparisonPlanChanged)
		return
	}
	if err != nil {
		fail(w, 500, "Cannot save comparison")
		return
	}
	c.wakeGroups()
	writeJSON(w, 202, map[string]any{"success": true, "data": batch})
}

type comparisonBatch struct {
	ID        string    `json:"id"`
	StartedAt time.Time `json:"startedAt"`
	Mode      string    `json:"mode"`
	Tasks     int       `json:"tasks"`
	Targets   int       `json:"targets"`
	Stopped   bool      `json:"stopped,omitempty"`
}

func batchPartKey(id string, root int64) string { return fmt.Sprintf("%s/%020d", id, root) }
func batchIndex(tx *state.Tx) (batches []comparisonBatch, err error) {
	_, err = tx.Get(comparisonBatches, "recent", &batches)
	return
}

// Only retain small summaries. Expiring a batch never deletes a comparison
// from its Agent or hides a group that is still waiting to run.
func storeBatch(tx *state.Tx, b comparisonBatch) error {
	old, err := batchIndex(tx)
	if err != nil {
		return err
	}
	next := []comparisonBatch{b}
	for _, prior := range old {
		if len(next) >= recentComparisonBatches {
			var keys []string
			active := false
			err = tx.Scan(comparisonBatches, prior.ID+"/", "", maxComparisonBatch, func(k string, raw json.RawMessage) error {
				var g struct {
					Active bool `json:"active"`
				}
				if err := json.Unmarshal(raw, &g); err != nil {
					return err
				}
				active = active || g.Active
				keys = append(keys, k)
				return nil
			})
			if err != nil {
				return err
			}
			if !active {
				for _, k := range keys {
					if err := tx.Delete(comparisonBatches, k); err != nil {
						return err
					}
				}
				if err := tx.Delete(comparisonBatches, "stop/"+prior.ID); err != nil {
					return err
				}
				continue
			}
		}
		next = append(next, prior)
	}
	return tx.Put(comparisonBatches, "recent", next)
}

func (c *comparisonAPI) readBatch(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id := r.PathValue("id")
	var batch comparisonBatch
	var groups []comparisonGroup
	online, err := c.server.onlineAgents()
	if err != nil {
		fail(w, 500, "Cannot read Agent state")
		return
	}
	members := make(map[string]string, len(online))
	for _, member := range online {
		members[member.ID] = member.EnrollmentID
	}
	err = c.server.store.View(func(tx *state.Tx) error {
		all, err := batchIndex(tx)
		if err != nil {
			return err
		}
		for _, b := range all {
			if b.ID == id {
				batch = b
				break
			}
		}
		if batch.ID == "" {
			return task.ErrNotFound
		}
		return tx.Scan(comparisonBatches, id+"/", "", maxComparisonBatch, func(_ string, raw json.RawMessage) error {
			var g comparisonGroup
			if err := json.Unmarshal(raw, &g); err != nil {
				return err
			}
			if err := projectGroup(tx, &g, members); err != nil {
				return err
			}
			groups = append(groups, g)
			return nil
		})
	})
	if errors.Is(err, task.ErrNotFound) {
		fail(w, 404, "Comparison not found")
		return
	}
	if err != nil || len(groups) != batch.Tasks {
		fail(w, 500, "Cannot read comparisons")
		return
	}
	writeJSON(w, 200, map[string]any{"success": true, "data": struct {
		comparisonBatch
		Groups []comparisonGroup `json:"groups"`
	}{batch, groups}})
}

// This stops admission only. Work already assigned, including an RPC whose
// reply was lost, continues and is observed by its original comparison ID.
func (c *comparisonAPI) stopBatch(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	err := c.server.store.Update(func(tx *state.Tx) error {
		all, err := batchIndex(tx)
		if err != nil {
			return err
		}
		for i, b := range all {
			if b.ID != id {
				continue
			}
			all[i].Stopped = true
			if err := tx.Put(comparisonBatches, "recent", all); err != nil {
				return err
			}
			return tx.Put(comparisonBatches, "stop/"+id, true)
		}
		return task.ErrNotFound
	})
	if errors.Is(err, task.ErrNotFound) {
		fail(w, 404, "Comparison not found")
		return
	}
	if err != nil {
		fail(w, 500, "Cannot save comparison")
		return
	}
	c.wakeGroups()
	writeJSON(w, 200, map[string]any{"success": true})
}
