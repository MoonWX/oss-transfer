package nodecontrol

import (
	"context"
	"errors"
	"testing"
)

// A node's open-file limit bounds the objects it moves at once: six
// descriptors each, with 1024 kept aside, up to 256 × 64.
func TestTheOpenFileLimitBoundsConcurrentObjects(t *testing.T) {
	for files, want := range map[uint64]int{1048576: 16384, 524287: 16384, 92160: 15189, 65535: 10751, 4095: 511, 1024: 0, 0: MaxObjects} {
		if got := AllowedObjects(files); got != want {
			t.Errorf("%d files: %d objects, want %d", files, got, want)
		}
	}
	for objects, want := range map[int]int{16384: 32768, 15189: 30378, 10751: 21502, 511: 2048, 0: 2048} {
		if got := IdleConnections(objects); got != want {
			t.Errorf("%d objects: %d idle connections, want %d", objects, got, want)
		}
	}
	// macOS and FreeBSD bound a process by kern.maxfilesperproc as well.
	if got := processFiles(1048575, 92160, nil); got != 92160 {
		t.Fatal(got)
	}
	if got := processFiles(10240, 92160, nil); got != 10240 {
		t.Fatal(got)
	}
	if got := processFiles(10240, 0, errors.New("unknown sysctl")); got != 10240 {
		t.Fatal(got)
	}
}

// A saved concurrency above what the limit allows runs with its child
// concurrency and the objects per child that fit.
func TestASavedConcurrencyAboveTheLimitRunsWhatFits(t *testing.T) {
	for _, test := range []struct {
		saved, want ConcurrencyConfig
		allowed     int
		reduced     bool
	}{
		{ConcurrencyConfig{256, 64}, ConcurrencyConfig{256, 41}, 10751, true},
		{ConcurrencyConfig{256, 64}, ConcurrencyConfig{256, 64}, 16384, false},
		{ConcurrencyConfig{32, 4}, ConcurrencyConfig{32, 4}, 511, false},
		{ConcurrencyConfig{256, 4}, ConcurrencyConfig{100, 1}, 100, true},
		{ConcurrencyConfig{256, 64}, ConcurrencyConfig{256, 1}, 300, true},
	} {
		got, reduced := EffectiveConcurrency(test.saved, test.allowed)
		if got != test.want || reduced != test.reduced {
			t.Errorf("%+v within %d: %+v %v", test.saved, test.allowed, got, reduced)
		}
	}
}

// Above the 1024 objects of earlier Agents, a change must fit the node's
// open-file limit; up to it, every change stays allowed.
func TestAConcurrencyChangeMustFitTheOpenFileLimitAbove1024(t *testing.T) {
	f := newFixture(t, Options{MaxConcurrentObjects: 511})
	ctx := context.Background()
	children, objects := 32, 32
	if _, err := f.controller.UpdateConfig(ctx, ConfigChange{MaxConcurrentChildren: &children, ObjectsPerChild: &objects}); err != nil {
		t.Fatal("1024 objects were refused:", err)
	}
	children = 64
	_, err := f.controller.UpdateConfig(ctx, ConfigChange{MaxConcurrentChildren: &children})
	if !errors.Is(err, ErrOpenFiles) || !errors.Is(err, ErrInvalid) || err.Error() != "invalid node setting: this node's open-file limit is too low for this many concurrent objects" {
		t.Fatal(err)
	}
	if saved, _ := f.controller.SavedConcurrency(); saved != (ConcurrencyConfig{32, 32}) {
		t.Fatal("a refused change was saved:", saved)
	}
}
