package execution

import (
	"strings"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

func TestSyncCopySameSideOnly(t *testing.T) {
	now := time.Unix(1700000000, 0)
	src := transferstore.Object{Key: "in/a", Size: 900, ETag: strings.Repeat("a", 32), ModifiedAt: now}
	dst := transferstore.Object{Key: "out/a", Size: 900, ETag: strings.Repeat("b", 32) + "-17", ModifiedAt: now.Add(time.Second)}
	first, ok := CopyTags(src, dst)
	if !ok || !ValidCopyTag(first.Source) || !ValidCopyTag(first.Target) {
		t.Fatal(first)
	}
	item := Item{ID: "one", Source: src, DestinationKey: dst.Key, PreviousCopy: &first}
	if item.destinationOutdated(dst) {
		t.Fatal("duplicate notification wrote an unchanged multipart object")
	}
	item.Source.ETag = strings.Repeat("c", 32)
	if DestinationOutdated(item.Source, dst) || !item.destinationOutdated(dst) {
		t.Fatal("new source with an older or equal timestamp missed")
	}
	for _, mutate := range []func(*transferstore.Object){
		func(o *transferstore.Object) { o.VersionID = "another-version" },
		func(o *transferstore.Object) { o.ETag = "unrelated-17" },
		func(o *transferstore.Object) { o.ETag = "" },
		func(o *transferstore.Object) { o.Key = "out/other" },
		func(o *transferstore.Object) { o.Size++ },
		func(o *transferstore.Object) {
			o.ETag = strings.Repeat("d", 32)
			o.ModifiedAt = now.Add(-time.Second)
		},
	} {
		changed := dst
		mutate(&changed)
		if item.destinationOutdated(changed) {
			t.Fatal("previous receipt replaced an external write", changed)
		}
	}
	dst.ETag = `"` + dst.ETag + `"`
	if !item.destinationOutdated(dst) {
		t.Fatal("quoting broke receipt match")
	}
	item.Source.ETag = ""
	if item.destinationOutdated(dst) {
		t.Fatal("unknown source identity caused a replacement")
	}
	dst.ETag = src.ETag
	if _, ok := CopyTags(src, dst); ok {
		t.Fatal("stored redundant simple ETags")
	}
	dst.ETag = "local:target"
	if _, ok := CopyTags(src, dst); !ok {
		t.Fatal("missing local fingerprint")
	}
}

func TestSyncCopyIsPartOfImmutableWork(t *testing.T) {
	old := transferstore.Object{Key: "a", Size: 10, ETag: "old-2"}
	destination := transferstore.Object{Key: "b", Size: 10, ETag: "uploaded-3"}
	proof, _ := CopyTags(old, destination)
	job := Job{ChildID: "1-1", ParentID: 1, Number: 1, Generation: 1, Source: Endpoint{Kind: "S3"}, Destination: Endpoint{Kind: "S3"}, ConflictPolicy: ConflictOverwriteChanged, Items: []Item{{ID: "item", Source: old, DestinationKey: "b"}}}
	item := &job.Items[0]
	item.Source.ETag = "new-4"
	a, err := validate(job)
	if err != nil {
		t.Fatal(err)
	}
	item.PreviousCopy = &proof
	if b, err := validate(job); err != nil || a == b {
		t.Fatal("receipt missing from work identity", err)
	}
	job.ConflictPolicy = ConflictOverwriteSize
	if _, err = validate(job); err == nil {
		t.Fatal("size-only work accepted a receipt")
	}
	job.ConflictPolicy = ConflictOverwriteChanged
	item.Source = old
	if _, err = validate(job); err == nil {
		t.Fatal("unchanged source accepted")
	}
	item.Source.ETag = "new-4"
	proof.Target = "bad"
	if _, err = validate(job); err == nil {
		t.Fatal("invalid fingerprint accepted")
	}
}

func TestSyncCopyBindsOverwriteToObservedDestination(t *testing.T) {
	now := time.Unix(1700000000, 0)
	src, dst := newMemoryStore(), newMemoryStore()
	first := src.put("a", []byte("old"), "", now)
	actual := dst.put("b", []byte("old"), "", now)
	proof, ok := PublishedCopy(first, actual)
	if !ok {
		t.Fatal("missing copy proof")
	}
	current := src.put("a", []byte("new"), "changed-2", now)
	item := Item{ID: "one", Source: current, DestinationKey: "b", PreviousCopy: &proof}
	job := Job{ConflictPolicy: ConflictOverwriteChanged, Source: Endpoint{Kind: "S3"}, Destination: Endpoint{Kind: "S3"}}
	result := (&Engine{}).copyItem(t.Context(), job, item, src, dst)
	guard := dst.writes["b"].ReplaceOnly
	if result.Status != ItemSucceeded || guard == nil || guard.Key != actual.Key || guard.ETag != actual.ETag {
		t.Fatal("receipt lost at write", result, guard)
	}
}
