package task

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/state"
)

// Group short keys so the store can compress common prefixes. Very long
// names keep their bounded single-key index instead of inflating every
// read and rewrite of a page.
const (
	packedCopyKeyLimit = 128
	copyPageSize       = 32
	copyUpdateLimit    = 512
)

// Shared only within one observation or history transaction. The last
// publication of each key wins. Bounded flushes never commit on their own.
type copyPageUpdates map[string]int

// A row's suffix is its inclusive lower bound, independent of deletions.
// The first page starts at "" so descending inserts can share it too.
// Existing single-key indexes use /k and /h. All three share task cleanup.
func copyPagePrefix(id int64) string { return key(id) + "/s" }

type copyPage struct {
	lower, last string
	children    map[string]int
}

func readCopyPage(tx *state.Tx, prefix, name string) (page copyPage, err error) {
	// ScanReverse excludes its start. Object keys never contain NUL.
	err = tx.ScanReverse(syncCopyTags, prefix+name+"\x00", 1, func(row string, raw json.RawMessage) error {
		lower, ok := strings.CutPrefix(row, prefix)
		if !ok {
			return nil
		}
		if err := json.Unmarshal(raw, &page.children); err != nil {
			return err
		}
		if len(page.children) == 0 || len(page.children) > copyPageSize {
			return ErrConflict
		}
		page.lower = lower
		for k, n := range page.children {
			if k < lower || n < 1 || len(k) > packedCopyKeyLimit || !changes.ValidKey(k) {
				return ErrConflict
			}
			page.last = max(page.last, k)
		}
		return nil
	})
	return page, err
}

// Apply all updates to each affected page together, from right to left.
// Splitting a page never changes the range of an unprocessed key. A zero
// child removes the reference in the same transaction as the new receipt.
func (updates copyPageUpdates) flush(tx *state.Tx, id int64) error {
	if len(updates) == 0 {
		return nil
	}
	prefix := copyPagePrefix(id)
	keys := slices.Sorted(maps.Keys(updates))
	for len(keys) > 0 {
		page, err := readCopyPage(tx, prefix, keys[len(keys)-1])
		if err != nil {
			return err
		}
		if page.children == nil {
			page.children = make(map[string]int)
		}
		first, _ := slices.BinarySearch(keys, page.lower)
		changed := false
		for _, k := range keys[first:] {
			n := updates[k]
			if page.children[k] == n {
				continue
			}
			changed = true
			if n == 0 {
				delete(page.children, k)
			} else {
				page.children[k] = n
			}
		}
		keys = keys[:first]
		if changed {
			if err := page.save(tx, prefix); err != nil {
				return err
			}
		}
	}
	clear(updates)
	return nil
}

func (p copyPage) save(tx *state.Tx, prefix string) error {
	if len(p.children) == 0 {
		return tx.Delete(syncCopyTags, prefix+p.lower)
	}
	if len(p.children) > copyPageSize {
		keys := slices.Sorted(maps.Keys(p.children))
		for len(keys) > copyPageSize {
			left := make(map[string]int, copyPageSize/2)
			for _, k := range keys[:copyPageSize/2] {
				left[k] = p.children[k]
				delete(p.children, k)
			}
			if err := tx.Put(syncCopyTags, prefix+p.lower, left); err != nil {
				return err
			}
			keys = keys[copyPageSize/2:]
			p.lower = keys[0]
		}
	}
	return tx.Put(syncCopyTags, prefix+p.lower, p.children)
}
