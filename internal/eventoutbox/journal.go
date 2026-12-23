// Package eventoutbox stores validated notifications until the destination
// broker acknowledges them. It never persists HTTP headers or credentials.
package eventoutbox

import (
	"errors"
	"fmt"
	"math"

	"github.com/MoonWX/oss-transfer/internal/state"
)

const (
	Bucket      = "event-publications"
	MaxMessage  = 2 << 20
	maxMessages = 100_000
	maxBytes    = 128 << 20
)

var (
	ErrFull    = errors.New("event journal is full")
	ErrInvalid = errors.New("invalid event journal record")
	ErrOwner   = errors.New("pending notifications belong to another queue")
)

// A Journal is exclusively drained by one Pump. The optional fence runs
// inside each read and acknowledgement transaction, never across network I/O.
type Journal struct {
	DB     *state.Store
	Prefix string
	Owner  string
	Fence  func(*state.Tx) error
}

type cursor struct {
	Owner string
	Done  uint64
	Last  uint64
	Bytes int64
}

type Stats struct {
	Pending uint64
	Bytes   int64
}

func (j Journal) cursor(tx *state.Tx) (cursor, error) {
	var c cursor
	if j.Owner == "" || j.Prefix == "" {
		return c, ErrInvalid
	}
	if j.Fence != nil {
		if err := j.Fence(tx); err != nil {
			return c, err
		}
	}
	ok, err := tx.Get(Bucket, j.Prefix+"cursor", &c)
	if err != nil {
		return c, err
	}
	if ok && (c.Owner == "" || c.Done > c.Last || c.Bytes < 0 || (c.Done == c.Last) != (c.Bytes == 0)) {
		return c, ErrInvalid
	}
	if c.Done != c.Last && c.Owner != j.Owner {
		return c, ErrOwner
	}
	c.Owner = j.Owner
	return c, nil
}

func (j Journal) Stats() (Stats, error) {
	var s Stats
	err := j.DB.View(func(tx *state.Tx) error {
		c, err := j.cursor(tx)
		if err == nil {
			s = Stats{Pending: c.Last - c.Done, Bytes: c.Bytes}
		}
		return err
	})
	return s, err
}

func (j Journal) CanAccept() bool {
	s, err := j.Stats()
	return err == nil && s.Pending < maxMessages && s.Bytes <= maxBytes-MaxMessage
}

// ProbeWrite checks recovery after an I/O failure. Only run it while the
// journal is marked unhealthy, never on the normal health-check path.
func (j Journal) ProbeWrite() error {
	return j.DB.Update(func(tx *state.Tx) error {
		if _, err := j.cursor(tx); err != nil {
			return err
		}
		// Tx.Put deliberately skips identical values. Touch a reserved
		// key and remove it in this transaction to force a real commit.
		name := j.Prefix + "probe"
		if err := tx.Put(Bucket, name, true); err != nil {
			return err
		}
		return tx.Delete(Bucket, name)
	})
}

func (j Journal) key(n uint64) string {
	return fmt.Sprintf("%s%020d", j.Prefix, n)
}

// Append is in the caller's transaction so scope checks, credential rotation,
// recycle and publication are ordered by the same lock. The returned ticket
// is only valid after that transaction has durably committed.
func (j Journal) Append(tx *state.Tx, body []byte) (uint64, error) {
	if len(body) == 0 || len(body) > MaxMessage {
		return 0, ErrInvalid
	}
	c, err := j.cursor(tx)
	if err != nil {
		return 0, err
	}
	if c.Last == math.MaxUint64 || c.Last-c.Done >= maxMessages || c.Bytes > maxBytes-int64(len(body)) {
		return 0, ErrFull
	}
	c.Last++
	c.Bytes += int64(len(body))
	if err := tx.Put(Bucket, j.key(c.Last), body); err != nil {
		return 0, err
	}
	return c.Last, tx.Put(Bucket, j.Prefix+"cursor", c)
}

type batch struct {
	after  uint64
	bodies [][]byte
	bytes  int64
}

func (j Journal) read(limit int) (b batch, err error) {
	err = j.DB.View(func(tx *state.Tx) error {
		c, err := j.cursor(tx)
		if err != nil {
			return err
		}
		b.after = c.Done
		for n := c.Done; n < c.Last && len(b.bodies) < limit; n++ {
			var body []byte
			ok, err := tx.Get(Bucket, j.key(n+1), &body)
			if err != nil {
				return err
			}
			if !ok || len(body) == 0 || len(body) > MaxMessage {
				return ErrInvalid
			}
			if b.bytes+int64(len(body)) > MaxMessage {
				break
			}
			b.bytes += int64(len(body))
			b.bodies = append(b.bodies, body)
		}
		if b.bytes > c.Bytes || (b.after+uint64(len(b.bodies)) == c.Last) != (b.bytes == c.Bytes) {
			return ErrInvalid
		}
		return nil
	})
	return
}

// Never reuse ticket numbers, even when empty. A stale reply cannot retire
// the head of a newer batch. A crash between confirmation and this commit
// causes duplicate key hints, which the task coordinator can coalesce.
func (j Journal) settle(b batch) error {
	return j.DB.Update(func(tx *state.Tx) error {
		c, err := j.cursor(tx)
		if err != nil {
			return err
		}
		if c.Done != b.after || uint64(len(b.bodies)) > c.Last-c.Done || b.bytes > c.Bytes {
			return ErrInvalid
		}
		for range b.bodies {
			c.Done++
			if err := tx.Delete(Bucket, j.key(c.Done)); err != nil {
				return err
			}
		}
		c.Bytes -= b.bytes
		return tx.Put(Bucket, j.Prefix+"cursor", c)
	})
}
