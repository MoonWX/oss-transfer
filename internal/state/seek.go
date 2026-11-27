package state

import "errors"

// SeekKeys walks a bucket with one cursor that seeks instead of stepping: it
// seeks to the first key at or after seek, passes it to fn, and seeks to the
// key fn returns next, until fn returns "" or the bucket ends. Each key fn
// returns must sort after the key it was given. Values are neither decoded
// nor copied, and nested buckets are not visited.
func (t *Tx) SeekKeys(bucket, seek string, fn func(key string) (next string, err error)) error {
	b := t.tx.Bucket([]byte(bucket))
	if b == nil {
		return nil
	}
	c := b.Cursor()
	k, v := c.Seek([]byte(seek))
	for k != nil {
		if v == nil {
			k, v = c.Next()
			continue
		}
		key := string(k)
		next, err := fn(key)
		if err != nil || next == "" {
			return err
		}
		if next <= key {
			return errors.New("key seek must move forward")
		}
		k, v = c.Seek([]byte(next))
	}
	return nil
}
