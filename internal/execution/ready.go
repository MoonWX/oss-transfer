package execution

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/MoonWX/oss-transfer/internal/state"
)

// ReadyParent is a parent task with a child ready to run on this node, as the
// ready index lists it. Listing it decodes no child record: FirstChild comes
// from the index key, and Fence is the parent's small fence record.
type ReadyParent struct {
	ParentID int64
	// FirstChild is the parent's ready child with the lowest number.
	FirstChild string
	// Fence is the parent's fence, when Fenced; a parent has one from the
	// first child it accepted.
	Fence  ParentFence
	Fenced bool
}

// ParentLoad counts one parent's children in this node's ready and running
// indexes: those waiting for a run slot, of any generation, and those running.
type ParentLoad struct {
	Queued, Running int
}

// readyParentEnd sorts after every child of parent in the ready index and
// before the next parent's children: child numbers have at most 19 digits.
func readyParentEnd(parent int64) string {
	return fmt.Sprintf("%020d/99999999999999999999", parent)
}

// readyKey reads a parent and child ID from a ready or running index key.
func readyKey(key string) (int64, string, error) {
	parentText, numberText, ok := strings.Cut(key, "/")
	if !ok || len(parentText) != 20 || len(numberText) != 20 {
		return 0, "", errors.New("invalid execution index key")
	}
	parent, err := strconv.ParseInt(parentText, 10, 64)
	if err != nil || parent < 1 {
		return 0, "", errors.New("invalid execution index key")
	}
	number, err := strconv.ParseInt(numberText, 10, 64)
	if err != nil || number < 1 {
		return 0, "", errors.New("invalid execution index key")
	}
	return parent, fmt.Sprintf("%d-%d", parent, number), nil
}

// ReadyParents lists the parents that have a ready child, in parent order
// after parent after (from the first when after is 0), for at most limit
// parents. complete reports that no parent with a ready child follows the
// last one listed. One read transaction seeks once per parent and reads only
// index keys and parent fences, never a child record.
func (r *Repository) ReadyParents(ctx context.Context, after int64, limit int) (parents []ReadyParent, complete bool, err error) {
	if after < 0 || limit < 1 {
		return nil, false, errors.New("invalid ready parent page")
	}
	err = r.db.View(func(tx *state.Tx) error {
		parents, complete = nil, true
		return tx.SeekKeys(readyBucket, readyParentEnd(after), func(key string) (string, error) {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			if len(parents) == limit {
				complete = false
				return "", nil
			}
			parentID, child, err := readyKey(key)
			if err != nil {
				return "", err
			}
			fence, fenced, err := parent(tx, parentID)
			if err != nil {
				return "", err
			}
			parents = append(parents, ReadyParent{ParentID: parentID, FirstChild: child, Fence: fence, Fenced: fenced})
			return readyParentEnd(parentID), nil
		})
	})
	return parents, complete, err
}

// ReadyChildren returns a parent's ready children in number order after child
// after (from its first ready child when after is empty), for at most limit
// children. It never reads another parent's children.
func (r *Repository) ReadyChildren(ctx context.Context, parentID int64, after string, limit int) ([]Record, error) {
	if parentID < 1 || limit < 1 || limit > 256 {
		return nil, errors.New("invalid ready child page")
	}
	prefix := fmt.Sprintf("%020d/", parentID)
	afterKey := ""
	if after != "" {
		var err error
		if afterKey, err = jobKey(after); err != nil {
			return nil, err
		}
		if !strings.HasPrefix(afterKey, prefix) {
			return nil, errors.New("ready child cursor belongs to another parent")
		}
	}
	var out []Record
	err := r.db.View(func(tx *state.Tx) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return tx.Scan(readyBucket, prefix, afterKey, limit, func(_ string, raw json.RawMessage) error {
			var child string
			if err := json.Unmarshal(raw, &child); err != nil {
				return err
			}
			job, err := load(tx, child)
			if err != nil {
				return err
			}
			if !runnable(job) {
				return errors.New("inconsistent execution ready index")
			}
			out = append(out, job)
			return nil
		})
	})
	return out, err
}

// Loads is what this node holds: its unfinished child tasks of every task
// against their bound, and the listed parents' queued and running children.
type Loads struct {
	Unfinished, MaxUnfinished int64
	Parents                   map[int64]ParentLoad
}

// ParentLoads counts each listed parent's ready and running children on this
// node in one read transaction, from index keys alone.
func (r *Repository) ParentLoads(ctx context.Context, parentIDs []int64) (map[int64]ParentLoad, error) {
	loads, err := r.Loads(ctx, parentIDs)
	return loads.Parents, err
}

// Loads reads the node's unfinished child tasks and each listed parent's
// queued and running children in one read transaction, from the admission
// counter and index keys alone.
func (r *Repository) Loads(ctx context.Context, parentIDs []int64) (Loads, error) {
	loads := Loads{MaxUnfinished: r.maxPending, Parents: make(map[int64]ParentLoad, len(parentIDs))}
	err := r.db.View(func(tx *state.Tx) error {
		var current usage
		if _, err := tx.Get(metaBucket, "usage", &current); err != nil {
			return err
		}
		loads.Unfinished = current.Pending
		for _, id := range parentIDs {
			if _, counted := loads.Parents[id]; counted || id < 1 {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			prefix := fmt.Sprintf("%020d/", id)
			var load ParentLoad
			for _, index := range []struct {
				bucket string
				count  *int
			}{{readyBucket, &load.Queued}, {runningBucket, &load.Running}} {
				if err := tx.ScanKeys(index.bucket, prefix, "", math.MaxInt, func(string, int64) error {
					*index.count++
					return nil
				}); err != nil {
					return err
				}
			}
			loads.Parents[id] = load
		}
		return nil
	})
	return loads, err
}
