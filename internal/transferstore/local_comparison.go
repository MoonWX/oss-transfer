package transferstore

import (
	"container/heap"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"unicode/utf8"
)

// WalkComparison emits the same byte order as a bucket listing. The transfer
// scanner and WalkDir can both yield "a/b" before "a.txt". Sorting a directory
// with "/" appended to every subdirectory corrects that order without a global
// index. Only a window of names per directory and one output page are retained.
// A very wide directory is reread for its next window, never once per output page.
func (s *Local) WalkComparison(ctx context.Context, opts ListOptions, emit func([]Object) error) error {
	limit, err := pageLimit(opts.Limit)
	if err != nil {
		return err
	}
	if opts.Prefix != "" {
		if _, err := localKey(opts.Prefix, true); err != nil {
			return err
		}
	}
	w := comparisonWalk{store: s, opts: opts, limit: limit, emit: emit, window: 65536}
	if err := w.walk(ctx, "", 0); err != nil {
		return err
	}
	if len(w.page) > 0 {
		return emit(w.page)
	}
	return ctx.Err()
}

type comparisonWalk struct {
	store         *Local
	opts          ListOptions
	limit, window int
	emit          func([]Object) error
	page          []Object
}

func (w *comparisonWalk) walk(ctx context.Context, dir string, depth int) error {
	after := ""
	for {
		names, more, err := w.names(ctx, dir, after, max(1, w.window/(depth+1)))
		if err != nil {
			return err
		}
		for i, name := range names {
			if err := ctx.Err(); err != nil {
				return err
			}
			names[i] = ""
			after = name
			key := dir + name
			if len(key) > 1024 || !utf8.ValidString(key) {
				return ErrInvalidKey
			}
			if strings.HasSuffix(name, "/") {
				path := strings.TrimSuffix(key, "/")
				if isLocalTempNamespace(ctx, w.store.root, path) {
					continue
				}
				if err := w.walk(ctx, key, depth+1); err != nil {
					return err
				}
				continue
			}
			if err := w.file(ctx, key); err != nil {
				return err
			}
		}
		if !more {
			return nil
		}
	}
}

func (w *comparisonWalk) file(ctx context.Context, key string) error {
	s := w.store
	if _, err := localKey(key, false); err != nil {
		return err
	}
	if err := s.localOperation(ctx); err != nil {
		return err
	}
	info, err := fileValue(ctx, func() (fs.FileInfo, error) { return s.root.Lstat(key) })
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return ErrSourceChanged
	}
	probe, err := isSharedProbeFile(ctx, s.root, key, info)
	if err != nil || probe {
		return err
	}
	obj, err := identityValue(ctx, func() (Object, error) { return storageObject(s.root, key, info) })
	if err != nil {
		return err
	}
	w.page = append(w.page, obj)
	if len(w.page) < w.limit {
		return nil
	}
	page := w.page
	w.page = nil
	return w.emit(page)
}

// The largest retained name is evicted first, so only the smallest names
// following the cursor survive. Never follow a directory symlink.
type comparisonNames []string

func (n comparisonNames) Len() int           { return len(n) }
func (n comparisonNames) Less(i, j int) bool { return n[i] > n[j] }
func (n comparisonNames) Swap(i, j int)      { n[i], n[j] = n[j], n[i] }
func (n *comparisonNames) Push(v any)        { *n = append(*n, v.(string)) }
func (n *comparisonNames) Pop() any          { last := len(*n) - 1; v := (*n)[last]; *n = (*n)[:last]; return v }

func (w *comparisonWalk) names(ctx context.Context, dir, after string, limit int) (comparisonNames, bool, error) {
	path := strings.TrimSuffix(dir, "/")
	if path == "" {
		path = "."
	}
	s := w.store
	if err := s.localOperation(ctx); err != nil {
		return nil, false, err
	}
	info, err := fileValue(ctx, func() (fs.FileInfo, error) { return s.root.Lstat(path) })
	if err != nil {
		return nil, false, err
	}
	if !info.IsDir() {
		return nil, false, ErrSourceChanged
	}
	f, err := fileValue(ctx, func() (*os.File, error) { return s.root.Open(path) })
	if err != nil {
		return nil, false, err
	}
	defer closeLocal(ctx, f)
	opened, err := fileValue(ctx, f.Stat)
	if err != nil {
		return nil, false, err
	}
	if !os.SameFile(info, opened) {
		return nil, false, ErrSourceChanged
	}
	var names comparisonNames
	more := false
	for {
		if err := s.localOperation(ctx); err != nil {
			return nil, false, err
		}
		entries, err := fileValue(ctx, func() ([]os.DirEntry, error) { return f.ReadDir(1024) })
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, false, err
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() {
				name += "/"
			} else if !entry.Type().IsRegular() {
				continue
			}
			if name <= after {
				continue
			}
			key := dir + name
			if !strings.HasPrefix(key, w.opts.Prefix) && !(entry.IsDir() && strings.HasPrefix(w.opts.Prefix, key)) {
				continue
			}
			if key <= w.opts.StartAfter && !(entry.IsDir() && strings.HasPrefix(w.opts.StartAfter, key)) {
				continue
			}
			if len(names) < limit {
				names = append(names, name)
			} else {
				if !more {
					heap.Init(&names)
					more = true
				}
				if name < names[0] {
					names[0] = name
					heap.Fix(&names, 0)
				}
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
	}
	slices.Sort(names)
	return names, more, nil
}
