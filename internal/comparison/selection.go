package comparison

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

// Older Agents reject these scopes even if a cached capability outlives
// a downgrade. A saved comparison must never resume as an unfiltered scan.
const (
	TaskPrefix = "task-prefix"
	TaskObject = "task-object"
)

type TaskSelection struct {
	SharedUnchecked bool  `json:"sharedUnchecked,omitempty"`
	TaskID          int64 `json:"taskId"`
	changes.Scope
	StartKey  string     `json:"startKey,omitempty"`
	Partition *Partition `json:"partition,omitempty"`
	EndKey    string     `json:"endKey,omitempty"`
}

func (r Request) isPrefix() bool { return r.PublicScope() == "prefix" }

// Encode new semantics in the scope as well as the capability check.
// Older executors (including on resume after a downgrade) must reject
// these requests even if they ignore unknown JSON fields.
func (r *Request) ProtectScope() {
	if r.RequiredProtocol() == PartitionProtocol {
		if !strings.HasPrefix(r.Scope, "v5-") {
			r.Scope = "v5-" + strings.TrimPrefix(r.Scope, "v4-")
		}
	} else if r.RequiredProtocol() >= EndpointProtocol && !strings.HasPrefix(r.Scope, "v4-") {
		r.Scope = "v4-" + r.Scope
	}
}

func (r Request) RequiredProtocol() int {
	if strings.HasPrefix(r.Scope, "v5-") || r.Selection != nil && r.Selection.Partition != nil {
		return PartitionProtocol
	}
	if strings.HasPrefix(r.Scope, "v4-") || r.Mode == SizeOnly || r.Checkers != 0 ||
		r.OneWay || r.Source.Kind != "S3" || r.Destination.Kind != "S3" ||
		r.Selection != nil && r.Selection.TaskID == 0 {
		return EndpointProtocol
	}
	if r.Selection != nil {
		return FilteredProtocol
	}
	return 0
}

// NeedsStorage reports whether this run needs a synchronized S3 snapshot.
// Local and public URL reads can start before any bucket has been configured.
func (r Request) NeedsStorage() bool {
	return r.Source.Kind == "S3" || r.Destination.Kind == "S3"
}

// Summary contains enough information to identify a run without copying
// URLs into history, Master assignments or API results. Only the Agent
// needs the original manifest to resume.
func (r Request) Summary() Request {
	if r.Source.Kind == "URL" && r.Source.URLManifest != "" {
		r.SourceURLCount = 1 + strings.Count(r.Source.URLManifest, "\n")
	}
	r.Source.URLManifest, r.Destination.URLManifest = "", ""
	return r
}

func (r Request) innerScope() string {
	if scope, ok := strings.CutPrefix(r.Scope, "v5-"); ok {
		return scope
	}
	return strings.TrimPrefix(r.Scope, "v4-")
}

// PublicScope retains the existing HTTP API's two scope values.
func (r Request) PublicScope() string {
	scope := r.innerScope()
	switch scope {
	case TaskObject:
		return "object"
	case TaskPrefix:
		return "prefix"
	}
	return scope
}

func (r Request) matcher() (*objectfilter.Matcher, error) {
	s := r.Selection
	scope := r.innerScope()
	if r.RequiredProtocol() == PartitionProtocol && (!strings.HasPrefix(r.Scope, "v5-") || r.Source.Kind != "S3" || s == nil || s.TaskID < 1 || s.Partition == nil || !s.Partition.valid(s.TaskID) || scope != TaskPrefix && scope != TaskObject) {
		return nil, errPartition
	}
	switch scope {
	case "prefix", "object":
		if s == nil {
			return nil, nil
		}
		if s.TaskID != 0 || len(s.Filters) == 0 && s.ModifiedFrom == nil && s.ModifiedUntil == nil || s.StartKey != "" || s.EndKey != "" {
			return nil, errors.New("invalid comparison filters")
		}
	case TaskPrefix, TaskObject:
		if s == nil || s.TaskID < 1 {
			return nil, errors.New("invalid comparison selection")
		}
	default:
		return nil, errors.New("invalid comparison scope")
	}
	if (r.isPrefix() && (s.ObjectKey != "" || s.Prefix != r.SourcePrefix)) ||
		(!r.isPrefix() && (s.Prefix != "" || s.ObjectKey != r.SourcePrefix || s.StartKey != "" || s.EndKey != "")) ||
		(s.EndKey != "" && s.StartKey >= s.EndKey) ||
		(s.ModifiedFrom != nil && s.ModifiedUntil != nil && !s.ModifiedFrom.Before(*s.ModifiedUntil)) {
		return nil, errors.New("invalid comparison selection")
	}
	return objectfilter.Compile(s.Filters)
}

func (s *TaskSelection) clone() *TaskSelection {
	if s == nil {
		return nil
	}
	c := *s
	c.Partition = s.Partition.clone()
	c.Filters = slices.Clone(s.Filters)
	if s.ModifiedFrom != nil {
		v := *s.ModifiedFrom
		c.ModifiedFrom = &v
	}
	if s.ModifiedUntil != nil {
		v := *s.ModifiedUntil
		c.ModifiedUntil = &v
	}
	return &c
}

func (r Request) sameDefinition(other Request) bool {
	a, b := r.Selection, other.Selection
	r.Selection, other.Selection = nil, nil
	if r != other {
		return false
	}
	if a == nil || b == nil {
		return a == b
	}
	equalTime := func(x, y *time.Time) bool {
		return x == y || x != nil && y != nil && x.Equal(*y)
	}
	return a.SharedUnchecked == b.SharedUnchecked && a.Partition.equal(b.Partition) && a.TaskID == b.TaskID && a.Prefix == b.Prefix && a.ObjectKey == b.ObjectKey &&
		a.StartKey == b.StartKey && a.EndKey == b.EndKey && slices.Equal(a.Filters, b.Filters) &&
		equalTime(a.ModifiedFrom, b.ModifiedFrom) && equalTime(a.ModifiedUntil, b.ModifiedUntil)
}

func (c *comparer) includeKey(sourceKey string) bool {
	if c.excluded[sourceKey] {
		return false
	}
	s := c.request.Selection
	return s == nil || (s.StartKey == "" || sourceKey > s.StartKey) &&
		(s.EndKey == "" || sourceKey <= s.EndKey) && s.Includes(c.matcher, sourceKey)
}

// Time bounds describe the source. When they apply, a target-only key has
// no source timestamp and cannot establish a match. Without time bounds,
// report extra targets that match the task's path and key range.
func (c *comparer) includeTime(source *transferstore.Object) bool {
	s := c.request.Selection
	return s == nil || s.ModifiedFrom == nil && s.ModifiedUntil == nil || source != nil && s.InTime(*source)
}
