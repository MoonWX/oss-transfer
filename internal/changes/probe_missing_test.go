package changes

import (
	"slices"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

func TestSyncProbeSeparatesMissingFromUnchanged(t *testing.T) {
	req := testRequest()
	req.ReportUnchanged = true
	req.Keys = []string{"in/one", "in/current", "in/two"}
	src := testStore{stat: func(key string) (transferstore.Object, error) {
		if key != "in/current" {
			return transferstore.Object{}, transferstore.ErrNotFound
		}
		return transferstore.Object{Key: key, Size: 10}, nil
	}}
	dst := testStore{stat: func(key string) (transferstore.Object, error) {
		return transferstore.Object{Key: key, Size: 10}, nil
	}}
	got, err := Probe(t.Context(), req, src, dst)
	if err != nil || got.Checked != 3 || got.Missing != 2 || !slices.Equal(got.MissingKeys, []string{"in/one", "in/two"}) ||
		!slices.Equal(got.Unchanged, []string{"in/current"}) || len(got.Failed)+len(got.Objects) != 0 {
		t.Fatal(got, err)
	}
}
