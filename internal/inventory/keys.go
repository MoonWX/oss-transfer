package inventory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/MoonWX/oss-transfer/internal/state"
)

// KeyDigest uses the same newline-delimited encoding as import-inventory.
func KeyDigest(keys []string) string {
	h := sha256.New()
	for _, k := range keys {
		h.Write([]byte(k))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// SealKeysTx stores a Master-generated, distinct key list inside the same
// transaction as its new parent. No half-uploaded inventory survives an error.
func SealKeysTx(ctx context.Context, tx *state.Tx, d Descriptor, keys []string) error {
	if len(keys) == 0 || len(keys) > MaxRawKeys {
		return ErrInvalid
	}
	h, err := BeginTx(tx, d)
	if err != nil {
		return err
	}
	if h.NextBatch != 1 || h.State != "UPLOADING" {
		return ErrConflict
	}
	for len(keys) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		part := keys[:min(len(keys), MaxBatchKeys)]
		for _, key := range part {
			if err := ValidateKey(key); err != nil {
				return err
			}
		}
		if err := putTx(tx, Batch{ID: d.ID, Number: h.NextBatch, Keys: part}, &h); err != nil {
			return err
		}
		keys = keys[len(part):]
	}
	return sealTx(tx, Seal{ID: d.ID, BatchCount: h.NextBatch - 1, UniqueCount: h.RawCount}, &h)
}
