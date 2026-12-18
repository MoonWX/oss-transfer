package execution

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

func TestAdaptiveUploadMemoryBackpressure(t *testing.T) {
	e := &Engine{}
	a := objectProgress{slot: &objectSlot{engine: e}}
	b := objectProgress{slot: &objectSlot{engine: e}}
	for range 3 {
		a.Phase(transferstore.PhaseUploadBuffer, 1)
	}
	b.Phase(transferstore.PhaseUploadBuffer, 1)
	if e.bufferWaiters.Load() != 2 {
		t.Fatal("parts counted as objects")
	}
	for range 3 {
		a.Phase(transferstore.PhaseUploadBuffer, -1)
	}
	if e.bufferWaiters.Load() != 1 {
		t.Fatal("forgot the other object")
	}
	b.Phase(transferstore.PhaseUploadBuffer, -1)
	if e.bufferWaiters.Load() != 0 {
		t.Fatal("waiter leaked")
	}
	var p transferPolicy
	limit, reason := 64, ""
	s := AdaptiveSample{DiskSource: "none", TransferBytesPerSecond: 150, WaitingUploadBuffers: 48}
	for range 2 {
		limit, reason = p.step(limit, 256, s, 0, true)
	}
	if limit != 64 || reason != "BUFFER_LIMIT" {
		t.Fatal(limit, reason)
	}
	s.TransferBytesPerSecond = 50
	for range 2 {
		limit, reason = p.step(limit, 256, s, 0, true)
	}
	if limit != 48 || reason != "BUFFER_PRESSURE" {
		t.Fatal(limit, reason)
	}
	s.WaitingUploadBuffers = 0
	for range 6 {
		limit, reason = p.step(limit, 256, s, 0, true)
	}
	if limit <= 48 || reason != "PROBE" {
		t.Fatal(limit, reason)
	}
}

func TestAdaptiveBufferedSourceProgressAndDrain(t *testing.T) {
	// Reproduce a throttled bucket transfer without sleeping or making
	// network requests. Most objects are waiting for memory while the
	// other uploads are reading their first parts.
	e := &Engine{
		opts:   Options{MaxConcurrentJobs: 32, WorkersPerJob: 4, AdaptiveConcurrency: true},
		active: map[string]*activeAttempt{"upload": {}}, adaptiveDone: make(chan struct{}),
	}
	e.resetAdmissionLocked()
	e.activeObjects.Store(64)
	e.bufferWaiters.Store(48)
	o := &objectProgress{slot: &objectSlot{engine: e}, targetCounted: true, rate: func(n int64) { e.transferBytes.Add(n) }}
	now := time.Unix(10, 0)
	var frame admissionFrame
	tick := func() TransferStatus {
		now = now.Add(time.Second)
		frame = e.sampleAdmission(now, frame, nil)
		return e.Transfers()
	}
	tick()
	for range 48 {
		o.readFromSource(4 << 20)
		s := tick()
		if s.Limit != 64 || s.Sample.SourceBytesPerSecond != 4<<20 || s.Sample.TransferBytesPerSecond != 0 {
			t.Fatal("mistook part buffering for stalled writes", s)
		}
	}
	// Stalled reads and writes may still trigger a reduction.
	tick()
	if s := tick(); s.Limit != 48 || s.Sample.Reason != "BUFFER_PRESSURE" {
		t.Fatal("no backpressure", s)
	}
	for range 30 {
		if s := tick(); s.Limit != 48 || s.Sample.Reason != "DRAINING" {
			t.Fatal("cut again before the first reduction took effect", s)
		}
	}
	e.activeObjects.Store(48)
	tick()
	if s := tick(); s.Limit != 36 || s.Sample.Reason != "BUFFER_PRESSURE" {
		t.Fatal("did not resume sampling", s)
	}
}

func TestAdaptiveSustainedSlowdownAtCeiling(t *testing.T) {
	for _, tc := range []struct {
		rate int64
		want int
	}{{100, 32}, {30, 24}} {
		var policy transferPolicy
		limit := 32
		for _, rate := range []int64{100, 40, tc.rate} {
			for range observationWindow {
				limit, _ = policy.step(limit, 32, AdaptiveSample{TransferBytesPerSecond: rate, DiskSource: "none"}, 0, true)
			}
			if rate == 40 && limit != 32 {
				t.Fatal("reduced on one slow window")
			}
		}
		if limit != tc.want {
			t.Fatal(limit, tc)
		}
	}
}

func TestAdaptiveProbeNeedsDemandAndSustainedImprovement(t *testing.T) {
	var p transferPolicy
	limit := 16
	reason := ""
	feed := func(rate, disk int64, busy float64, waiting int, demand bool) {
		s := AdaptiveSample{TransferBytesPerSecond: rate, DiskBytesPerSecond: disk, DiskBusyPercent: busy, DiskSource: "block"}
		limit, reason = p.step(limit, 64, s, waiting, demand)
		if limit < 1 || limit > 64 {
			t.Fatal(limit)
		}
	}
	for range 10 {
		feed(100, 98, 30, 0, false)
	}
	if limit != 16 {
		t.Fatal("grew without queued work")
	}
	feed(100, 98, 30, 0, true)
	if limit != 16 {
		t.Fatal("reacted to one measurement")
	}
	feed(100, 98, 30, 0, true)
	if limit != 20 || reason != "PROBE" {
		t.Fatal(limit, reason)
	}
	for range 2 {
		feed(130, 126, 20, 0, true)
	}
	if limit != 25 {
		t.Fatal(limit, reason)
	}
	for range 2 {
		feed(132, 127, 25, 0, true)
	}
	if limit != 20 || reason != "PLATEAU" {
		t.Fatal(limit, reason)
	}
	for range 8 {
		feed(130, 125, 20, 0, true)
	}
	if limit != 20 {
		t.Fatal("probe cooldown ignored", limit)
	}
	for range 2 {
		feed(80, 60, 98, 0, true)
	}
	if limit != 15 || reason != "DISK_PRESSURE" {
		t.Fatal(limit, reason)
	}
	feed(0, 0, 0, 10, true)
	if limit != 15 {
		t.Fatal("reduced on a transient queue")
	}
	feed(0, 0, 0, 0, false)
	feed(0, 0, 0, 10, false)
	if limit != 15 {
		t.Fatal("unrelated samples counted together")
	}
	feed(0, 0, 0, 10, false)
	if limit != 7 || reason != "FINALIZATION_PRESSURE" {
		t.Fatal(limit, reason)
	}
	for range 32 {
		feed(0, 0, 0, 1, true)
	}
	if limit != 1 {
		t.Fatal(limit)
	}
	for range 10 {
		feed(0, 0, 0, 0, true)
	}
	if limit != 1 {
		t.Fatal("no throughput must not cause growth")
	}
	for range 2 {
		feed(100, 98, 24, 0, true)
	}
	if limit != 2 || reason != "PROBE" {
		t.Fatal("did not reopen after pressure", limit, reason)
	}
	for range 2 {
		feed(180, 170, 31, 0, true)
	}
	if limit <= 1 {
		t.Fatal("failed to probe again after recovery")
	}
}

func TestAdaptiveHonorsDiskAndCeiling(t *testing.T) {
	for _, tc := range []struct {
		name string
		disk int64
		want int
	}{
		{"buffered burst", 50, 16}, {"sustained local benefit", 135, 25},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var p transferPolicy
			limit := 16
			for _, d := range []int64{100, 100, tc.disk, tc.disk} {
				rate := int64(100)
				if d != 100 {
					rate = 135
				}
				limit, _ = p.step(limit, 25, AdaptiveSample{TransferBytesPerSecond: rate, DiskBytesPerSecond: d, DiskSource: "block"}, 0, true)
			}
			if limit != tc.want {
				t.Fatal(limit)
			}
		})
	}
	var p transferPolicy
	limit := 1
	for i := 1; i <= 32; i++ {
		limit, _ = p.step(limit, 7, AdaptiveSample{TransferBytesPerSecond: int64(1) << i, DiskSource: "none"}, 0, true)
		if limit > 7 {
			t.Fatal("exceeded configured ceiling")
		}
	}
	if limit != 7 {
		t.Fatal(limit)
	}
}

func TestAdaptiveDiskMountAndCounterSafety(t *testing.T) {
	roots := map[localPaths]struct{}{{read: "/src/a", write: "/data target/x/y"}: {}, {write: "/data target/z"}: {}, {read: "/alias/b"}: {}}
	mounts := "41 9 8:1 / / rw - ext4 /dev/root rw\n42 41 8:2 / /data\\040target rw - xfs /dev/dst rw\n43 41 8:1 / /alias rw - ext4 /dev/root rw\n"
	calls := 0
	ds := countersForMounts(strings.NewReader(mounts), roots, func(name string) ([]byte, error) {
		calls++
		switch name {
		case "/sys/dev/block/8:1/stat":
			return []byte("0 0 2300 0 0 0 1234 0 0 550 0"), nil
		case "/sys/dev/block/8:2/stat":
			return []byte("0 0 5678 0 0 0 2700 0 0 1600 0"), nil
		}
		t.Fatal(name)
		return nil, nil
	})
	prev := diskCounters{"8:1": {diskRead, 300, 50}, "8:2": {diskWrite, 700, 100}}
	speed, busy, ok := ds.delta(prev, 2*time.Second)
	if !ok || calls != 2 || speed != 2000*512 || busy != 75 {
		t.Fatal(ds, calls, speed, busy)
	}
	for _, invalid := range []diskCounters{nil, {"8:1": {diskRead, 0, 0}, "8:3": {}}, {"8:1": {diskRead, 3300, 0}, "8:2": {}}, {"8:1": {diskWrite, 1, 0}, "8:2": {diskWrite, 700, 100}}} {
		if _, _, ok := ds.delta(invalid, time.Second); ok {
			t.Fatal("used a partial or stale reading", invalid)
		}
	}
	for _, device := range []string{"0:44", "1:../../bad", "invalid"} {
		info := mounts + "44 9 " + device + " / /src rw - fuse /dev/fuse rw\n"
		if got := countersForMounts(strings.NewReader(info), roots, func(string) ([]byte, error) { t.Fatal("unsafe device"); return nil, nil }); got != nil {
			t.Fatal(got)
		}
	}
	if got := countersForMounts(strings.NewReader(mounts), roots, func(string) ([]byte, error) { return []byte("1 2"), nil }); got != nil {
		t.Fatal(got)
	}
}

// Drive sampling explicitly, including a mode switch during a device read.
func TestAdaptiveStaleSampleAndLocalFallback(t *testing.T) {
	e := &Engine{opts: Options{MaxConcurrentJobs: 32, WorkersPerJob: 8, AdaptiveConcurrency: true}, changed: make(chan struct{}), active: map[string]*activeAttempt{"download": {objectsChanged: make(chan struct{}), local: localPaths{write: "/mnt/fuse"}}}, adaptiveDone: make(chan struct{})}
	e.resetAdmissionLocked()
	now := time.Unix(10, 0)
	missing := func(map[localPaths]struct{}) diskCounters { return nil }
	first := e.sampleAdmission(now, admissionFrame{}, missing)
	e.transferBytes.Add(14000)
	e.localBytes.Add(13000)
	second := e.sampleAdmission(now.Add(time.Second), first, missing)
	if s := e.Transfers(); !s.Adaptive || s.Sample.TransferBytesPerSecond != 14000 || s.Sample.DiskBytesPerSecond != 13000 || s.Sample.DiskSource != "localPayload" {
		t.Fatal(s)
	}
	e.sampleAdmission(now.Add(2*time.Second), second, func(map[localPaths]struct{}) diskCounters {
		manual := false
		if err := e.SetConcurrencyPolicy(32, 8, nil, &manual); err != nil {
			t.Fatal(err)
		}
		return diskCounters{"7:1": {diskWrite, 100, 1}}
	})
	if s := e.Transfers(); s.Adaptive || s.Limit != 256 || s.Sample.DiskBytesPerSecond != 0 {
		t.Fatal(s)
	}
	auto := true
	if err := e.SetConcurrencyPolicy(32, 8, nil, &auto); err != nil {
		t.Fatal(err)
	}
	e.active["download"].local = localPaths{}
	unrelated := func(map[localPaths]struct{}) diskCounters {
		t.Fatal("cloud jobs must not consult local disks")
		return nil
	}
	e.sampleAdmission(now.Add(3*time.Second), second, unrelated)
	if s := e.Transfers(); s.Limit != 64 {
		t.Fatal(s)
	}
	delete(e.active, "download")
	for i := range 3 {
		e.sampleAdmission(now.Add(time.Duration(4+i)*time.Second), admissionFrame{}, unrelated)
	}
	if s := e.Transfers(); s.Sample.Reason != "IDLE" || s.Limit != 16 {
		t.Fatal(s)
	}
}

func TestAdaptiveQueuedTransfersFIFOAndCancellation(t *testing.T) {
	f := newFixture(t, 1)
	f.startEngine(nil, Options{MaxConcurrentJobs: 1, WorkersPerJob: 1, AdaptiveConcurrency: true})
	e := f.engine
	attempt := func() *activeAttempt { return &activeAttempt{objectsChanged: make(chan struct{})} }
	enter := func(ctx context.Context) (*activeAttempt, <-chan error) {
		a := attempt()
		queued := make(chan struct{})
		result := make(chan error, 1)
		go func() { result <- e.acquireObject(&queueSignal{Context: ctx, waiting: func() { close(queued) }}, a) }()
		<-queued
		return a, result
	}
	owner := attempt()
	if err := e.acquireObject(bg, owner); err != nil {
		t.Fatal(err)
	}
	second, grant := enter(bg)
	ctx, cancel := context.WithCancel(bg)
	_, denied := enter(ctx)
	third, next := enter(bg)
	cancel()
	if err := <-denied; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	// A promotion frees the transfer slot before confirmation completes.
	first := &objectSlot{engine: e, attempt: owner}
	if err := first.enter(bg); err != nil {
		t.Fatal(err)
	}
	if err := <-grant; err != nil {
		t.Fatal(err)
	}
	if s := e.Transfers(); s.Active != 1 || e.Finalizations().Active != 1 || e.IdleObjectSlots() != 0 {
		t.Fatal(s)
	}
	first.release()
	e.releaseObject(second)
	if err := <-next; err != nil {
		t.Fatal(err)
	}
	e.releaseObject(third)
	for range 32 {
		if err := e.acquireObject(bg, owner); err != nil {
			t.Fatal(err)
		}
		ctx, stop := context.WithCancel(bg)
		a, taken := enter(ctx)
		done := make(chan struct{})
		go func() { stop(); close(done) }()
		e.releaseObject(owner)
		err := <-taken
		<-done
		if err == nil {
			e.releaseObject(a)
		} else if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if e.Transfers().Active != 0 || e.IdleObjectSlots() != 1 {
			t.Fatal("permit lost during cancellation")
		}
	}
}

func TestAdaptiveLiveModeSwitchKeepsInflightObjects(t *testing.T) {
	f := newFixture(t, 48)
	entered := make(chan struct{}, 48)
	gate := make(chan struct{})
	f.startEngine(nil, Options{MaxConcurrentJobs: 1, WorkersPerJob: 32, FinalizationConcurrency: 4, DecorateReader: func(ctx context.Context, _ Job, _ Item, r io.ReadCloser) (io.ReadCloser, error) {
		entered <- struct{}{}
		select {
		case <-gate:
			return r, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}})
	f.acceptStart()
	for range 32 {
		<-entered
	}
	auto := true
	if err := f.engine.SetConcurrencyPolicy(1, 32, nil, &auto); err != nil {
		t.Fatal(err)
	}
	if s := f.engine.Transfers(); s.Active != 32 || s.Limit != 16 || f.engine.IdleObjectSlots() != 0 {
		t.Fatal(s)
	}
	close(gate)
	r := f.wait()
	if r.Status != Completed || r.Counters.Succeeded != 48 || r.Timings.Confirmations != 48 {
		t.Fatal(r.Status, r.Counters, r.Timings)
	}
	f.assertFiles()
	if f.engine.Transfers().Active != 0 || f.engine.Finalizations().Configured != 4 {
		t.Fatal("admission or confirmation setting changed")
	}
}
