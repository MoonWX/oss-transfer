package objectfilter

import (
	"crypto/sha256"
	"encoding/binary"
)

// Coverage is an order-independent checksum of the selected source names,
// including multiplicities. Assignment order need not match listing order,
// and recovery tasks can split a selection among multiple destinations.
// This is a consistency check, not a proof of contents or authorization.
type Coverage struct {
	Count int64     `json:"count"`
	Sum   [8]uint32 `json:"sum"`
}

func (c *Coverage) Add(key string) {
	sum := sha256.Sum256([]byte(key))
	for i := range c.Sum {
		c.Sum[i] += binary.LittleEndian.Uint32(sum[4*i:])
	}
	c.Count++
}

func (c *Coverage) Merge(other Coverage) {
	for i := range c.Sum {
		c.Sum[i] += other.Sum[i]
	}
	c.Count += other.Count
}
