package comparison

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
)

func scopedRequest() Request {
	r := request()
	r.Scope = TaskPrefix
	r.Selection = &TaskSelection{TaskID: 42, Scope: changes.Scope{Prefix: r.SourcePrefix, Filters: []objectfilter.Rule{
		{Action: "INCLUDE", Type: "GLOB", Pattern: "objects/00?"},
		{Action: "EXCLUDE", Type: "REGEX", Pattern: "(001|003)$"},
		{Action: "INCLUDE", Type: "PREFIX", Pattern: "new/"},
	}}}
	return r
}

func TestTaskSelectionFiltersBothSidesBeforeReads(t *testing.T) {
	for _, mode := range []string{"metadata", "content"} {
		t.Run(mode, func(t *testing.T) {
			r := scopedRequest()
			r.Mode = mode
			a, b := newEngineStore(), newEngineStore()
			for _, key := range []string{"objects/000", "objects/001", "objects/002", "new/字 +", "other/a"} {
				a.put("src/"+key, "alpha")
			}
			for _, key := range []string{"objects/000", "objects/001", "objects/003", "new/字 +", "other/b", "new/extra"} {
				b.put("backup/"+key, "alpha")
			}
			rejectUnselected := func(_ context.Context, key string) error {
				switch key {
				case "src/objects/001", "src/objects/003", "backup/objects/001", "backup/objects/003", "src/other/a", "src/other/b", "backup/other/a", "backup/other/b":
					t.Errorf("read metadata outside task scope: %s", key)
				}
				return nil
			}
			a.statHook, b.statHook = rejectUnselected, rejectUnselected
			var seen []string
			for _, row := range collect(t, r, a, b) {
				seen = append(seen, row.Key+"="+row.Status)
			}
			if !slices.Equal(seen, []string{"new/extra=EXTRA_TARGET", "new/字 +=MATCH", "objects/000=MATCH", "objects/002=MISSING_TARGET"}) {
				t.Fatal(seen)
			}
			var want int64
			if mode == "content" {
				want = 2
			}
			// Content mode verifies both selected pairs again after streaming.
			if a.stats.Load() != 4+want || b.stats.Load() != 4+want {
				t.Fatalf("unexpected HEADs: %d %d", a.stats.Load(), b.stats.Load())
			}
			if a.opens.Load() != want || b.opens.Load() != want {
				t.Fatal(a.opens.Load(), b.opens.Load())
			}
			var after []string
			err := Run(t.Context(), r, a, b, nil, RunOptions{StartAfter: "new/字 +"}, func(row Row) error { after = append(after, row.Key); return nil })
			if err != nil || !slices.Equal(after, []string{"objects/000", "objects/002"}) {
				t.Fatal(err, after)
			}
		})
	}
}

func TestTaskSelectionRangesAndSourceTime(t *testing.T) {
	r := scopedRequest()
	from := time.Date(2026, 1, 1, 10, 0, 0, 123, time.FixedZone("example", 8*3600))
	until := from.Add(time.Hour)
	r.Selection.ModifiedFrom, r.Selection.ModifiedUntil = &from, &until
	r.Selection.StartKey, r.Selection.EndKey = "src/new/a", "src/new/f"
	a, b := newEngineStore(), newEngineStore()
	for i, stamp := range []time.Time{from, from.Add(-time.Nanosecond), from, until, until.Add(-time.Nanosecond), from, from} {
		name := "new/" + string(rune('a'+i))
		a.putObject("src/"+name, engineObject{data: []byte("yes"), modified: stamp})
		b.put("backup/"+name, "yes")
	}
	b.put("backup/new/da", "target-only")
	var keys []string
	for _, row := range collect(t, r, a, b) {
		keys = append(keys, row.Key)
	}
	if !slices.Equal(keys, []string{"new/c", "new/e", "new/f"}) || a.stats.Load() != 3 || b.stats.Load() != 3 {
		t.Fatal(keys, a.stats.Load(), b.stats.Load())
	}
}

func TestTaskSelectionSingleObject(t *testing.T) {
	r := scopedRequest()
	r.Scope = TaskObject
	r.SourcePrefix, r.DestinationPrefix = "objects/002", "archive/renamed"
	r.Selection.Prefix, r.Selection.ObjectKey = "", r.SourcePrefix
	a, b := newEngineStore(), newEngineStore()
	a.put(r.SourcePrefix, "a")
	b.put(r.DestinationPrefix, "a")
	if rows := collect(t, r, a, b); len(rows) != 1 || rows[0].Status != StatusMatch {
		t.Fatal(rows)
	}
	r.Selection.Filters[0].Pattern = "other/**"
	if len(collect(t, r, a, b)) != 0 || a.stats.Load() != 2 || b.stats.Load() != 2 {
		t.Fatal("read excluded key")
	}
	r.Selection.Filters[0].Pattern = "objects/00?"
	from := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	r.Selection.ModifiedFrom = &from
	if len(collect(t, r, a, b)) != 0 || b.stats.Load() != 2 {
		t.Fatal("target read outside source time")
	}
	a.remove(r.SourcePrefix)
	if len(collect(t, r, a, b)) != 0 {
		t.Fatal("missing source has no time to match")
	}
}

func TestTaskSelectionRejectsIncompleteRequests(t *testing.T) {
	for _, change := range []func(*Request){
		func(r *Request) { r.Scope = "prefix" },
		func(r *Request) { r.Selection = nil },
		func(r *Request) { r.Selection.TaskID = 0 },
		func(r *Request) { r.Selection.Prefix = "unexpected" },
		func(r *Request) { r.Selection.Filters[1].Pattern = "(" },
		func(r *Request) { r.Selection.StartKey = "b"; r.Selection.EndKey = "a" },
		func(r *Request) { r.Scope = TaskObject },
	} {
		r := scopedRequest()
		change(&r)
		if Validate(r) == nil {
			t.Fatalf("accepted %+v", r)
		}
	}
}

func TestTaskSelectionDurableIdentityAndResume(t *testing.T) {
	h := newHarness(t)
	a, b := newEngineStore(), newEngineStore()
	for _, k := range []string{"objects/000", "objects/001", "objects/002"} {
		a.put("src/"+k, "body")
	}
	r := scopedRequest()
	from := time.Date(2025, 1, 1, 12, 34, 56, 123456789, time.FixedZone("example", 8*3600))
	r.Selection.ModifiedFrom = &from
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var original Request
	if err = json.Unmarshal(raw, &original); err != nil || !original.sameDefinition(r) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered := make(chan struct{})
	a.statHook = func(c context.Context, key string) error {
		if key != "src/objects/002" {
			return nil
		}
		close(entered)
		select {
		case <-c.Done():
			return c.Err()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	m := h.open(storesFactory(a, b))
	p, err := m.Start(r)
	if err != nil {
		t.Fatal(err)
	}
	<-entered
	r.Selection.Filters[0].Pattern = "corrupted"
	p.Selection.Filters[0].Pattern = "corrupted"
	m.Close()
	a.statHook = nil
	m = h.open(storesFactory(a, b))
	waitWorkers(t, m)
	got, err := m.Get(original.ID, 0, 5)
	if err != nil || !got.Request.sameDefinition(original) {
		t.Fatal(err, got)
	}
	if got.Status != StateCompleted {
		if !got.Resumable {
			t.Fatal(got)
		}
		if _, err = m.Resume(original.ID, storesFactory(a, b)); err != nil {
			t.Fatal(err)
		}
		waitWorkers(t, m)
	}
	p, err = m.Start(original)
	if err != nil || p.Status != StateCompleted || p.Compared != 2 || p.Missing != 2 {
		t.Fatal(err, p)
	}
	if _, err = m.Start(r); err == nil {
		t.Fatal("new filters reused comparison ID")
	}
}
