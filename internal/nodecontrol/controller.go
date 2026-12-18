package nodecontrol

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/ratelimit"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

type sample struct {
	second int64
	values [6]int64
}

type Controller struct {
	db           *state.Store
	bytes        ByteLimiter
	options      Options
	configured   map[string]float64
	mu           sync.Mutex
	data         persisted
	processID    string
	now          func() time.Time // read under mu; tests replace it
	next         map[string]time.Time
	changed      chan struct{}
	samples      [6]sample
	requests     *taskRequestCounter
	throttles    [throttleBuckets]throttleSample
	lastThrottle time.Time
	cooldown     [throttleOther]time.Time
	nextRecovery [throttleOther]time.Time
	// Recovery memory per limit: the rate at which the storage service last
	// throttled, when that happened, and how many reductions followed each
	// other within throttleMemory. Kept in memory only; a restart recovers
	// as before.
	ceiling   [throttleOther]float64
	reducedAt [throttleOther]time.Time
	strikes   [throttleOther]int
	fault     error
	closed    bool
	stop      chan struct{}
	done      chan struct{}
}

func New(db *state.Store, bytes ByteLimiter, options Options) (*Controller, error) {
	if db == nil || bytes == nil {
		return nil, ErrInvalid
	}
	if !options.UseZeroDefaults {
		if options.ListQPS == 0 {
			options.ListQPS = 100
		}
		if options.PutQPS == 0 {
			options.PutQPS = 1400
		}
		if options.HeadQPS == 0 {
			options.HeadQPS = 2800
		}
		if options.BandwidthBitsPerSecond == 0 {
			options.BandwidthBitsPerSecond = 2_000_000_000
		}
	}
	// Five throttling responses that are at least 1% of a limit's responses in
	// five seconds: enough evidence at a few requests per second, while sporadic
	// errors among a busy node's thousands of requests lower nothing.
	if options.Threshold == 0 {
		options.Threshold = 5
	}
	if options.ThrottleRatio == 0 {
		options.ThrottleRatio = 0.01
	}
	if options.ThrottleWindow == 0 {
		options.ThrottleWindow = 5 * time.Second
	}
	if options.ReduceFactor == 0 {
		options.ReduceFactor = 0.9
	}
	if options.IncreaseFactor == 0 {
		options.IncreaseFactor = 1.2
	}
	if options.MinQPS == 0 {
		options.MinQPS = 200
	}
	if options.RecoveryInterval == 0 {
		options.RecoveryInterval = 10 * time.Second
	}
	if options.Threshold < 1 || options.Threshold > 1_000_000 || !(options.ThrottleRatio > 0 && options.ThrottleRatio <= 1) || options.ThrottleWindow < time.Second || options.ThrottleWindow > time.Minute || options.ReduceFactor <= 0 || options.ReduceFactor >= 1 || !finite(options.ReduceFactor) || options.IncreaseFactor <= 1 || !finite(options.IncreaseFactor) || options.MinQPS <= 0 || !finite(options.MinQPS) || options.RecoveryInterval <= 0 {
		return nil, ErrInvalid
	}
	// The window is counted in whole one-second buckets.
	options.ThrottleWindow = (options.ThrottleWindow + time.Second - 1).Truncate(time.Second)
	configured := map[string]float64{"list": options.ListQPS, "put": options.PutQPS, "head": options.HeadQPS, "bandwidth": options.BandwidthBitsPerSecond, "localOps": options.LocalOpsPerSecond, "localBandwidth": options.LocalBandwidthBitsPerSecond}
	for kind, value := range configured {
		if !validRate(kind, value) {
			return nil, ErrInvalid
		}
	}
	// Bandwidth is enforced, and saved, in whole bytes per second. The
	// configured target is rounded down the same way, so it equals the value
	// enforced and is shown as configured.
	configured["bandwidth"] = float64(int64(configured["bandwidth"]/8)) * 8
	configured["localBandwidth"] = float64(int64(configured["localBandwidth"]/8)) * 8
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	c := &Controller{db: db, bytes: bytes, options: options, configured: configured, processID: hex.EncodeToString(nonce[:]), now: time.Now, next: map[string]time.Time{}, requests: newTaskRequestCounter(), changed: make(chan struct{}), stop: make(chan struct{}), done: make(chan struct{})}
	var ignoredScans *int
	var ignoredFinalizations int
	var ignoredConcurrency *ConcurrencyConfig
	err := db.Update(func(tx *state.Tx) error {
		ignoredScans, ignoredConcurrency = nil, nil
		found, err := tx.Get("node-control", "settings", &c.data)
		if err != nil {
			return err
		}
		if !found {
			// Only a new node opts in by default. A settings record from
			// an older Agent, even one with no explicit concurrency, keeps
			// fixed admission. Never reinterpret an omitted field on load.
			c.data = persisted{AdaptiveConcurrency: true, Overrides: map[string]float64{}, Effective: map[string]float64{}, Last: map[string]Adjustment{}, Incidents: map[string]string{}, Roots: []string{}}
		}
		if c.data.Overrides == nil || c.data.Effective == nil || c.data.Last == nil || c.data.Incidents == nil {
			return errors.New("invalid saved node configuration")
		}
		for kind, value := range c.data.Overrides {
			if !validRate(kind, value) || localKind(kind) {
				return errors.New("invalid saved node rate")
			}
		}
		for kind, value := range c.data.LocalOverrides {
			if !validRate(kind, value) || !localKind(kind) {
				return errors.New("invalid saved node rate")
			}
		}
		if _, err := validatedRoots(c.data.Roots); err != nil {
			return err
		}
		// A child concurrency or scan concurrency outside today's bounds, for
		// example one a later version allowed before a downgrade, must not
		// stop the Agent from starting. It is dropped, and the default applies.
		if value := c.data.Concurrency; value != nil && ValidateConcurrency(value.MaxConcurrentChildren, value.ObjectsPerChild) != nil {
			ignoredConcurrency = value
			c.data.Concurrency = nil
		}
		if ValidateFinalizationConcurrency(c.data.FinalizationConcurrency) != nil {
			ignoredFinalizations = c.data.FinalizationConcurrency
			c.data.FinalizationConcurrency = 0
		}
		if value := c.data.ScanConcurrency; value != nil && ValidateScanConcurrency(*value) != nil {
			ignoredScans = value
			c.data.ScanConcurrency = nil
		}
		// A limit's target is its saved value, else the configured one, so a
		// configuration change applies to every limit that was never saved.
		// The saved effective rate is kept only while it is usable and below a
		// positive target: an automatic reduction survives a restart, and a
		// raised target is reached in recovery steps. Otherwise the limit starts
		// at its target and its reduction, if any, ends. This covers a limit
		// turned on, lowered or turned off, and bandwidth, which is never
		// lowered automatically.
		for kind := range configured {
			target := c.target(c.data, kind)
			if actual, ok := c.data.Effective[kind]; ok && kind != "bandwidth" && !localKind(kind) && validRate(kind, actual) && actual > 0 && actual < target {
				continue
			}
			c.data.Effective[kind] = target
			delete(c.data.Incidents, kind)
		}
		return tx.Put("node-control", "settings", c.data)
	})
	if err != nil {
		return nil, err
	}
	if ignoredFinalizations != 0 && options.Logf != nil {
		options.Logf("ignoring invalid saved finalization concurrency %d, using automatic concurrency", ignoredFinalizations)
	}
	if ignoredScans != nil && options.Logf != nil {
		options.Logf("ignoring invalid saved scan concurrency %d; using %d", *ignoredScans, DefaultScanConcurrency)
	}
	if ignoredConcurrency != nil && options.Logf != nil {
		options.Logf("ignoring invalid saved node concurrency of %d child tasks × %d objects; using %d × %d", ignoredConcurrency.MaxConcurrentChildren, ignoredConcurrency.ObjectsPerChild, execution.DefaultChildConcurrency, execution.DefaultObjectConcurrency)
	}
	// The byte limiter enforces node bandwidth and persists it separately. On
	// every start it is set to the target, as the request limits are: the saved
	// value, which SetRate applied already, or else the configured one, which
	// replaces the value an earlier start applied.
	if policy, limit := bytes.Node(), int64(c.target(c.data, "bandwidth")/8); policy.Revision == 0 || policy.BandwidthBytesPerSecond != limit {
		if err := bytes.ApplyNode(context.Background(), ratelimit.NodeLimit{Revision: policy.Revision + 1, BandwidthBytesPerSecond: limit}); err != nil {
			return nil, err
		}
	}
	for index := range c.nextRecovery {
		c.nextRecovery[index] = time.Now().Add(options.RecoveryInterval)
	}
	go c.recoverLoop()
	return c, nil
}

func finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

func validRate(kind string, value float64) bool {
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return false
	}
	switch kind {
	case "list", "put", "head", "localOps":
		return value <= 1_000_000 && (value == 0 || value >= 0.01)
	case "bandwidth", "localBandwidth":
		return value <= 1_000_000_000_000 && (value == 0 || value >= 8)
	}
	return false
}

// localKind reports the limits on local storage. They are never lowered
// automatically: a file system does not answer with throttling responses.
func localKind(kind string) bool { return kind == "localOps" || kind == "localBandwidth" }

func (c *Controller) target(data persisted, kind string) float64 {
	overrides := data.Overrides
	if localKind(kind) {
		overrides = data.LocalOverrides
	}
	if value, ok := overrides[kind]; ok {
		return value
	}
	return c.configured[kind]
}
func clone(data persisted) persisted {
	raw, _ := json.Marshal(data)
	var result persisted
	_ = json.Unmarshal(raw, &result)
	return result
}
func (c *Controller) wake() { close(c.changed); c.changed = make(chan struct{}) }
func (c *Controller) healthy() error {
	if c.closed {
		return ErrClosed
	}
	return c.fault
}

func (c *Controller) event(next *persisted, kind string, old, value, oldTarget, target float64, reason, incident string, trigger *RequestContext, evidence *throttleEvidence) Adjustment {
	next.Sequence++
	event := Adjustment{ID: fmt.Sprintf("%s:%d", c.processID, next.Sequence), ProcessID: c.processID, Sequence: next.Sequence, Type: kind, Value: value, PreviousValue: old, PreviousManualTarget: oldTarget, ManualTarget: target, Manual: reason == "MANUAL_SET", Timestamp: c.now().UnixMilli(), ReasonCode: reason, IncidentID: incident, DetailsAvailable: true, IntervalMS: c.options.RecoveryInterval.Milliseconds(), IncreaseFactor: c.options.IncreaseFactor, TriggerRequest: trigger}
	if evidence != nil {
		event.ThrottleCount, event.ThrottleResponses = evidence.count, evidence.responses
		event.ThrottleThreshold, event.ThrottleRatio = c.options.Threshold, c.options.ThrottleRatio
		event.ThrottleWindowMS = c.options.ThrottleWindow.Milliseconds()
		event.MeasuredQPS = evidence.measured
		event.Factor = c.options.ReduceFactor
		event.MinQPS = c.options.MinQPS
	}
	next.Last[kind] = event
	return event
}
func (c *Controller) commit(next persisted, events []Adjustment) error {
	err := c.db.Update(func(tx *state.Tx) error {
		for _, event := range events {
			if err := tx.Put("node-rate-events", event.ID, event); err != nil {
				return err
			}
			if err := tx.Put("node-rate-history", fmt.Sprintf("%020d", event.Sequence), event); err != nil {
				return err
			}
			if event.IncidentID != "" {
				if err := tx.Put("node-rate-incidents", event.IncidentID+fmt.Sprintf("/%020d", event.Sequence), event); err != nil {
					return err
				}
			}
		}
		return tx.Put("node-control", "settings", next)
	})
	if err != nil {
		return err
	}
	c.data = next
	c.wake()
	return nil
}

func (c *Controller) SetRate(ctx context.Context, kind string, value float64) error {
	if kindIndex(kind) < 0 {
		// A newer Master can offer a limit this Agent does not have.
		return ErrUnknownRate
	}
	if !validRate(kind, value) {
		return ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.healthy(); err != nil {
		return err
	}
	next := clone(c.data)
	previous, target := next.Effective[kind], c.target(next, kind)
	if kind == "bandwidth" {
		previous = float64(c.bytes.Node().BandwidthBytesPerSecond) * 8
	}
	if kind == "localBandwidth" {
		// Enforced in whole bytes per second, like node bandwidth.
		value = float64(int64(value/8)) * 8
	}
	if previous == value && target == value {
		return nil
	}
	if kind == "bandwidth" {
		policy := c.bytes.Node()
		if policy.Revision == math.MaxUint64 {
			return ErrInvalid
		}
		if err := c.bytes.ApplyNode(ctx, ratelimit.NodeLimit{Revision: policy.Revision + 1, BandwidthBytesPerSecond: int64(value / 8)}); err != nil {
			return err
		}
		value = float64(c.bytes.Node().BandwidthBytesPerSecond) * 8
	}
	if localKind(kind) {
		if next.LocalOverrides == nil {
			next.LocalOverrides = map[string]float64{}
		}
		next.LocalOverrides[kind] = value
	} else {
		next.Overrides[kind] = value
	}
	next.Effective[kind] = value
	delete(next.Incidents, kind)
	event := c.event(&next, kind, previous, value, target, value, "MANUAL_SET", "", nil, nil)
	if err := c.commit(next, []Adjustment{event}); err != nil {
		if kind == "bandwidth" {
			c.fault = fmt.Errorf("bandwidth applied but adjustment persistence failed: %w", err)
			return c.fault
		}
		return err
	}
	delete(c.next, kind)
	for index, name := range throttleKinds {
		if name == kind {
			// A limit the user set starts without throttle memory.
			c.ceiling[index], c.reducedAt[index], c.strikes[index] = 0, time.Time{}, 0
		}
	}
	return nil
}

func validatedRoots(roots []string) ([]string, error) {
	if len(roots) > 100 {
		return nil, ErrInvalidRoots
	}
	out := []string{}
	seen := map[string]bool{}
	for _, root := range roots {
		if !utf8.ValidString(root) || len(root) > 4096 || strings.ContainsAny(root, "\x00\r\n") || !filepath.IsAbs(root) {
			return nil, ErrInvalidRoots
		}
		root = filepath.Clean(root)
		if !seen[root] {
			seen[root] = true
			out = append(out, root)
		}
	}
	return out, nil
}
func (c *Controller) SetRoots(ctx context.Context, roots []string) error {
	values, err := validatedRoots(roots)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.healthy(); err != nil {
		return err
	}
	next := clone(c.data)
	next.Roots = values
	return c.commit(next, nil)
}
func (c *Controller) Config() Config {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.config()
}

func kindIndex(kind string) int {
	switch kind {
	case "list":
		return 0
	case "put":
		return 1
	case "head":
		return 2
	case "bandwidth":
		return 3
	case "localOps":
		return 4
	case "localBandwidth":
		return 5
	}
	return -1
}
func (c *Controller) addSample(index int, amount int64) {
	second := c.now().Unix()
	entry := &c.samples[second%6]
	if entry.second != second {
		*entry = sample{second: second}
	}
	entry.values[index] += amount
}
func (c *Controller) ObserveBytes(amount int) {
	if amount <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.addSample(3, int64(amount))
}

// Wait spends one actual HTTP attempt, not one logical file. No reservation is
// made for a sleeping caller, so cancelling it cannot leave future token debt.
func (c *Controller) Wait(ctx context.Context, kind string) error {
	index := kindIndex(kind)
	if index < 0 || index == 3 || index == 5 {
		return ErrInvalid
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		c.mu.Lock()
		if err := c.healthy(); err != nil {
			c.mu.Unlock()
			return err
		}
		now := time.Now()
		rate := c.data.Effective[kind]
		delay := c.next[kind].Sub(now)
		if rate == 0 || delay <= 0 {
			if rate > 0 {
				c.next[kind] = now.Add(time.Duration(float64(time.Second) / rate))
			}
			c.addSample(index, 1)
			c.mu.Unlock()
			return nil
		}
		changed := c.changed
		c.mu.Unlock()
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-changed:
			timer.Stop()
		case <-timer.C:
		}
	}
}

// ObserveResponse records one storage response. Throttling (HTTP 429/503 or a
// throttling error code) lowers the limit of the operation it answered once
// the window holds Threshold such responses that are at least ThrottleRatio of
// that limit's responses. Successes in between do not reset the count, so
// throttling interleaved with hundreds of concurrent successes is still seen.
// A reduction blocks the next one of that limit for a window, so one burst
// lowers a limit once instead of down to MinQPS.
func (c *Controller) ObserveResponse(request RequestContext) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.healthy(); err != nil {
		return err
	}
	now := c.now()
	index := throttleIndex(request.Operation)
	bucket := c.throttleBucket(now.Unix())
	bucket.responses[index]++
	if !transferstore.IsThrottleResponse(request.StatusCode, request.ErrorCode) {
		return nil
	}
	bucket.throttled[index]++
	c.lastThrottle = now
	if index == throttleOther {
		return nil
	}
	throttled, responses := c.throttleWindow(now, index)
	if throttled < int64(c.options.Threshold) || float64(throttled) < c.options.ThrottleRatio*float64(responses) {
		return nil
	}
	// Sustained throttling postpones recovery, also at the lowest limit.
	c.nextRecovery[index] = now.Add(c.options.RecoveryInterval)
	if now.Before(c.cooldown[index]) {
		return nil
	}
	kind := throttleKinds[index]
	old, target := c.data.Effective[kind], c.target(c.data, kind)
	minimum := math.Min(target, c.options.MinQPS)
	if target <= 0 || old <= minimum {
		return nil
	}
	evidence := throttleEvidence{count: throttled, responses: responses, measured: c.peakRate(now, index)}
	from := old
	if evidence.measured > 0 {
		from = math.Min(from, evidence.measured)
	}
	value := math.Max(minimum, from*c.options.ReduceFactor)
	next := clone(c.data)
	incident := next.Incidents[kind]
	if incident == "" {
		incident = fmt.Sprintf("%s-%d", c.processID, next.Sequence+1)
	}
	next.Effective[kind] = value
	next.Incidents[kind] = incident
	event := c.event(&next, kind, old, value, target, target, "OSS_503", incident, &request, &evidence)
	if err := c.commit(next, []Adjustment{event}); err != nil {
		c.fault = fmt.Errorf("automatic adjustment persistence failed: %w", err)
		return c.fault
	}
	c.cooldown[index] = now.Add(c.options.ThrottleWindow)
	if !c.reducedAt[index].IsZero() && now.Sub(c.reducedAt[index]) < throttleMemory {
		c.strikes[index] = min(c.strikes[index]+1, maxProbeStrikes)
	} else {
		c.strikes[index] = 0
	}
	c.ceiling[index], c.reducedAt[index] = from, now
	return nil
}

// throttleMemory is how long a throttle shapes recovery. Within it a limit
// returns quickly only to the level just below where throttling started, then
// probes above it in small steps that slow down when throttling repeats, so a
// shared bottleneck (one bucket's limit seen by several Agents) is not hit
// again every few seconds. Without throttling for this long, recovery is
// multiplicative again.
const throttleMemory = 10 * time.Minute

// Above the safe level a probe adds probeFraction of the throttled rate every
// probeIntervals recovery intervals, doubled for each repeated reduction.
const (
	probeFraction   = 0.05
	probeIntervals  = 3
	maxProbeStrikes = 4
)

// recoveryStep is the next value of a lowered limit and the wait before the
// step after it.
func (c *Controller) recoveryStep(index int, old, target float64, now time.Time) (float64, time.Duration) {
	value, wait := math.Min(target, old*c.options.IncreaseFactor), c.options.RecoveryInterval
	ceiling := c.ceiling[index]
	if ceiling <= 0 || now.Sub(c.reducedAt[index]) >= throttleMemory {
		return value, wait
	}
	if safe := ceiling * c.options.ReduceFactor; old < safe {
		return math.Min(value, safe), wait
	}
	value = math.Min(target, old+ceiling*probeFraction)
	if value > ceiling {
		// A probe above the old ceiling passed without throttling.
		c.ceiling[index] = value
	}
	return value, c.options.RecoveryInterval * time.Duration(probeIntervals<<c.strikes[index])
}

// Tick raises each lowered limit by IncreaseFactor once a RecoveryInterval has
// passed without sustained throttling of it, until it reaches its target.
func (c *Controller) Tick(now time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.healthy(); err != nil {
		return err
	}
	due := []int{}
	for index, kind := range throttleKinds {
		if target := c.target(c.data, kind); target > 0 && c.data.Effective[kind] < target && !now.Before(c.nextRecovery[index]) {
			due = append(due, index)
		}
	}
	if len(due) == 0 {
		return nil
	}
	next := clone(c.data)
	events := []Adjustment{}
	waits := make([]time.Duration, len(due))
	ceilings := c.ceiling
	for i, index := range due {
		kind := throttleKinds[index]
		old, target := next.Effective[kind], c.target(next, kind)
		value, wait := c.recoveryStep(index, old, target, now)
		waits[i] = wait
		reason := "RECOVERY_STEP"
		if value == target {
			reason = "RECOVERED"
		}
		if next.Incidents[kind] == "" {
			// No throttling lowered this limit: its target was raised, in
			// service.json, and the running limit climbs to it.
			reason = "RAISE_STEP"
			if value == target {
				reason = "RAISED"
			}
		}
		events = append(events, c.event(&next, kind, old, value, target, target, reason, next.Incidents[kind], nil, nil))
		next.Effective[kind] = value
		if value == target {
			delete(next.Incidents, kind)
		}
	}
	if err := c.commit(next, events); err != nil {
		c.ceiling = ceilings // nothing was applied
		c.fault = fmt.Errorf("recovery adjustment persistence failed: %w", err)
		return c.fault
	}
	for i, index := range due {
		c.nextRecovery[index] = now.Add(waits[i])
	}
	return nil
}
func (c *Controller) recoverLoop() {
	defer close(c.done)
	ticker := time.NewTicker(min(c.options.RecoveryInterval, time.Second))
	defer ticker.Stop()
	for {
		select {
		case <-c.stop:
			return
		case now := <-ticker.C:
			_ = c.Tick(now)
		}
	}
}
func (c *Controller) Close() error {
	c.mu.Lock()
	if !c.closed {
		c.closed = true
		close(c.stop)
		c.wake()
	}
	c.mu.Unlock()
	<-c.done
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.fault
}

// recoveredDisplay is how long a limit that reached its target again is
// reported as RECOVERED before it reports NORMAL.
const recoveredDisplay = time.Minute

func (c *Controller) Snapshot() (map[string]any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.healthy(); err != nil {
		return nil, err
	}
	now := c.now()
	result := map[string]any{}
	var totals [6]int64
	// Completed one-second buckets form a sliding 5-second measurement. Reading
	// the snapshot does not reset it, so multiple browser clients see one sample.
	for _, entry := range c.samples {
		if entry.second >= now.Unix()-5 && entry.second < now.Unix() {
			for i, value := range entry.values {
				totals[i] += value
			}
		}
	}
	for kind := range c.configured {
		current, target := c.data.Effective[kind], c.target(c.data, kind)
		unit := "Qps"
		actual := float64(totals[kindIndex(kind)]) / 5
		if kind == "bandwidth" {
			unit = "Bps"
			current = float64(c.bytes.Node().BandwidthBytesPerSecond) * 8
			target = current
			actual *= 8
		}
		if kind == "localBandwidth" {
			unit = "Bps"
			actual *= 8
		}
		source := "PERSISTED_MANUAL"
		if target == c.configured[kind] {
			source = "CONFIG"
		}
		status := "NORMAL"
		last, hasLast := c.data.Last[kind]
		_, throttled := c.data.Incidents[kind]
		if target == 0 {
			status = "UNLIMITED"
		} else if current < target && !throttled {
			// Below its target without throttling: the target was raised in
			// service.json and the running limit climbs to it in steps.
			status = "RAISING"
		} else if current < target {
			status = "REDUCED"
			if last.ReasonCode == "RECOVERY_STEP" {
				status = "RECOVERING"
			}
		} else if last.ReasonCode == "RECOVERED" && now.Sub(time.UnixMilli(last.Timestamp)) < recoveredDisplay {
			// Recovery is news for a moment; afterwards the limit simply runs
			// at its target again. The history keeps the event.
			status = "RECOVERED"
		}
		rate := map[string]any{"limit" + unit: current, "manualLimit" + unit: target, "configuredLimit" + unit: c.configured[kind], "current" + unit: actual, "limitSource": source, "state": status}
		if hasLast {
			rate["lastAdjustment"] = last
		}
		result[kind] = rate
	}
	recent := []Adjustment{}
	err := c.db.View(func(tx *state.Tx) error {
		for sequence := c.data.Sequence; sequence > 0 && len(recent) < 100; sequence-- {
			var event Adjustment
			found, err := tx.Get("node-rate-history", fmt.Sprintf("%020d", sequence), &event)
			if err != nil {
				return err
			}
			if !found {
				return ErrNotFound
			}
			if event.ProcessID != c.processID {
				break
			}
			recent = append(recent, event)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for i, j := 0, len(recent)-1; i < j; i, j = i+1, j-1 {
		recent[i], recent[j] = recent[j], recent[i]
	}
	// Throttling and all responses in the current window, over every operation.
	var throttled, responses int64
	for index := 0; index <= throttleOther; index++ {
		count, total := c.throttleWindow(now, index)
		throttled, responses = throttled+count, responses+total
	}
	auto := map[string]any{"processId": c.processID, "observedAt": now.UnixMilli(), "sequence": c.data.Sequence, "events": recent, "intervalMs": c.options.RecoveryInterval.Milliseconds(), "increaseFactor": c.options.IncreaseFactor, "reduceFactor": c.options.ReduceFactor, "minQps": c.options.MinQPS, "throttleThreshold": c.options.Threshold, "throttleRatio": c.options.ThrottleRatio, "throttleWindowMs": c.options.ThrottleWindow.Milliseconds(), "throttleCount": throttled, "throttleResponses": responses, "measurementIntervalMs": 5000, "lastMeasurementAt": now.Truncate(time.Second).UnixMilli()}
	if !c.lastThrottle.IsZero() {
		auto["lastThrottleAt"] = c.lastThrottle.UnixMilli()
	}
	var nextRecovery time.Time
	for index, kind := range throttleKinds {
		if _, active := c.data.Incidents[kind]; active && (nextRecovery.IsZero() || c.nextRecovery[index].Before(nextRecovery)) {
			nextRecovery = c.nextRecovery[index]
		}
	}
	if !nextRecovery.IsZero() {
		auto["nextRecoveryAt"] = nextRecovery.UnixMilli()
	}
	result["autoAdjust"] = auto
	return result, nil
}

func (c *Controller) History(limit int) ([]Adjustment, error) {
	if limit < 1 || limit > 200 {
		return nil, ErrInvalid
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := []Adjustment{}
	err := c.db.View(func(tx *state.Tx) error {
		for sequence := c.data.Sequence; sequence > 0 && len(out) < limit; sequence-- {
			var event Adjustment
			found, err := tx.Get("node-rate-history", fmt.Sprintf("%020d", sequence), &event)
			if err != nil {
				return err
			}
			if !found {
				return ErrNotFound
			}
			out = append(out, event)
		}
		return nil
	})
	return out, err
}
func (c *Controller) Detail(id, cursor string) (Detail, error) {
	if len(id) > 100 || len(cursor) > 160 {
		return Detail{}, ErrInvalid
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var out Detail
	err := c.db.View(func(tx *state.Tx) error {
		found, err := tx.Get("node-rate-events", id, &out.Event)
		if err != nil {
			return err
		}
		if !found {
			return ErrNotFound
		}
		out.ProcessRestarted = out.Event.ProcessID != c.processID
		out.HistoryComplete = true
		out.Done = true
		out.Events = []Adjustment{}
		incident := out.Event.IncidentID
		out.IncidentID = incident
		if incident == "" {
			if cursor != "" {
				return ErrInvalid
			}
			out.Events = append(out.Events, out.Event)
			return nil
		}
		for _, active := range c.data.Incidents {
			out.IncidentActive = out.IncidentActive || active == incident
		}
		prefix := incident + "/"
		if cursor != "" {
			if !strings.HasPrefix(cursor, prefix) {
				return ErrInvalid
			}
			if _, err := strconv.ParseUint(strings.TrimPrefix(cursor, prefix), 10, 64); err != nil {
				return ErrInvalid
			}
		}
		if err := tx.Scan("node-rate-incidents", prefix, "", 1, func(_ string, raw json.RawMessage) error {
			var trigger Adjustment
			if err := json.Unmarshal(raw, &trigger); err != nil {
				return err
			}
			out.TriggerEvent = &trigger
			return nil
		}); err != nil {
			return err
		}
		out.HistoryComplete = out.TriggerEvent != nil
		last := ""
		return tx.Scan("node-rate-incidents", prefix, cursor, 101, func(key string, raw json.RawMessage) error {
			if len(out.Events) == 100 {
				out.Done = false
				out.NextCursor = last
				return nil
			}
			var event Adjustment
			if err := json.Unmarshal(raw, &event); err != nil {
				return err
			}
			out.Events = append(out.Events, event)
			last = key
			return nil
		})
	})
	return out, err
}
