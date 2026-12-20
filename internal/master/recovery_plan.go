package master

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/inventory"
	"github.com/MoonWX/oss-transfer/internal/storageconfig"
	"github.com/MoonWX/oss-transfer/internal/task"
)

type recoveryTarget struct {
	Type            string `json:"type"`
	ExecutionNodeIP string `json:"executionNodeIp,omitempty"`
	LocalPath       string `json:"localPath,omitempty"`
	Alias           string `json:"s3Alias,omitempty"`
	Bucket          string `json:"bucket,omitempty"`
	LimitBytes      *int64 `json:"limitBytes,omitempty"`
}
type recoveryGroup struct {
	TaskID  int64            `json:"taskId"`
	Targets []recoveryTarget `json:"targets"`
}
type recoveryRequest struct {
	Groups []recoveryGroup `json:"groups"`
	PlanID string          `json:"planId,omitempty"`
}
type recoveryAllocation struct {
	Files     int64  `json:"files"`
	Bytes     int64  `json:"bytes"`
	FreeBytes *int64 `json:"freeBytes,omitempty"`
	spec      task.Spec
	snapshot  string
	volume    string
	root      string
	limit     int64
	keys      []string
}
type recoveryDistribution struct {
	recoverySummary
	Targets         []recoveryAllocation `json:"targets"`
	Unassigned      int64                `json:"unassigned"`
	UnassignedBytes int64                `json:"unassignedBytes"`
}
type recoveryPlan struct {
	Groups    []recoveryDistribution `json:"groups"`
	PlanID    string                 `json:"planId,omitempty"`
	TaskCount int                    `json:"taskCount"`
	sources   []task.Parent
	parts     []task.RecoveryPart
	bindings  []inventoryBinding
}

func (s *Server) resolveRecoveryTarget(ctx context.Context, p task.Parent, t recoveryTarget, snap storageconfig.Snapshot) (recoveryAllocation, error) {
	a := recoveryAllocation{limit: math.MaxInt64}
	if t.LimitBytes != nil {
		if *t.LimitBytes < 1 {
			return a, errRecoveryTarget
		}
		a.limit = *t.LimitBytes
	}
	src := p.Spec.Source
	req := taskCreateRequest{ConflictPolicy: execution.ConflictSkip, DistributionMode: "BALANCED", RequestLimits: p.Spec.RequestLimits}
	if p.Spec.BandwidthMbps > 0 {
		req.TaskBandwidthLimitMbps = &p.Spec.BandwidthMbps
	}
	// Only naming rules carry over. The manifest already embodies the exact
	// filtered selection. Never restore sync, ranges or overwrite policies.
	mapping := p.Spec.KeyMapping()
	if mapping.Mode != "" {
		req.KeyMapping = &taskMapping{Mode: mapping.Mode, SourcePrefix: mapping.SourcePrefix, TargetPrefix: mapping.TargetPrefix, TargetKey: mapping.TargetKey}
	}
	if mapping.Mode == "REPLACE_PREFIX" {
		req.Prefix = mapping.SourcePrefix
	}
	if mapping.Mode == "EXACT_KEY" {
		req.ObjectKey = p.Spec.ObjectKey
	}
	kind := "add-buckets"
	switch t.Type {
	case "LOCAL":
		if t.Alias != "" || t.Bucket != "" || t.ExecutionNodeIP == "" || strings.TrimSpace(t.LocalPath) == "" {
			return a, errRecoveryTarget
		}
		kind = "local-transfers"
		req.Direction = "OSS_TO_LOCAL"
		req.RangedDownload = p.Spec.RangedDownload
		req.SourceEndpoint = &taskEndpoint{Type: "OSS", S3Alias: src.Ref, Bucket: src.Bucket}
		req.DestinationEndpoint = &taskEndpoint{Type: "LOCAL", NodeBindings: []taskBinding{{ExecutionNodeIP: t.ExecutionNodeIP, LocalPath: t.LocalPath}}}
	case "OSS":
		if t.LocalPath != "" || t.ExecutionNodeIP != "" || t.Alias == "" || t.Bucket == "" {
			return a, errRecoveryTarget
		}
		req.Direction = "OSS_TO_OSS"
		req.SourceS3Alias, req.SourceBucket = src.Ref, src.Bucket
		req.DestS3Alias, req.DestBucket = t.Alias, t.Bucket
	default:
		return a, errRecoveryTarget
	}
	spec, checks, err := s.resolveTaskSpec(ctx, req, kind)
	if err != nil {
		return a, err
	}
	if spec, err = s.checkTaskDefinition(ctx, spec); err != nil {
		return a, err
	}
	if spec.Source != src || spec.KeyMapping() != mapping {
		return a, errRecoveryTarget
	}
	if t.Type == "LOCAL" {
		c := checks[0]
		if c.Code == localPathWriteNotChecked {
			return a, errProbeUnavailable
		}
		a.FreeBytes = c.FreeBytes
		node := spec.Nodes[0].ID
		root := normalizedLocalPath(spec.Destination.Root)
		a.root = "local\x00" + node + "\x00" + root
		a.volume = node + "\x00" + c.volumeID
		// Older Agents report no device ID. Their directories conservatively
		// share one budget per node instead of counting a volume twice.
	} else {
		// Aliases may point at the same host. Avoid merging equal keys written
		// from different source tasks via two aliases for the same bucket.
		origin := func(alias string) string {
			for _, c := range snap.Connections {
				if c.Alias == alias {
					u, err := url.Parse(c.Endpoint)
					if err == nil && u.Hostname() != "" {
						return storageOrigin(u)
					}
					return ""
				}
			}
			return ""
		}
		to, from := origin(t.Alias), origin(src.Ref)
		if to == "" || from == "" || src.Bucket == t.Bucket && from == to {
			return a, errRecoveryTarget
		}
		a.root = "oss\x00" + to + "\x00" + t.Bucket
	}
	a.snapshot, err = inventorySnapshot(snap, spec)
	if err != nil {
		return a, err
	}
	spec.RecoveryOf = p.ID
	a.spec = spec
	return a, nil
}

func normalizedLocalPath(p string) string {
	if !strings.HasPrefix(p, "/") {
		p = strings.ToLower(strings.ReplaceAll(p, `\`, "/"))
	}
	return path.Clean(p)
}

type recoveryAllocationState struct {
	// Multiple directories on one device draw from a single space budget.
	free map[string]int64
	used map[string]struct{}
}

func (a *recoveryAllocationState) budget(target recoveryAllocation) {
	if target.FreeBytes != nil {
		n := max(*target.FreeBytes, 0)
		if old, ok := a.free[target.volume]; !ok || n < old {
			a.free[target.volume] = n
		}
	}
}

func (a *recoveryAllocationState) distribute(g *recoveryDistribution, files []recoveryFile) error {
	// Largest first reduces stranded space while keeping the operator's target
	// order. Each object goes to at most one destination, intact.
	slices.SortFunc(files, func(l, r recoveryFile) int {
		if d := cmp.Compare(r.Size, l.Size); d != 0 {
			return d
		}
		return cmp.Compare(l.SourceKey, r.SourceKey)
	})
	seen := make(map[string]bool, len(files))
	for _, f := range files {
		if seen[f.SourceKey] {
			return errRecoveryCollision
		}
		seen[f.SourceKey] = true
		assigned := false
		for j := range g.Targets {
			t := &g.Targets[j]
			if f.Size > t.limit-t.Bytes {
				continue
			}
			space, limited := a.free[t.volume]
			if limited && f.Size > space {
				continue
			}
			key := t.root + "\x00" + f.DestinationKey
			if t.spec.Destination.Kind == "LOCAL" {
				if !safeRelative(f.DestinationKey) {
					if !slices.ContainsFunc(g.Targets, func(t recoveryAllocation) bool { return t.spec.Destination.Kind == "S3" }) {
						return errRecoveryPath
					}
					continue
				}
				key = "local\x00" + t.spec.Nodes[0].ID + "\x00" + normalizedLocalPath(joinAgentPath(t.spec.Destination.Root, f.DestinationKey))
			}
			if _, found := a.used[key]; found {
				return errRecoveryCollision
			}
			a.used[key] = struct{}{}
			t.keys = append(t.keys, f.SourceKey)
			t.Files++
			t.Bytes += f.Size
			if limited {
				a.free[t.volume] -= f.Size
			}
			assigned = true
			break
		}
		if !assigned {
			g.Unassigned++
			g.UnassignedBytes += f.Size
		}
	}
	return nil
}

// Object storage allows "a" and "a/b" in one bucket. On a filesystem
// the same path cannot be both a regular file and an ancestor directory.
func (a *recoveryAllocationState) checkLocalPaths() error {
	for key := range a.used {
		if !strings.HasPrefix(key, "local\x00") {
			continue
		}
		for pos := strings.LastIndexByte(key, '/'); pos >= 0; pos = strings.LastIndexByte(key[:pos], '/') {
			if _, found := a.used[key[:pos]]; found {
				return errRecoveryCollision
			}
		}
	}
	return nil
}

func (s *Server) planRecovery(ctx context.Context, owner string, groups []recoveryGroup) (recoveryPlan, error) {
	var plan recoveryPlan
	ids := make([]int64, len(groups))
	totalTargets := 0
	for i, g := range groups {
		ids[i] = g.TaskID
		totalTargets += len(g.Targets)
		if len(g.Targets) == 0 || totalTargets > maxRecoveryTasks {
			return plan, errRecoveryTarget
		}
	}
	parents, online, err := s.recoverySources(ids)
	if err != nil {
		return plan, err
	}
	plan.sources = parents
	snap, err := storageconfig.NewMaster(s.store).Snapshot()
	if err != nil {
		return plan, err
	}
	alloc := recoveryAllocationState{free: make(map[string]int64), used: make(map[string]struct{})}
	for i, g := range groups {
		group := recoveryDistribution{}
		for j, t := range g.Targets {
			target, err := s.resolveRecoveryTarget(ctx, parents[i], t, snap)
			if err != nil {
				return plan, fmt.Errorf("#%d · %d — %s", g.TaskID, j+1, localizeContext(ctx, err.Error()))
			}
			alloc.budget(target)
			group.Targets = append(group.Targets, target)
		}
		plan.Groups = append(plan.Groups, group)
	}

	// Bound the single writer transaction, not the export. The export path
	// streams every known row even for tasks too large to submit together.
	remaining, bytesLeft := 200000, 64<<20
	valid := true
	stamps := []string{}
	for i, p := range parents {
		var files []recoveryFile
		sum, err := s.recoveryFiles(ctx, p, online, func(f recoveryFile) error {
			if f.Review != "" {
				return nil
			}
			remaining--
			bytesLeft -= len(f.SourceKey) + len(f.DestinationKey)
			if remaining < 0 || bytesLeft < 0 {
				return errRecoverySize
			}
			files = append(files, f)
			return nil
		})
		if err != nil {
			return plan, err
		}
		if !sum.ScanComplete || !sum.CountsReconciled {
			return plan, errRecoveryIncomplete
		}
		group := &plan.Groups[i]
		group.recoverySummary = sum
		if err = alloc.distribute(group, files); err != nil {
			return plan, err
		}
		if group.Unassigned != 0 {
			valid = false
		}
		stamps = append(stamps, inventoryDigest([]any{p.ID, p.Generation, p.Fingerprint, p.Status, p.Counters, sum}))
		for j := range group.Targets {
			a := &group.Targets[j]
			stamp := inventoryDigest([]any{a.spec, a.snapshot, a.volume, a.Files, a.Bytes, inventory.KeyDigest(a.keys)})
			stamps = append(stamps, stamp)
			if a.Files == 0 {
				continue
			}
			plan.TaskCount++
		}
	}
	if err := alloc.checkLocalPaths(); err != nil {
		return plan, err
	}
	if !valid || plan.TaskCount == 0 {
		return plan, nil
	}
	plan.PlanID = inventoryDigest([]any{owner, groups, stamps})
	for i, g := range plan.Groups {
		for j, a := range g.Targets {
			if a.Files == 0 {
				continue
			}
			spec := a.spec
			spec.InventoryID = inventoryDigest([]any{"recovery", plan.PlanID, i, j})
			if err := task.Validate(spec); err != nil {
				return plan, err
			}
			plan.parts = append(plan.parts, task.RecoveryPart{Spec: spec, Keys: a.keys})
			plan.bindings = append(plan.bindings, inventoryBinding{Owner: owner, Spec: spec, SnapshotHash: a.snapshot})
		}
	}
	return plan, nil
}
