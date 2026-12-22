package comparison

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/MoonWX/oss-transfer/internal/inventory"
)

// PartitionProtocol protects against older Agents ignoring a manifest and
// accidentally comparing a whole bucket, including after a downgrade.
const PartitionProtocol = 5

// Each recovery receipt is bounded independently. Nested recoveries can
// only remove keys from the incoming set.
const (
	MaxPartitionKeys    = 200_000
	MaxPartitionBytes   = 64 << 20
	MaxPartitionTargets = 128
)

type Manifest struct {
	ID     string `json:"id"`
	TaskID int64  `json:"taskId"`
	Count  int64  `json:"count"`
}

// Partition selects one destination of a task. The root uses the normal
// filtered source scan minus its outgoing manifests. Every other target
// uses its incoming manifest minus any later redistributions.
type Partition struct {
	TargetTaskID int64      `json:"targetTaskId"`
	Expected     int64      `json:"expected"`
	Include      *Manifest  `json:"include,omitempty"`
	Exclude      []Manifest `json:"exclude,omitempty"`
}

func (p *Partition) clone() *Partition {
	if p == nil {
		return nil
	}
	q := *p
	if p.Include != nil {
		v := *p.Include
		q.Include = &v
	}
	q.Exclude = slices.Clone(p.Exclude)
	return &q
}

func (p *Partition) equal(q *Partition) bool {
	if p == nil || q == nil {
		return p == q
	}
	return p.TargetTaskID == q.TargetTaskID && p.Expected == q.Expected && slices.Equal(p.Exclude, q.Exclude) &&
		(p.Include == q.Include || p.Include != nil && q.Include != nil && *p.Include == *q.Include)
}

func (p *Partition) valid(root int64) bool {
	if p.Expected < 0 || len(p.Exclude) > MaxPartitionTargets {
		return false
	}
	if p.Include == nil {
		if p.TargetTaskID != root || len(p.Exclude) == 0 {
			return false
		}
	} else if p.TargetTaskID <= root || p.Include.TaskID != p.TargetTaskID || !p.Include.valid() {
		return false
	}
	var total int64
	for _, m := range p.Exclude {
		if m.TaskID <= p.TargetTaskID || !m.valid() {
			return false
		}
		total += m.Count
	}
	return total <= MaxPartitionKeys && (p.Include == nil || p.Expected == p.Include.Count-total)
}

func (m Manifest) valid() bool {
	return inventory.ValidID(m.ID) && m.Count > 0 && m.Count <= MaxPartitionKeys
}

var errPartition = errors.New("Comparison manifests are missing or inconsistent")

// readKeys checks the sealed Agent-side copy on every start and resume.
// Load in batches to bound the duration of each database read transaction.
func (m Manifest) readKeys(ctx context.Context, repo *inventory.Repository, remaining *int, visit func(string) bool) error {
	if repo == nil {
		return errPartition
	}
	h, err := repo.Get(ctx, m.ID)
	if err != nil || !inventory.Ready(h) || h.ParentID != m.TaskID || h.UniqueCount != m.Count || h.RawCount != m.Count {
		return errPartition
	}
	var n int64
	for i := 1; i < h.NextBatch; i++ {
		b, err := repo.Batch(ctx, m.ID, i)
		if err != nil {
			return errPartition
		}
		for _, k := range b.Keys {
			n++
			*remaining -= len(k)
			if *remaining < 0 || n > m.Count || inventory.ValidateKey(k) != nil || !visit(k) {
				return errPartition
			}
		}
	}
	if n != m.Count {
		return errPartition
	}
	return nil
}

func (c *comparer) loadPartition(ctx context.Context, repo *inventory.Repository) error {
	s := c.request.Selection
	if s == nil || s.Partition == nil {
		return nil
	}
	p := s.Partition
	keys := make(map[string]bool)
	budget := MaxPartitionBytes
	if p.Include != nil {
		if err := p.Include.readKeys(ctx, repo, &budget, func(key string) bool {
			if keys[key] || !strings.HasPrefix(key, c.request.SourcePrefix) || !c.includeKey(key) {
				return false
			}
			keys[key] = true
			return true
		}); err != nil {
			return err
		}
	}
	budget = MaxPartitionBytes
	for _, m := range p.Exclude {
		if err := m.readKeys(ctx, repo, &budget, func(key string) bool {
			if p.Include != nil {
				if !keys[key] {
					return false
				}
				delete(keys, key)
			} else {
				if keys[key] || !strings.HasPrefix(key, c.request.SourcePrefix) || !c.includeKey(key) {
					return false
				}
				keys[key] = true
			}
			return true
		}); err != nil {
			return err
		}
	}
	if p.Include == nil {
		c.excluded = keys
	} else {
		// A non-nil empty list must remain empty, never fall back to LIST.
		c.assigned = make([]string, 0, len(keys))
		for k := range keys {
			c.assigned = append(c.assigned, k)
		}
		slices.Sort(c.assigned)
	}
	return nil
}
