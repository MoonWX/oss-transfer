package transferstore

import "testing"

func TestALocalWritesCopyBufferFitsTheObject(t *testing.T) {
	for size, want := range map[int64]int{0: 4 << 10, 100: 4 << 10, 5000: 5000, 100 << 10: 100 << 10, 256 << 10: 256 << 10, 300 << 10: 256 << 10, 5 << 30: 256 << 10} {
		if got := localCopyBufferFor(size); got != want {
			t.Errorf("%d bytes: a buffer of %d, want %d", size, got, want)
		}
	}
}
