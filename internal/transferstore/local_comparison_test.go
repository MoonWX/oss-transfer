package transferstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLocalComparisonByteOrderAndWindows(t *testing.T) {
	root := t.TempDir()
	want := []string{"a-0", "a.txt", "a/1", "a/b.c", "a/b/d", "a/bb", "a0", "aa", "b/child", "z", "中文/1"}
	for _, k := range want {
		p := filepath.Join(root, filepath.FromSlash(k))
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(k), 0600); err != nil {
			t.Fatal(err)
		}
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "private"), []byte("hidden"), 0600); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(outside, filepath.Join(root, "hidden"))
	s, err := NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, tc := range []struct {
		pre, after string
		want       []string
	}{
		{"", "", want}, {"a/", "", want[2:6]}, {"a", "a/1", want[3:8]}, {"a/", "a/b.c", want[4:6]},
		{"a/b", "a/b.c", want[4:6]}, {"a/b/", "a/b/d", nil}, {"a", "a.txt", want[2:8]}, {"", "a/b", want[3:]},
	} {
		for _, width := range []int{1, 2, 4, 256} {
			var keys []string
			collect := func(page []Object) error {
				if len(page) > 2 {
					t.Fatal("page too long")
				}
				for _, o := range page {
					v, err := s.Stat(t.Context(), o.Key)
					if err != nil || v.Size != int64(len(o.Key)) || o.ETag != v.ETag {
						t.Fatal(o, v, err)
					}
					keys = append(keys, o.Key)
				}
				return nil
			}
			opts := ListOptions{Prefix: tc.pre, StartAfter: tc.after, Limit: 2}
			w := comparisonWalk{store: s, opts: opts, limit: 2, emit: collect, window: width}
			if err := w.walk(t.Context(), "", 0); err != nil {
				t.Fatal(err)
			}
			if err := collect(w.page); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(keys, tc.want) {
				t.Fatalf("window %d prefix %q after %q got %v want %v", width, tc.pre, tc.after, keys, tc.want)
			}
		}
	}
	stop := errors.New("stop")
	if err := s.WalkComparison(t.Context(), ListOptions{Limit: 1}, func([]Object) error { return stop }); !errors.Is(err, stop) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.WalkComparison(ctx, ListOptions{}, func([]Object) error { return stop }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := s.WalkComparison(t.Context(), ListOptions{Prefix: "../"}, func([]Object) error { return stop }); !errors.Is(err, ErrInvalidKey) {
		t.Fatal(err)
	}
}
