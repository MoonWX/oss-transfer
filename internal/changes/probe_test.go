package changes

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

type testStore struct {
	transferstore.Store
	stat func(string) (transferstore.Object, error)
	list func(transferstore.ListOptions) (transferstore.Page, error)
}

func (s testStore) Stat(_ context.Context, key string) (transferstore.Object, error) {
	return s.stat(key)
}

func (s testStore) List(_ context.Context, opts transferstore.ListOptions) (transferstore.Page, error) {
	return s.list(opts)
}

func testRequest() Request {
	return Request{
		ParentID: 1, Generation: 2, Limit: MaxBatch, ConflictPolicy: execution.ConflictOverwriteSize,
		Source: execution.Endpoint{Kind: "S3"}, Destination: execution.Endpoint{Kind: "S3"},
		Scope:   Scope{Prefix: "in/", Filters: []objectfilter.Rule{{Action: "EXCLUDE", Type: "GLOB", Pattern: "**/*.tmp"}}},
		Mapping: Mapping{Mode: "REPLACE_PREFIX", SourcePrefix: "in/", TargetPrefix: "out/"},
	}
}

func TestSyncProbeEventsOrderedAndReadOnly(t *testing.T) {
	r := testRequest()
	since := time.Unix(100, 0)
	until := time.Unix(200, 0)
	r.Scope.ModifiedFrom, r.Scope.ModifiedUntil = &since, &until
	r.Keys = []string{"in/new", "in/old", "in/nested/x.tmp", "in/deleted", "in/error", "in/denied", "in/big", "in/same", "outside", "in/until"}
	var srcReads, dstReads atomic.Int64
	src := testStore{stat: func(k string) (transferstore.Object, error) {
		srcReads.Add(1)
		o := transferstore.Object{Key: k, Size: 10, ModifiedAt: since, ETag: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", VersionID: "live", Metadata: map[string]string{"ignore": "for probes"}}
		switch k {
		case "in/old":
			o.ModifiedAt = since.Add(-time.Nanosecond)
		case "in/until":
			o.ModifiedAt = until
		case "in/deleted":
			return o, transferstore.ErrNotFound
		case "in/error":
			return o, errors.New("unavailable")
		case "in/new", "in/big", "in/same", "in/denied":
		default:
			t.Errorf("unexpected source HEAD %s", k)
		}
		return o, nil
	}}
	dst := testStore{stat: func(k string) (transferstore.Object, error) {
		dstReads.Add(1)
		o := transferstore.Object{Key: k, Size: 10, ETag: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}
		switch k {
		case "out/new":
			return o, transferstore.ErrNotFound
		case "out/denied":
			return o, errors.New("forbidden")
		case "out/big":
			o.Size = 11
		case "out/same":
		default:
			t.Errorf("unexpected destination HEAD %s", k)
		}
		return o, nil
	}}
	for _, policy := range []string{execution.ConflictOverwriteSize, execution.ConflictOverwriteChanged} {
		r.ConflictPolicy = policy
		got, err := Probe(t.Context(), r, src, dst)
		if err != nil || got.Missing != 1 || got.Checked != len(r.Keys) || got.Problem == "" || !slices.Equal(got.Failed, []string{"in/error", "in/denied"}) {
			t.Fatal(got, err)
		}
		want := []string{"in/new", "in/big"}
		if policy == execution.ConflictOverwriteChanged {
			want = append(want, "in/same")
		}
		var keys []string
		for _, o := range got.Objects {
			if o.VersionID != "live" || o.Metadata != nil {
				t.Fatal(o)
			}
			keys = append(keys, o.Key)
		}
		if !slices.Equal(keys, want) || srcReads.Swap(0) != 8 || dstReads.Swap(0) != 4 {
			t.Fatal(got)
		}
	}
}

func TestSyncProbeReconciliationReadsOnePageOrNamedKey(t *testing.T) {
	r := testRequest()
	r.Reconcile = true
	r.Cursor = "after"
	r.Limit = 2
	src := testStore{list: func(opts transferstore.ListOptions) (transferstore.Page, error) {
		if opts.Prefix != "in/" || opts.Cursor != "after" || opts.Limit != 2 {
			t.Fatal(opts)
		}
		return transferstore.Page{NextCursor: "next", Objects: []transferstore.Object{{Key: "in/a", Size: 1}, {Key: "in/b.tmp", Size: 1}}}, nil
	}}
	dst := testStore{stat: func(key string) (transferstore.Object, error) {
		if key != "out/a" {
			t.Error(key)
		}
		return transferstore.Object{}, transferstore.ErrNotFound
	}}
	got, err := Probe(t.Context(), r, src, dst)
	if err != nil || got.Checked != 2 || got.NextCursor != "next" || len(got.Objects) != 1 || got.Objects[0].Key != "in/a" {
		t.Fatal(got, err)
	}
	r.Cursor = ""
	r.Scope.ObjectKey = "in/a"
	src = testStore{stat: func(k string) (transferstore.Object, error) { return transferstore.Object{Key: k, Size: 1}, nil }}
	got, err = Probe(t.Context(), r, src, dst)
	if err != nil || got.Checked != 1 || got.NextCursor != "" || len(got.Objects) != 1 {
		t.Fatal(got, err)
	}
}

func TestSyncProbeInvalidPageUnderCancellationAndFences(t *testing.T) {
	r := testRequest()
	if err := r.Validate(); err == nil {
		t.Fatal("empty event probe")
	}
	r.Reconcile = true
	r.Cursor = "bad"
	for _, page := range []transferstore.Page{{NextCursor: "bad"}, {Objects: make([]transferstore.Object, MaxBatch+1)}, {Objects: []transferstore.Object{{Key: "in/x", Size: -1}}}} {
		src := testStore{list: func(transferstore.ListOptions) (transferstore.Page, error) { return page, nil }}
		if _, err := Probe(t.Context(), r, src, testStore{}); err == nil {
			t.Fatal("invalid page accepted", page)
		}
	}
	r.Reconcile = false
	r.Cursor = ""
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	for i := range MaxBatch {
		r.Keys = append(r.Keys, fmt.Sprintf("in/%d", i))
	}
	src := testStore{stat: func(k string) (transferstore.Object, error) {
		cancel()
		return transferstore.Object{}, context.Canceled
	}}
	got, err := Probe(ctx, r, src, testStore{})
	if !errors.Is(err, context.Canceled) || got.Checked != 0 || len(got.Objects) > 0 {
		t.Fatal(got, err)
	}
	for _, k := range []string{"", "\x00", "\xff", string(make([]byte, 1025))} {
		if ValidKey(k) {
			t.Fatal(k)
		}
	}
}
