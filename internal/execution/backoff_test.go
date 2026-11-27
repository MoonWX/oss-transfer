package execution

import (
	"testing"
	"time"
)

func TestHoldsDoubleUpToAMinute(t *testing.T) {
	for n, want := range map[int]time.Duration{0: 0, 1: time.Second, 2: 2 * time.Second, 3: 4 * time.Second, 6: 32 * time.Second, 7: time.Minute, 8: time.Minute, 1000: time.Minute} {
		if got := holdFor(n); got != want {
			t.Errorf("hold after %d failures: %v, want %v", n, got, want)
		}
	}
}
