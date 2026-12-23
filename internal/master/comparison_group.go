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
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/task"
)

// Keep the most recent run per source task. The active index is committed
// together with it and is empty when no group needs background work.
// Individual results remain in the ordinary Agent history.
const comparisonGroups = "comparison-groups"

type comparisonGroup struct {
	SourceKeys objectfilter.Coverage   `json:"sourceKeys,omitzero"`
	NextChild  int                     `json:"nextCoverageChild,omitempty"`
	TargetKeys []objectfilter.Coverage `json:"targetKeys,omitempty"`
	NextTarget int                     `json:"nextCoverageTarget,omitempty"`
	AfterKey   string                  `json:"coverageCursor,omitempty"`
	FinishedAt time.Time               `json:"finishedAt,omitzero"`
	CreatedAt  time.Time               `json:"createdAt,omitzero"`
	BatchID    string                  `json:"batchId,omitempty"`
	OneWay     bool                    `json:"oneWay,omitempty"`
	ID         string                  `json:"id"`
	TaskID     int64                   `json:"taskId"`
	Token      string                  `json:"token"`
	Mode       string                  `json:"mode"`
	Checkers   int                     `json:"checkers,omitempty"`
	Active     bool                    `json:"active"`
	Parts      []comparisonPart        `json:"parts"`
}

type comparisonPart struct {
	SourceKeys  objectfilter.Coverage `json:"sourceKeys,omitzero"`
	Proof       string                `json:"proof,omitempty"`
	Resumes     int                   `json:"resumes,omitempty"`
	ExpiresAt   time.Time             `json:"expiresAt,omitzero"`
	Extra       int64                 `json:"extra,omitempty"`
	Destination string                `json:"destination,omitempty"`
	Standalone  bool                  `json:"standalone,omitempty"`
	Expected    int64                 `json:"expected,omitempty"`
	TaskID      int64                 `json:"taskId"`
	Node        string                `json:"node,omitempty"`
	ID          string                `json:"id,omitempty"`
	Status      string                `json:"status"`
	Reason      string                `json:"reason,omitempty"`
	Compared    int64                 `json:"compared"`
	Matched     int64                 `json:"matched"`
	Unverified  bool                  `json:"unverified,omitempty"`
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
	if g.BatchID != "" {
		// Keep the last observation of this run even if a later comparison
		// replaces the task's latest group. The Agent still owns the rows.
		if err := tx.Put(comparisonBatches, batchPartKey(g.BatchID, g.TaskID), g); err != nil {
			return err
		}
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
	members, err := c.resultOwners()
	if err != nil {
		fail(w, 500, "Cannot read Agent state")
		return
	}
	var g comparisonGroup
	err = c.server.store.View(func(tx *state.Tx) error {
		if _, e := tx.Get(comparisonGroups, groupKey(id), &g); e != nil {
			return e
		}
		return projectGroup(tx, &g, members, c.now())
	})
	if err != nil {
		fail(w, 500, "Cannot read task")
		return
	}
	if g.ID == "" {
		writeJSON(w, 200, map[string]any{"success": true, "data": nil})
		return
	}
	g.prepareReply()
	writeJSON(w, 200, map[string]any{"success": true, "data": g})
}

// Cursors contain encoded source names. Keep them and the internal
// verification records out of task, recovery and batch responses.
func (g *comparisonGroup) prepareReply() {
	g.NextChild, g.NextTarget, g.AfterKey = 0, 0, ""
	g.SourceKeys, g.TargetKeys = objectfilter.Coverage{}, nil
	for i := range g.Parts {
		g.Parts[i].SourceKeys, g.Parts[i].Proof = objectfilter.Coverage{}, ""
	}
}

// All result links (task detail, recovery plan, batch history) require an
// online enrollment which has attested to the stored comparison.
func (c *comparisonAPI) resultOwners() (map[string]string, error) {
	online, err := c.server.onlineAgents()
	if err != nil {
		return nil, err
	}
	members := make(map[string]string, len(online))
	for _, m := range online {
		members[m.ID] = m.EnrollmentID
	}
	return members, nil
}

func projectGroup(tx *state.Tx, g *comparisonGroup, online map[string]string, now time.Time) error {
	g.projectCoverage()
	for i := range g.Parts {
		part := &g.Parts[i]
		if part.ID == "" || part.Status == "PENDING" || part.Status == "RUNNING" {
			continue
		}
		var a struct {
			NodeID       string           `json:"nodeId"`
			EnrollmentID string           `json:"enrollmentId"`
			Result       comparisonResult `json:"result"`
		}
		ok, e := tx.Get(comparisonAssignmentsBucket, part.ID, &a)
		if e != nil {
			return e
		}
		if !ok || !part.ExpiresAt.IsZero() && !now.Before(part.ExpiresAt) {
			part.Probe = false
			part.unavailable("UNAVAILABLE")
		} else if online[a.NodeID] == "" || online[a.NodeID] != a.EnrollmentID {
			part.Probe = true
			part.unavailable("OFFLINE")
		} else if part.Status == "COMPLETED" && !a.Result.confirms(part.Proof, a.EnrollmentID) {
			part.Status, part.Reason = "UNVERIFIED", "UNAVAILABLE"
		}
	}
	return nil
}

func validComparisonSettings(mode string, checkers int) bool {
	return checkers >= 0 && checkers <= comparison.MaxCheckers && (mode == comparison.SizeOnly || mode == "content" || mode == "metadata")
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
		fail(w, 409, comparisonPlanChanged)
		return
	}
	if !validComparisonSettings(in.Mode, in.Checkers) {
		fail(w, 400, "invalid comparison request")
		return
	}
	prev, err := c.group(id)
	if err != nil {
		fail(w, 500, "Cannot read task")
		return
	}
	if prev.Active || in.Previous != prev.ID || in.Retry != 0 && (prev.ID == "" || prev.Token != plan.Token || prev.Mode != in.Mode || prev.Checkers != in.Checkers || len(plan.Targets) != len(prev.Parts)) {
		fail(w, 409, comparisonPlanChanged)
		return
	}
	g, ok := c.prepareGroup(w, plan, prev, in)
	if !ok {
		return
	}
	err = c.server.store.Update(func(tx *state.Tx) error {
		return insertGroup(tx, g, prev.ID)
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
	g.prepareReply()
	writeJSON(w, 202, map[string]any{"success": true, "data": g})
}

// Share the same node and manifest validation for a single recovery and a
// batch. Nothing is enqueued until every proposed group has been checked.
func (c *comparisonAPI) prepareGroup(w http.ResponseWriter, plan comparisonPlan, prev comparisonGroup, in groupInput) (g comparisonGroup, valid bool) {
	runID, err := comparisonID()
	if err != nil {
		fail(w, 500, "Cannot create comparison")
		return
	}
	g = comparisonGroup{CreatedAt: c.now().UTC(), ID: runID, TaskID: plan.Targets[0].TaskID, Token: plan.Token, Mode: in.Mode, Checkers: in.Checkers}
	g.initCoverage(plan)
	if in.Retry != 0 && prev.Token == plan.Token && prev.NextChild == 0 && prev.NextTarget == 0 && len(prev.TargetKeys) == len(plan.Targets) {
		// A single-target retry retains the exact same immutable allocation.
		g.SourceKeys, g.TargetKeys = prev.SourceKeys, prev.TargetKeys
		g.NextChild, g.NextTarget = 0, 0
	}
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
		if len(plan.Targets) == 1 {
			part.Standalone, part.Expected = true, t.Expected
		} else if t.Expected == 0 {
			part.Status = "EMPTY"
			g.Parts = append(g.Parts, part)
			continue
		}
		if in.Mode == "metadata" && (plan.base.Source.Kind != "S3" || t.Bucket == "") {
			fail(w, 400, "Metadata comparison requires two storage buckets")
			return
		}
		if t.Bucket == "" || plan.base.Source.Kind == "LOCAL" {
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
	return g, true
}

func insertGroup(tx *state.Tx, g comparisonGroup, previous string) error {
	var current comparisonGroup
	if _, err := tx.Get(comparisonGroups, groupKey(g.TaskID), &current); err != nil {
		return err
	}
	if current.ID != previous || current.Active {
		return task.ErrConflict
	}
	return saveGroup(tx, g)
}

func (c *comparisonAPI) wakeGroups() {
	select {
	case c.groupWake <- struct{}{}:
	default:
	}
}

// Hand out a node to at most one queued comparison at a time. This cache
// avoids repeating RPCs, storage syncs and assignment writes for every
// waiting task. The durable assignment and the Agent remain authoritative
// after a restart and when a manual comparison races a queued one.
type comparisonSlots struct {
	mu     sync.Mutex
	owners map[string]string // empty owner: Agent refused work until our next poll
}

// Avoid rebuilding the full recovery plan and opening manifests for every
// queued task while its eligible nodes are occupied. Admission rechecks.
func (s *comparisonSlots) available(online []cluster.Member, selected, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range online {
		if selected == "" || m.ID == selected {
			if owner, ok := s.owners[m.ID]; !ok || owner == id {
				return true
			}
		}
	}
	return false
}

func (s *comparisonSlots) claim(node, id string, running bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.owners == nil {
		s.owners = map[string]string{}
	}
	if current, ok := s.owners[node]; ok && current != id && !(running && current == "") {
		return false
	}
	s.owners[node] = id
	return true
}

// A direct comparison may already occupy the Agent after a restart.
// One explicit 429 is enough for this entire queue on this poll.
func (s *comparisonSlots) busy(node, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.owners[node] == id {
		s.owners[node] = ""
	}
}

func (s *comparisonSlots) release(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	released := false
	for key, owner := range s.owners {
		if owner == id {
			delete(s.owners, key)
			released = true
		}
	}
	return released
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
			c.slots.release("") // retry nodes that returned 429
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
	// A direct start is durable before the RPC. Give the Agent time to
	// accept or refuse it. After a restart we only query the stored ID.
	if _, starting := c.starting.Load(g.ID); starting {
		return false, nil
	}
	if g.NextChild > 0 {
		return c.backfillComparisonKeys(ctx, g)
	}
	if g.NextTarget > 0 {
		return c.partitionComparisonKeys(ctx, g)
	}
	i := slices.IndexFunc(g.Parts, func(p comparisonPart) bool { return p.Status == "PENDING" || p.Status == "RUNNING" })
	if i < 0 {
		return false, task.ErrConflict
	}
	part := &g.Parts[i]
	old := *part
	var observed comparisonObservation
	if part.Status == "RUNNING" {
		c.pollPart(ctx, &g, part, &observed)
	} else {
		c.launchPart(ctx, &g, i, &observed)
	}
	freed := part.Status != "RUNNING" && part.Status != "PENDING" && old.ID != "" && c.slots.release(old.ID)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if old == *part {
		return false, nil
	}
	g.Active = slices.ContainsFunc(g.Parts, func(p comparisonPart) bool { return p.Status == "PENDING" || p.Status == "RUNNING" })
	if !g.Active {
		g.FinishedAt = c.now().UTC()
	}
	// A direct result page or a refused start may have resolved this
	// observation while the worker waited for the Agent.
	if err = c.server.store.Update(func(tx *state.Tx) error {
		if g.ID == old.ID && old.Standalone {
			return saveDirectObservation(tx, g, observed)
		}
		return saveObservedGroup(tx, g, i, observed)
	}); err != nil {
		return false, err
	}
	if freed {
		// A different group waiting on this node can start immediately.
		c.wakeGroups()
	}
	return g.Active, nil
}

func (p *comparisonPart) unavailable(reason string) {
	p.Status, p.Reason = "UNVERIFIED", reason
	p.Compared, p.Matched = 0, 0
	p.SourceKeys = objectfilter.Coverage{}
	p.Proof = ""
	p.ExpiresAt, p.Extra = time.Time{}, 0
	if !p.Probe {
		p.ID = ""
	}
}

func (p *comparisonPart) observe(progress comparison.Progress) {
	sel := progress.Selection
	if progress.ID != p.ID || sel == nil ||
		p.Standalone && (sel.TaskID != p.TaskID || sel.Partition != nil) ||
		!p.Standalone && (sel.Partition == nil || sel.Partition.TargetTaskID != p.TaskID) {
		p.unavailable("UNKNOWN")
		return
	}
	if progress.Resumes < p.Resumes {
		// A poll may have started before a successful resume.
		return
	}
	p.Resumes = progress.Resumes
	switch progress.Status {
	case comparison.StateRunning, comparison.StateCanceling:
		p.Status, p.Reason = "RUNNING", ""
	case comparison.StateCompleted:
		p.Status, p.Reason = "COMPLETED", ""
		p.Compared, p.Matched = progress.Compared, progress.Matched
		p.SourceKeys = progress.SourceKeys
		p.ExpiresAt, p.Extra = progress.ExpiresAt, progress.Extra
		differences := progress.Different + progress.Missing + progress.Extra + progress.BothMissing + progress.ETagMismatch
		// A normal bidirectional comparison can also count target-only keys.
		// A missing source listing must not turn an empty result green.
		expected := p.Expected + progress.Extra
		if !p.Standalone {
			expected = sel.Partition.Expected
		}
		if progress.Error != "" || progress.ErrorDetail != "" || progress.Errors != 0 || progress.Changed != 0 || progress.Compared != expected ||
			progress.Different < 0 || progress.Missing < 0 || progress.Extra < 0 || progress.BothMissing < 0 || progress.ETagMismatch < 0 ||
			progress.Matched < 0 || progress.Matched > progress.Compared || progress.Compared-progress.Matched != differences {
			p.Status, p.Reason = "UNVERIFIED", "INCOMPLETE"
		}
		if progress.Compared == 0 && expected == 0 {
			p.Status, p.Reason = "UNVERIFIED", "NO_MATCH"
		}
		p.Probe = false
	case comparison.StateFailed, comparison.StateCanceled, comparison.StateInterrupted:
		p.Status, p.Reason, p.Probe = "UNVERIFIED", "STOPPED", false
	default:
		p.unavailable("UNKNOWN")
	}
}

// Online status belongs to this Master process. A restored queue can run
// before the first Agent long poll. Give existing work one heartbeat window
// to reconnect, without hiding offline nodes from new submissions.
func (c *comparisonAPI) awaitingAgents(created time.Time) bool {
	start := c.server.agents.startedAt
	return created.Before(start) && c.now().Before(start.Add(agentOnlineWindow))
}

func (c *comparisonAPI) pollPart(ctx context.Context, g *comparisonGroup, part *comparisonPart, observed *comparisonObservation) {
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
	if err == nil && !online && c.awaitingAgents(g.CreatedAt) {
		return
	}
	if err != nil || !online {
		part.unavailable("OFFLINE")
		return
	}
	if g.ID != part.ID {
		c.slots.claim(node.ID, part.ID, true)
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
	*observed = comparisonObservation{node.Session(), page.Progress}
	part.observe(page.Progress)
}

func (c *comparisonAPI) launchPart(ctx context.Context, g *comparisonGroup, i int, observed *comparisonObservation) {
	p := &g.Parts[i]
	var assigned, stopped bool
	err := c.server.store.View(func(tx *state.Tx) error {
		var e error
		assigned, e = tx.Get(comparisonAssignmentsBucket, p.ID, &struct{}{})
		if e == nil && !assigned && g.BatchID != "" {
			_, e = tx.Get(comparisonBatches, "stop/"+g.BatchID, &stopped)
		}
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
		c.pollPart(ctx, g, p, observed)
		return
	}
	if stopped {
		p.unavailable("CANCELED")
		return
	}
	online, err := c.server.onlineAgents()
	if err != nil {
		p.unavailable("UNKNOWN")
		return
	}
	if len(online) == 0 || p.Node != "" && !slices.ContainsFunc(online, func(m cluster.Member) bool { return m.ID == p.Node }) {
		if !c.awaitingAgents(g.CreatedAt) {
			p.unavailable("OFFLINE")
		}
		return
	}
	if !c.slots.available(online, p.Node, p.ID) {
		return
	}
	tree, err := c.server.tasks.repo.ComparisonTree(g.TaskID)
	if err != nil {
		p.unavailable("STALE")
		return
	}
	plan, err := c.planComparison(ctx, tree)
	if err != nil || plan.Token != g.Token || i >= len(tree) || tree[i].ID != p.TaskID {
		p.unavailable("STALE")
		return
	}
	target := plan.Targets[i]
	request, err := plan.request(tree[i], target, *p, g)
	if err != nil {
		p.unavailable("STORAGE")
		return
	}
	if (target.Bucket == "" || request.Source.Kind == "LOCAL") && p.Node == "" {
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
	prepare := func(node cluster.Member) error {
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
	}
	out := c.admit(callCtx, request, candidates, plan.snapshot, comparisonPreparation{batchID: g.BatchID, sync: prepare})
	switch {
	case out.stopped:
		p.unavailable("CANCELED")
	case out.progress != nil:
		p.Probe = true
		*observed = comparisonObservation{out.session, *out.progress}
		p.observe(*out.progress)
	case out.uncertain != nil:
		p.Probe, p.Status = true, "RUNNING"
	case out.refused != nil && len(out.refused.busy) > 0:
		// No Agent accepted the ID. Leave it pending without another
		// database write, even if another candidate also needed an upgrade.
		return
	case out.refused != nil && len(out.refused.outdated) > 0:
		p.unavailable("UPGRADE")
	case out.refused != nil && len(out.refused.failed) > 0:
		p.unavailable("STORAGE")
	default:
		p.unavailable("UNAVAILABLE")
	}
}
