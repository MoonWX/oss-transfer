package task

import (
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"path/filepath"
	"testing"
)

func TestMasterRejectsUnfilteredScanPage(t *testing.T) {
	db, r := openTest(t, filepath.Join(t.TempDir(), "master.db"))
	defer db.Close()
	spec := testSpec()
	spec.Filters = []objectfilter.Rule{{Action: "EXCLUDE", Type: "GLOB", Pattern: "*.tmp"}}
	p, _, err := r.Create(spec, "filtered")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Assign(p.ID, p.Generation, 1, append(objects("ok"), objects("bad.tmp")...)); err == nil {
		t.Fatal("excluded key assigned")
	}
	if _, err = r.Assign(p.ID, p.Generation, 1, objects("ok")); err != nil {
		t.Fatal(err)
	}
	spec.Filters[0].Pattern = "*"
	if _, _, err = r.Create(spec, "filtered"); err != ErrConflict {
		t.Fatal(err)
	}
}
