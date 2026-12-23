// Package changes describes a bounded, read-only Agent probe. Notifications
// identify keys, never object identities, destinations or trusted metadata.
package changes

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

const MaxBatch = 64

type Scope struct {
	Prefix        string              `json:"prefix,omitempty"`
	ObjectKey     string              `json:"objectKey,omitempty"`
	Filters       []objectfilter.Rule `json:"filters,omitempty"`
	ModifiedFrom  *time.Time          `json:"modifiedFrom,omitempty"`
	ModifiedUntil *time.Time          `json:"modifiedUntil,omitempty"`
}

func ValidKey(k string) bool {
	return k != "" && len(k) <= 1024 && utf8.ValidString(k) && !strings.ContainsRune(k, 0)
}

func (s Scope) Includes(m *objectfilter.Matcher, k string) bool {
	return ValidKey(k) && (s.ObjectKey == "" || k == s.ObjectKey) && strings.HasPrefix(k, s.Prefix) && m.Match(k, s.Prefix)
}

func (s Scope) InTime(o transferstore.Object) bool {
	return (s.ModifiedFrom == nil || !o.ModifiedAt.Before(*s.ModifiedFrom)) && (s.ModifiedUntil == nil || o.ModifiedAt.Before(*s.ModifiedUntil))
}

// Target uses exactly the same key transformation as a normal assignment.
type Mapping struct {
	Mode         string `json:"mode,omitempty"`
	SourcePrefix string `json:"sourcePrefix,omitempty"`
	TargetPrefix string `json:"targetPrefix,omitempty"`
	TargetKey    string `json:"targetKey,omitempty"`
}

func (m Mapping) Target(key string) (string, error) {
	if m.TargetKey != "" {
		return m.TargetKey, nil
	}
	if m.Mode == "REPLACE_PREFIX" {
		rest, ok := strings.CutPrefix(key, m.SourcePrefix)
		if !ok {
			return "", errors.New("source key does not match replacement prefix")
		}
		return m.TargetPrefix + rest, nil
	}
	if m.TargetPrefix != "" {
		return strings.TrimSuffix(m.TargetPrefix, "/") + "/" + key, nil
	}
	return key, nil
}

type Request struct {
	CheckCopies     bool               `json:"checkCopies,omitempty"`
	ReportUnchanged bool               `json:"reportUnchanged,omitempty"`
	OwnerEpoch      uint64             `json:"ownerEpoch,omitempty"`
	ParentID        int64              `json:"parentId"`
	Generation      uint64             `json:"generation"`
	Source          execution.Endpoint `json:"source"`
	Destination     execution.Endpoint `json:"destination"`
	Scope           Scope              `json:"scope"`
	Mapping         Mapping            `json:"mapping"`
	ConflictPolicy  string             `json:"conflictPolicy"`
	Keys            []string           `json:"keys,omitempty"`
	Reconcile       bool               `json:"reconcile,omitempty"`
	Cursor          string             `json:"cursor,omitempty"`
	Limit           int                `json:"limit"`
}

// A same-size pair with incomparable tags needs the Master's last
// successful write receipt. Keep the target tag opaque on the wire.
type CopyCheck struct {
	Source transferstore.Object `json:"source"`
	Target string               `json:"target"`
}

type Result struct {
	CopyChecks   []CopyCheck            `json:"copyChecks,omitempty"`
	ExtraHead    bool                   `json:"extraHead,omitempty"`
	ExtraHeadWon bool                   `json:"extraHeadWon,omitempty"`
	Unchanged    []string               `json:"unchanged,omitempty"`
	Objects      []transferstore.Object `json:"objects,omitempty"`
	Checked      int                    `json:"checked"`
	Missing      int                    `json:"missing"`
	// Older Masters use the count. A missing source is not proof that the
	// target is current, even when the probe requested unchanged keys.
	MissingKeys []string `json:"missingKeys,omitempty"`
	Failed      []string `json:"failed,omitempty"`
	Problem     string   `json:"problem,omitempty"`
	NextCursor  string   `json:"nextCursor,omitempty"`
}

func (r Request) Validate() error {
	if r.CheckCopies && (r.ConflictPolicy != execution.ConflictOverwriteChanged || !r.ReportUnchanged) || r.ParentID < 1 || r.Generation < 1 || r.Limit < 1 || r.Limit > MaxBatch || len(r.Keys) > r.Limit || r.Reconcile != (len(r.Keys) == 0) || !r.Reconcile && r.Cursor != "" ||
		r.Source.Kind != "S3" || (r.Destination.Kind != "S3" && r.Destination.Kind != "LOCAL") ||
		r.ConflictPolicy != execution.ConflictOverwriteSize && r.ConflictPolicy != execution.ConflictOverwriteChanged {
		return errors.New("invalid change probe")
	}
	return nil
}

func Probe(ctx context.Context, r Request, src, dst transferstore.Store) (Result, error) {
	if err := r.Validate(); err != nil {
		return Result{}, err
	}
	m, err := objectfilter.Compile(r.Scope.Filters)
	if err != nil {
		return Result{}, err
	}
	var res Result
	var candidates []transferstore.Object
	listed := r.Reconcile && r.Scope.ObjectKey == ""
	if listed {
		page, err := src.List(ctx, transferstore.ListOptions{Prefix: r.Scope.Prefix, Cursor: r.Cursor, Limit: r.Limit})
		if err != nil {
			return Result{}, err
		}
		if len(page.Objects) > r.Limit || (page.NextCursor != "" && page.NextCursor == r.Cursor) {
			return Result{}, errors.New("invalid change listing page")
		}
		res.NextCursor = page.NextCursor
		res.Checked = len(page.Objects)
		for _, o := range page.Objects {
			if r.Scope.Includes(m, o.Key) {
				if o.Size < 0 {
					return Result{}, errors.New("invalid listed object metadata")
				}
				candidates = append(candidates, o)
			}
		}
	} else {
		keys := r.Keys
		if r.Reconcile {
			keys = []string{r.Scope.ObjectKey}
		}
		res.Checked = len(keys)
		for _, k := range keys {
			if r.Scope.Includes(m, k) {
				candidates = append(candidates, transferstore.Object{Key: k})
			}
		}
	}
	// Each worker writes one slot at a time. Output stays in source order, no
	// matter which request finishes first. Node and task request limits apply.
	type outcome struct {
		copy, missing, unknown bool
		targetTag              string
		err                    error
	}
	results := make([]outcome, len(candidates))
	var heads *pageHeads
	if !r.Reconcile && len(candidates) > 1 && r.Destination.Kind == "S3" {
		heads = &pageHeads{}
	}
	var wg sync.WaitGroup
	workers := min(8, len(candidates))
	for i := range workers {
		wg.Go(func() {
			for j := i; j < len(candidates) && ctx.Err() == nil; j += workers {
				o := candidates[j]
				if !listed {
					actual, err := heads.stat(ctx, src, o.Key, sourceHead)
					if errors.Is(err, transferstore.ErrNotFound) {
						results[j].missing = true
						continue
					}
					if err != nil {
						results[j].err = err
						continue
					}
					if actual.Key != o.Key || actual.Size < 0 {
						results[j].err = errors.New("invalid object metadata")
						continue
					}
					o = actual
				}
				if !r.Scope.InTime(o) {
					continue
				}
				key, err := r.Mapping.Target(o.Key)
				if err != nil {
					results[j].err = err
					continue
				}
				// A normal delivery performs its own conditional destination check. Do
				// not turn a failed target HEAD into permission to overwrite an object.
				existing, err := heads.stat(ctx, dst, key, destinationHead)
				if err != nil && !errors.Is(err, transferstore.ErrNotFound) {
					results[j].err = fmt.Errorf("destination HEAD: %w", err)
					continue
				}
				if err != nil || existing.Size != o.Size || r.ConflictPolicy == execution.ConflictOverwriteChanged && execution.DestinationOutdated(o, existing) {
					results[j].copy = true
				} else if r.CheckCopies {
					if pair, ok := execution.CopyTags(o, existing); ok {
						results[j].targetTag = pair.Target
					} else {
						// A missing identity cannot clear an interrupted write.
						results[j].unknown = !execution.SameSimpleETag(o, existing)
					}
				}
				if results[j].copy || results[j].targetTag != "" {
					candidates[j] = transferstore.Object{Key: o.Key, Size: o.Size, ETag: o.ETag, VersionID: o.VersionID, ModifiedAt: o.ModifiedAt}
				}
			}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if heads != nil {
		res.ExtraHead = heads.used.Load()
		res.ExtraHeadWon = heads.won.Load()
	}
	for i, out := range results {
		if out.targetTag != "" {
			res.CopyChecks = append(res.CopyChecks, CopyCheck{Source: candidates[i], Target: out.targetTag})
			continue
		}
		if r.ReportUnchanged && out.err == nil && !out.copy && !out.missing && !out.unknown {
			res.Unchanged = append(res.Unchanged, candidates[i].Key)
		}
		switch {
		case out.err != nil:
			if res.Problem == "" {
				res.Problem = fmt.Sprintf("check object %q: %v", candidates[i].Key, out.err)
			}
			res.Failed = append(res.Failed, candidates[i].Key)
		case out.missing:
			res.Missing++
			res.MissingKeys = append(res.MissingKeys, candidates[i].Key)
		case out.copy:
			res.Objects = append(res.Objects, candidates[i])
		}
	}
	return res, nil
}
