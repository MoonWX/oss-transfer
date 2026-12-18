package execution

import "time"

// Initial transfer windows, not minimums. An explicit ceiling, including
// one object, always wins. Reassess after two one-second observations.
const (
	initialLocalTransfers  = 16
	initialRemoteTransfers = 64
	observationWindow      = 2
	pressureHold           = 6
	plateauHold            = 10
	probeGain              = 1.05
)

// The controller owns only transfer admission. Child scheduling, finalization,
// request budgets and storage durability stay independent. It never writes
// settings: a restart takes new measurements under the saved ceilings.
type TransferStatus struct {
	Adaptive      bool
	Active, Limit int
	Sample        AdaptiveSample
}

// AdaptiveSample is the last interval, not a lifetime average. DiskSource
// distinguishes an actual device counter from a local payload estimate.
type AdaptiveSample struct {
	SourceBytesPerSecond   int64   `json:"sourceBytesPerSecond"`
	TransferBytesPerSecond int64   `json:"transferBytesPerSecond"`
	DiskBytesPerSecond     int64   `json:"diskBytesPerSecond"`
	DiskSource             string  `json:"diskSource"`
	DiskBusyPercent        float64 `json:"diskBusyPercent,omitempty"`
	WaitingUploadBuffers   int     `json:"waitingUploadBuffers"`
	Reason                 string  `json:"reason"`
}

func (e *Engine) Transfers() TransferStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	return TransferStatus{Adaptive: e.opts.AdaptiveConcurrency, Active: int(e.activeObjects.Load()), Limit: int(e.objectSlots.Load()), Sample: e.adaptive.sample}
}

type adaptiveState struct {
	epoch          uint64
	local, started bool
	idle           int
	sample         AdaptiveSample
	policy         transferPolicy
}

func (e *Engine) resetAdmissionLocked() {
	ceiling := e.opts.MaxConcurrentJobs * e.opts.WorkersPerJob
	e.adaptive = adaptiveState{epoch: e.adaptive.epoch + 1, sample: AdaptiveSample{Reason: "IDLE", DiskSource: "none"}}
	if !e.opts.AdaptiveConcurrency {
		e.objectSlots.Store(int64(ceiling))
		return
	}
	// Start conservatively for local I/O. The first cloud-only job can
	// use a wider window immediately, without waiting for a sample.
	e.objectSlots.Store(int64(min(ceiling, initialLocalTransfers)))
	for _, a := range e.active {
		e.observeWorkloadLocked(a.local)
	}
	if e.adaptiveDone == nil {
		e.adaptiveDone = make(chan struct{})
		go e.monitorAdmission()
	}
}

func (e *Engine) observeWorkloadLocked(paths localPaths) {
	if !e.opts.AdaptiveConcurrency {
		return
	}
	a := &e.adaptive
	a.idle = 0
	if a.started && (a.local || !paths.present()) {
		return
	}
	ceiling := e.opts.MaxConcurrentJobs * e.opts.WorkersPerJob
	limit := min(initialRemoteTransfers, ceiling)
	if paths.present() {
		limit = min(initialLocalTransfers, ceiling)
		if a.started {
			limit = min(limit, int(e.objectSlots.Load()))
		}
	}
	*a = adaptiveState{epoch: a.epoch + 1, started: true, local: paths.present(), sample: AdaptiveSample{Reason: "WARMUP", DiskSource: "none"}}
	e.objectSlots.Store(int64(limit))
}

// Sample at one second and compare two consecutive intervals before changing
// admission. A probe must earn its extra slots. A failed probe is rolled back
// and followed by a hold, so a bandwidth cap does not cause continuous growth.
type transferPolicy struct {
	pressure, hold int
	window         rateWindow
	probe          *capacityProbe
	last           rateWindow
	// Confirm a large loss in a second window before cutting back even
	// at a configured ceiling (where no larger probe can be attempted).
	beforeSlowdown float64
}
type rateWindow struct {
	reading              bool
	buffered             int
	n                    int
	transfer, disk, busy float64
}
type capacityProbe struct {
	limit  int
	before rateWindow
}

func (p *transferPolicy) step(limit, ceiling int, s AdaptiveSample, waiting int, demand bool) (int, string) {
	limit = max(1, min(limit, ceiling))
	if waiting > 0 {
		p.pressure++
		p.window = rateWindow{}
		p.beforeSlowdown = 0
		if p.pressure < observationWindow {
			return limit, "FINALIZATION_PENDING"
		}
		// Waiters retain a transfer slot. Never take their permits away
		// and never wait for new bytes in order to relieve a full queue.
		next := limit - max(1, limit/4)
		if waiting*2 >= limit {
			next = limit / 2
		}
		if p.probe != nil {
			next = min(next, p.probe.limit)
		}
		*p = transferPolicy{hold: pressureHold}
		return max(1, next), "FINALIZATION_PRESSURE"
	}
	p.pressure = 0
	if p.hold > 0 {
		p.hold--
	}
	bufferPressure := s.WaitingUploadBuffers*2 >= limit
	if !demand && !bufferPressure {
		p.beforeSlowdown = 0
		p.window = rateWindow{}
		p.last = rateWindow{}
		if p.probe != nil {
			limit = min(limit, p.probe.limit)
			p.probe = nil
		}
		return limit, "NO_DEMAND"
	}
	p.window.n++
	p.window.reading = p.window.reading || s.SourceBytesPerSecond > 0
	if bufferPressure {
		p.window.buffered++
	}
	p.window.transfer += float64(s.TransferBytesPerSecond)
	p.window.disk += float64(s.DiskBytesPerSecond)
	p.window.busy += s.DiskBusyPercent
	if p.window.n < observationWindow {
		return limit, "SAMPLING"
	}
	w := p.window
	p.window = rateWindow{}
	last := p.last
	p.last = w
	busy := w.busy / float64(w.n)
	local := s.DiskSource != "none"
	// At high fan-out a streaming GET may already own a connection
	// while its next upload part waits for memory. More open streams
	// cannot increase throughput if most are waiting for that budget.
	bufferBound := w.buffered == w.n
	// A large part may spend several windows filling its upload buffer,
	// particularly with a source bandwidth limit. Zero outbound traffic
	// during that time is not a stalled upload. Do not count these bytes
	// as throughput or use them to justify an increase.
	filling := w.transfer == 0 && w.reading
	if bufferBound && !filling && (w.transfer == 0 || w.transfer < last.transfer*.75) {
		*p = transferPolicy{hold: pressureHold}
		return max(1, limit-max(1, limit/4)), "BUFFER_PRESSURE"
	}
	// A busy device alone is not evidence of overload. Cut back when
	// throughput also degrades, or the device is stuck without progress.
	if !filling && s.DiskSource == "block" && busy >= 80 &&
		(w.transfer == 0 || last.disk > 0 && w.disk < last.disk*.8 && w.transfer < last.transfer*.85) {
		*p = transferPolicy{hold: pressureHold}
		return max(1, limit-max(1, limit/4)), "DISK_PRESSURE"
	}
	if probe := p.probe; probe != nil {
		p.probe = nil
		// Avoid buying a short burst of buffered writes at the expense
		// of actual local throughput.
		diskFell := local && probe.before.disk > 0 && w.disk < probe.before.disk*.85
		if w.transfer < probe.before.transfer*probeGain || diskFell {
			*p = transferPolicy{hold: plateauHold}
			return min(limit, probe.limit), "PLATEAU"
		}
	}
	if filling {
		p.beforeSlowdown = 0
		return limit, "READING"
	}
	if p.beforeSlowdown > 0 {
		if w.transfer < p.beforeSlowdown*.65 {
			*p = transferPolicy{hold: pressureHold}
			return max(1, limit-max(1, limit/4)), "THROUGHPUT_DROP"
		}
		p.beforeSlowdown = 0
	} else if demand && p.hold == 0 && w.transfer < last.transfer*.5 {
		p.beforeSlowdown = last.transfer
		return limit, "CHECK_THROUGHPUT"
	}
	if w.transfer <= 0 {
		return limit, "NO_PROGRESS"
	}
	if bufferBound {
		return limit, "BUFFER_LIMIT"
	}
	if !demand {
		return limit, "NO_DEMAND"
	}
	if p.hold > 0 {
		return limit, "HOLD"
	}
	if limit >= ceiling {
		return limit, "CEILING"
	}
	if local && busy >= 75 && last.disk > 0 && w.disk <= last.disk*probeGain {
		return limit, "DISK_PLATEAU"
	}
	// No growth while a local disk is falling behind the delivered bytes.
	if local && busy >= 80 && w.disk < w.transfer*.80 {
		return limit, "DISK_BUSY"
	}
	step := max(1, limit/2)
	if local {
		step = max(1, limit/4)
	}
	p.probe = &capacityProbe{limit: limit, before: w}
	return min(ceiling, limit+step), "PROBE"
}

type admissionFrame struct {
	epoch                   uint64
	at                      time.Time
	source, transfer, local int64
	disk                    diskCounters
}

func (e *Engine) monitorAdmission() {
	defer close(e.adaptiveDone)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var previous admissionFrame
	for {
		select {
		case <-e.ctx.Done():
			return
		case <-ticker.C:
			previous = e.sampleAdmission(time.Now(), previous, readDiskCounters)
		}
	}
}

// Sample only mounts used by active transfers. No filesystem calls under
// Engine.mu. A settings edit invalidates an in-progress read via epoch.
func (e *Engine) sampleAdmission(now time.Time, prev admissionFrame, read func(map[localPaths]struct{}) diskCounters) admissionFrame {
	e.mu.Lock()
	a := &e.adaptive
	if e.closed || !e.opts.AdaptiveConcurrency || !a.started {
		e.mu.Unlock()
		return admissionFrame{}
	}
	if len(e.active) == 0 {
		a.idle++
		if a.idle >= 3 {
			e.resetAdmissionLocked()
		}
		e.mu.Unlock()
		return admissionFrame{}
	}
	var roots map[localPaths]struct{}
	if a.local {
		roots = make(map[localPaths]struct{})
		for _, attempt := range e.active {
			if attempt.local.present() {
				roots[attempt.local] = struct{}{}
			}
		}
		if len(roots) == 0 {
			e.resetAdmissionLocked()
			e.dispatchTransfersLocked()
			e.mu.Unlock()
			return admissionFrame{}
		}
	}
	frame := admissionFrame{epoch: a.epoch, at: now, source: e.sourceBytes.Load(), transfer: e.transferBytes.Load(), local: e.localBytes.Load()}
	e.mu.Unlock()
	if len(roots) > 0 {
		frame.disk = read(roots)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || a.epoch != frame.epoch || len(e.active) == 0 {
		return admissionFrame{}
	}
	elapsed := now.Sub(prev.at)
	if prev.epoch != frame.epoch || elapsed <= 0 || elapsed > 3*time.Second || frame.source < prev.source || frame.transfer < prev.transfer || frame.local < prev.local {
		a.policy = transferPolicy{}
		return frame
	}
	seconds := elapsed.Seconds()
	s := AdaptiveSample{
		SourceBytesPerSecond:   int64(float64(frame.source-prev.source) / seconds),
		TransferBytesPerSecond: int64(float64(frame.transfer-prev.transfer) / seconds),
		DiskSource:             "none",
	}
	s.WaitingUploadBuffers = max(0, int(e.bufferWaiters.Load()))
	if a.local {
		if bytes, busy, ok := frame.disk.delta(prev.disk, elapsed); ok {
			s.DiskSource = "block"
			s.DiskBytesPerSecond = bytes
			s.DiskBusyPercent = busy
		} else {
			s.DiskSource = "localPayload"
			s.DiskBytesPerSecond = int64(float64(frame.local-prev.local) / seconds)
		}
	}
	limit := int(e.objectSlots.Load())
	active := int(e.activeObjects.Load())
	if active > limit {
		// Prior transfers keep their permits. Do not repeatedly cut the
		// limit based on the same set of still-running objects.
		a.policy = transferPolicy{hold: a.policy.hold}
		s.Reason = "DRAINING"
		a.sample = s
		return frame
	}
	next, reason := a.policy.step(limit, e.opts.MaxConcurrentJobs*e.opts.WorkersPerJob, s, e.finalize.pending.Len(), e.transferQueue.Len() > 0 && active == limit)
	s.Reason = reason
	a.sample = s
	if next != limit {
		e.objectSlots.Store(int64(next))
		e.dispatchTransfersLocked()
	}
	return frame
}
