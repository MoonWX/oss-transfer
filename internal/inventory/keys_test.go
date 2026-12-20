package inventory

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/state"
)

func TestSealKeysTxLargeRecoverySurvivesRestart(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state.db")
	_, db := openRepo(t, path)
	keys := make([]string, 13418)
	for i := range keys {
		keys[i] = fmt.Sprintf("test/%06d", len(keys)-i)
	}
	keys[0], keys[1], keys[2] = " 中文/ spaced ", "#raw", "=a.csv"
	d := descriptor("recovery.incr", strings.Join(keys, "\n")+"\n")
	if KeyDigest(keys) != d.ContentSHA256 {
		t.Fatal("unexpected digest")
	}
	if err := db.Update(func(tx *state.Tx) error {
		if err := SealKeysTx(ctx, tx, d, keys); err != nil {
			return err
		}
		return BindTaskTx(tx, d.ID, 99, d.SpecSHA256)
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	r, db := openRepo(t, path)
	defer db.Close()
	header, err := r.Get(ctx, d.ID)
	if err != nil || header.State != "FINALIZED" || header.TaskID != 99 || header.UniqueCount != int64(len(keys)) || header.RawCount != header.UniqueCount {
		t.Fatal(header, err)
	}
	var got []string
	for n := 1; n < header.NextBatch; n++ {
		b, err := r.Batch(ctx, d.ID, n)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, b.Keys...)
	}
	if !slices.Equal(got, keys) {
		t.Fatal("batch contents changed")
	}
	var indexed []string
	for after := ""; ; {
		page, cursor, err := r.Keys(ctx, d.ID, after, MaxBatchKeys)
		if err != nil {
			t.Fatal(err)
		}
		indexed = append(indexed, page...)
		if len(page) < MaxBatchKeys {
			break
		}
		if cursor == after {
			t.Fatal("inventory cursor stopped")
		}
		after = cursor
	}
	slices.Sort(indexed)
	slices.Sort(keys)
	if !slices.Equal(keys, indexed) {
		t.Fatal("indexed keys changed")
	}
	if err := db.Update(func(tx *state.Tx) error { return SealKeysTx(ctx, tx, d, keys) }); !errors.Is(err, ErrConflict) {
		t.Fatal("bound manifest accepted a replacement", err)
	}
}
