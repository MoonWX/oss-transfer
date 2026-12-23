package changes

import (
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

func TestSyncProbeCopyTagsEventsAndReconciliation(t *testing.T) {
	now := time.Unix(1700000000, 0)
	source := transferstore.Object{Key: "in/a", ETag: "content", Size: 10, ModifiedAt: now, Metadata: map[string]string{"unused": "private"}}
	target := transferstore.Object{Key: "out/a", ETag: "multipart-3", Size: 10, ModifiedAt: now}
	src := testStore{stat: func(k string) (transferstore.Object, error) { return source, nil },
		list: func(transferstore.ListOptions) (transferstore.Page, error) {
			return transferstore.Page{Objects: []transferstore.Object{source}}, nil
		}}
	dst := testStore{stat: func(k string) (transferstore.Object, error) { return target, nil }}
	for _, reconcile := range []bool{false, true} {
		req := testRequest()
		req.ConflictPolicy = execution.ConflictOverwriteChanged
		req.ReportUnchanged = true
		req.Reconcile = reconcile
		if !reconcile {
			req.Keys = []string{source.Key}
		}
		ordinary, err := Probe(t.Context(), req, src, dst)
		if err != nil || len(ordinary.Unchanged) != 1 || len(ordinary.CopyChecks) != 0 {
			t.Fatal(ordinary, err)
		}
		req.CheckCopies = true
		result, err := Probe(t.Context(), req, src, dst)
		if err != nil || len(result.CopyChecks) != 1 || len(result.Unchanged) != 0 || len(result.Objects) != 0 {
			t.Fatal(result, err)
		}
		check := result.CopyChecks[0]
		pair, _ := execution.CopyTags(source, target)
		if check.Source.Key != source.Key || check.Source.Metadata != nil || check.Target != pair.Target {
			t.Fatal(check)
		}
		original := target.ETag
		target.ETag = ""
		unknown, err := Probe(t.Context(), req, src, dst)
		target.ETag = original
		if err != nil || len(unknown.Unchanged) != 0 || len(unknown.Objects) != 0 || len(unknown.CopyChecks) != 0 {
			t.Fatal("absent target tag is not proof of a completed retry", unknown, err)
		}
		req.ConflictPolicy = execution.ConflictOverwriteSize
		if _, err := Probe(t.Context(), req, src, dst); err == nil {
			t.Fatal("size-only task accepted copy history")
		}
	}
}
