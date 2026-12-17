package comparison

import (
	"errors"
	"slices"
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
	TaskID int64 `json:"taskId"`
	changes.Scope
	StartKey string `json:"startKey,omitempty"`
	EndKey   string `json:"endKey,omitempty"`
}

func (r Request) isPrefix() bool { return r.Scope == "prefix" || r.Scope == TaskPrefix }

// PublicScope retains the existing HTTP API's two scope values.
func (r Request) PublicScope() string {
	switch r.Scope {
	case TaskObject:
		return "object"
	case TaskPrefix:
		return "prefix"
	}
	return r.Scope
}

func (r Request) matcher() (*objectfilter.Matcher, error) {
	s := r.Selection
	if s == nil && (r.Scope == "prefix" || r.Scope == "object") {
		return nil, nil
	}
	if s == nil || s.TaskID < 1 ||
		(r.Scope != TaskPrefix && r.Scope != TaskObject) ||
		(r.Scope == TaskPrefix && (s.ObjectKey != "" || s.Prefix != r.SourcePrefix)) ||
		(r.Scope == TaskObject && (s.Prefix != "" || s.ObjectKey != r.SourcePrefix || s.StartKey != "" || s.EndKey != "")) ||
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
	return a.TaskID == b.TaskID && a.Prefix == b.Prefix && a.ObjectKey == b.ObjectKey &&
		a.StartKey == b.StartKey && a.EndKey == b.EndKey && slices.Equal(a.Filters, b.Filters) &&
		equalTime(a.ModifiedFrom, b.ModifiedFrom) && equalTime(a.ModifiedUntil, b.ModifiedUntil)
}

func (c *comparer) includeKey(sourceKey string) bool {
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
