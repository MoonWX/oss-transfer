package transferstore

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalFinalizationChecksLengthAndGuardsPublication(t *testing.T) {
	root := t.TempDir()
	store, err := NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	name := filepath.Join(root, "target")
	if err := os.WriteFile(name, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	original := func() {
		v, err := os.ReadFile(name)
		if err != nil || string(v) != "original" {
			t.Fatalf("premature publication: %q, %v", v, err)
		}
	}
	for _, test := range []struct {
		payload string
		abort   bool
		want    error
		calls   int
	}{
		{"abc", false, ErrSizeMismatch, 0},
		{"abcde", false, ErrSizeMismatch, 0},
		{"data", true, context.Canceled, 1},
		{"data", false, nil, 1},
	} {
		var calls, syncs int
		result, err := store.Write(context.Background(), "target", strings.NewReader(test.payload), WriteOptions{
			Size: 4, Overwrite: true,
			BeforeFinalize: func(context.Context) error {
				original()
				calls++
				if test.abort {
					return context.Canceled
				}
				return nil
			},
			FileSynced: func() {
				original()
				if calls != 1 {
					t.Fatal("sync before admission")
				}
				syncs++
			},
		})
		if !errors.Is(err, test.want) || calls != test.calls || result.Committed != (test.want == nil) {
			t.Fatalf("%+v: %v, %v, calls=%d", test, result, err, calls)
		}
		if err != nil {
			if syncs != 0 {
				t.Fatal("sync after rejection")
			}
			original()
		} else if data, err := os.ReadFile(name); err != nil || string(data) != "data" || syncs != 1 {
			t.Fatalf("syncs=%d, data=%q, err=%v", syncs, data, err)
		}
		if files, err := os.ReadDir(root); err != nil || len(files) != 1 {
			t.Fatalf("uncollected staging files: %v %v", files, err)
		}
	}
}

func TestMultipartFinalizationAbortKeepsSinglePUTInline(t *testing.T) {
	api := newProtocolS3(t)
	dst := api.store(t)
	var admissions int
	reject := func(context.Context) error {
		admissions++
		api.mu.Lock()
		defer api.mu.Unlock()
		if api.completed != 0 || api.partAttempts[1] != 1 || api.partAttempts[2] != 1 {
			t.Fatalf("got admission outside completion boundary: %v, completed %d", api.partAttempts, api.completed)
		}
		return context.Canceled
	}
	opts := WriteOptions{Size: 3, Overwrite: true, BeforeFinalize: reject}
	if result, err := dst.Write(context.Background(), "single", strings.NewReader("abc"), opts); err != nil || !result.Committed || admissions != 0 {
		t.Fatal(result, err, admissions)
	}
	data := bytes.Repeat([]byte("x"), int(minPartSize+1))
	opts.Size = int64(len(data))
	result, err := dst.Write(context.Background(), "multi", bytes.NewReader(data), opts)
	if !errors.Is(err, context.Canceled) || result.Committed || admissions != 1 {
		t.Fatal(result, err, admissions)
	}
	api.mu.Lock()
	defer api.mu.Unlock()
	if _, published := api.objects["multi"]; published || api.completed != 0 || api.aborted != 1 {
		t.Fatalf("published=%t, complete=%d, abort=%d", published, api.completed, api.aborted)
	}
}
