package master

import (
	"context"
	"errors"
	"fmt"

	"github.com/MoonWX/oss-transfer/internal/comparison"
	"github.com/MoonWX/oss-transfer/internal/inventory"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/storageconfig"
	"github.com/MoonWX/oss-transfer/internal/task"
)

func comparisonDefinition(p task.Parent) (comparison.Request, error) {
	var req comparison.Request
	s := p.Spec
	if (s.Direction != "OSS_TO_OSS" && s.Direction != "URL_TO_OSS" && !task.LocalDirection(s.Direction)) || p.Legacy != nil || s.InventoryID != "" {
		return req, errors.New("This task does not support object comparison")
	}
	req.Source, req.Destination = s.Source, s.Destination
	req.Selection = &comparison.TaskSelection{TaskID: p.ID, SharedUnchecked: s.SharedCheckSkipped, Scope: s.ChangeScope(), StartKey: s.StartKey, EndKey: s.EndKey}
	req.SourcePrefix, req.Scope = s.Prefix, comparison.TaskPrefix
	if s.ObjectKey != "" {
		req.SourcePrefix, req.Scope = s.ObjectKey, comparison.TaskObject
	}
	dest, err := s.KeyMapping().Target(req.SourcePrefix)
	req.DestinationPrefix = dest
	return req, err
}

func sharedComparisonDirectory(p task.Parent) bool {
	s := p.Spec
	return task.LocalDirection(s.Direction) && (len(s.Nodes) > 1 || s.SharedLocalSource || s.SharedLocalDestination || s.SharedCheckSkipped)
}

// The browser receives destinations and counts only. Identities, local
// roots, naming rules and manifests are resolved again by the Master.
type comparisonTarget struct {
	Unchecked bool                `json:"sharedUnchecked,omitempty"`
	TaskID    int64               `json:"taskId"`
	Bucket    string              `json:"bucket,omitempty"`
	Nodes     []comparisonBinding `json:"nodes,omitempty"`
	Shared    bool                `json:"sharedDirectory,omitempty"`
	Expected  int64               `json:"expected"`
	partition comparison.Partition
}
type comparisonPlan struct {
	sourceKeys objectfilter.Coverage
	backfill   bool
	Token      string             `json:"token"`
	Targets    []comparisonTarget `json:"targets"`
	snapshot   storageconfig.Snapshot
	base       comparison.Request
}

func (c *comparisonAPI) planGroup(ctx context.Context, tree []task.Parent) (comparisonPlan, error) {
	var plan comparisonPlan
	if len(tree) < 2 {
		return plan, task.ErrConflict
	}
	return c.planComparison(ctx, tree)
}

func (c *comparisonAPI) planComparison(ctx context.Context, tree []task.Parent) (comparisonPlan, error) {
	snapshot, err := storageconfig.NewMaster(c.server.store).Snapshot()
	if err != nil {
		return comparisonPlan{}, err
	}
	return c.planWithSnapshot(ctx, tree, snapshot)
}

// A batch uses one storage revision for all roots. A single destination
// keeps its ordinary task selection, including local sources and URL lists.
func (c *comparisonAPI) planWithSnapshot(ctx context.Context, tree []task.Parent, snapshot storageconfig.Snapshot) (comparisonPlan, error) {
	root := tree[0]
	base, err := comparisonDefinition(root)
	if err != nil {
		return comparisonPlan{}, err
	}
	plan := comparisonPlan{base: base, snapshot: snapshot, sourceKeys: root.SourceKeys,
		backfill: root.ChildCount > 0 && root.SourceKeys.Count != root.DispatchedObjects}
	stamps := []any{plan.snapshot.Revision}
	indexes := make(map[int64]int, len(tree))
	plan.Targets = make([]comparisonTarget, len(tree))
	repo := inventory.New(c.server.store)
	for i, p := range tree {
		dst := p.Spec.Destination
		if dst.Kind != "S3" && dst.Kind != "LOCAL" {
			return plan, task.ErrConflict
		}
		target := &plan.Targets[i]
		*target = comparisonTarget{TaskID: p.ID, Bucket: comparisonBucket(dst), Nodes: bindingsForComparison(p), Shared: sharedComparisonDirectory(p), Unchecked: p.Spec.SharedCheckSkipped}
		stamps = append(stamps, []any{p.ID, p.Generation, p.Fingerprint, p.Status, p.Spec, p.DispatchedObjects, p.CurrentNodes()})
		indexes[p.ID] = i
		target.partition.TargetTaskID = p.ID
		if i == 0 {
			target.Expected = root.DispatchedObjects
			continue
		}
		h, e := repo.Get(ctx, p.Spec.InventoryID)
		parent, ok := indexes[p.Spec.RecoveryOf]
		if e != nil || !ok || parent >= i || !inventory.Ready(h) || h.TaskID != p.ID || h.UniqueCount < 1 || h.UniqueCount > comparison.MaxPartitionKeys || h.UniqueCount != h.RawCount {
			return plan, inventory.ErrUnsealed
		}
		stamps = append(stamps, h)
		m := comparison.Manifest{ID: h.ID, TaskID: p.ID, Count: h.UniqueCount}
		target.partition.Include = &m
		target.Expected = m.Count
		prior := &plan.Targets[parent]
		prior.partition.Exclude = append(prior.partition.Exclude, m)
		prior.Expected -= m.Count
		if prior.Expected < 0 {
			return plan, task.ErrConflict
		}
	}
	for i := range plan.Targets {
		t := &plan.Targets[i]
		t.partition.Expected = t.Expected
	}
	plan.Token = inventoryDigest(stamps)
	return plan, nil
}

func (p comparisonPlan) request(dst task.Parent, target comparisonTarget, part comparisonPart, group *comparisonGroup) (comparison.Request, error) {
	r := p.base
	// Recovery tasks intentionally only carry the naming rule. Reuse the
	// original selection even when a child no longer has a source prefix.
	selection := *r.Selection
	if len(p.Targets) > 1 {
		selection.Partition = &target.partition
	}
	selection.SharedUnchecked = dst.Spec.SharedCheckSkipped
	r.Selection = &selection
	r.ID, r.Destination, r.StorageRevision = part.ID, dst.Spec.Destination, p.snapshot.Revision
	// Compare allocated files only. Other files at a shared destination
	// can belong to unrelated migrations.
	r.Mode, r.Checkers = group.Mode, group.Checkers
	r.OneWay = r.Scope == comparison.TaskPrefix && target.partition.Include == nil && (len(p.Targets) > 1 || group.OneWay)
	r.ProtectScope()
	for _, bucket := range []string{comparisonBucket(r.Source), target.Bucket} {
		if bucket != "" {
			if _, err := comparisonEndpoint(bucket, p.snapshot); err != nil {
				return r, fmt.Errorf("comparison endpoint: %w", err)
			}
		}
	}
	return r, nil
}
