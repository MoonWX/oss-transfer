package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
)

// A consumer may settle a message only after deliver returns nil. On
// failure it must not advance past that delivery in an ordered partition.
type deliver func(context.Context, []byte) error
type gapReporter func(context.Context, q.QueueGap) error
type sender struct {
	send     deliver
	sendMany func(context.Context, [][]byte) error
	close    func()
}
type driver struct {
	name, identity string
	groupCommits   bool
	// Set only by drivers that can distinguish a successful idle read
	// from a local timeout without a broker response.
	consumer *consumerHealth
	// Registered once during managed startup, before the consumer starts.
	watchGaps func(gapReporter)
	probe     func(context.Context) error
	// A receiver can check its real destination. A connection-only test
	// in the Master has no topic and must continue to use probe instead.
	ready   func(context.Context) error
	observe queueObserver
	publish func(context.Context) (*sender, error)
	consume func(context.Context, deliver) error
}
type options struct {
	Type string `json:"type"`
}
type constructor func(json.RawMessage, bool, bool) (driver, error)

var drivers = make(map[string]constructor)

func openDriver(raw json.RawMessage, consume, publish bool) (driver, error) {
	var o options
	if json.Unmarshal(raw, &o) != nil {
		return driver{}, errSettings
	}
	create, ok := drivers[o.Type]
	if !ok {
		return driver{}, errors.New("unknown queue type")
	}
	d, err := create(raw, consume, publish)
	if err != nil {
		return driver{}, err
	}
	d.name = o.Type
	d.identity = o.Type + ":" + d.identity
	return d, nil
}

// Serialize publisher confirms on one connection. On timeouts discard
// that connection. An uncertain publish can be replayed by the source.
type publisher struct {
	slot   chan struct{}
	open   func(context.Context) (*sender, error)
	writer *sender
}

func newPublisher(d driver) *publisher {
	return &publisher{slot: make(chan struct{}, 1), open: d.publish}
}
func (p *publisher) close() {
	if p == nil {
		return
	}
	p.slot <- struct{}{}
	defer func() { <-p.slot }()
	p.reset()
}
func (p *publisher) reset() {
	if p.writer != nil {
		p.writer.close()
		p.writer = nil
	}
}
func (p *publisher) write(ctx context.Context, b []byte) error {
	return p.writeMany(ctx, [][]byte{b})
}

func (p *publisher) writeMany(ctx context.Context, records [][]byte) error {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	select {
	case p.slot <- struct{}{}:
		defer func() { <-p.slot }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if p.writer == nil {
		s, err := p.open(ctx)
		if err != nil {
			return err
		}
		p.writer = s
	}
	var err error
	switch {
	case p.writer.sendMany != nil:
		err = p.writer.sendMany(ctx, records)
	case len(records) == 1:
		err = p.writer.send(ctx, records[0])
	default:
		err = errUnconfirmed
	}
	if err != nil {
		p.reset()
	}
	return err
}

var (
	errMalformed   = errors.New("invalid message or wrong source bucket")
	errDelivery    = errors.New("Master delivery failed")
	errQuarantine  = errors.New("quarantine publish failed")
	errUnconfirmed = errors.New("no broker confirmation")
)

func failure(err error) string {
	for _, known := range []error{errMalformed, errDelivery, errQuarantine, errUnconfirmed} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	return "queue connection, receive or settlement failed"
}

func (s *service) forward(ctx context.Context, b []byte) error {
	d := s.cfg.Delivery
	var payload []byte
	var callbackID string
	var err error
	if s.managed != nil {
		payload, callbackID, err = s.managed.decode(b)
	} else {
		payload, err = normalize(d.Format, d.RuleID, s.cfg.Bucket, b)
	}
	if err != nil {
		// Malformed messages may only leave the source after a separate
		// operator-selected destination confirms them. Never quarantine a
		// transient delivery failure, expired credential or full Master queue.
		if s.quarantine == nil || len(b) > maxMessage {
			return errMalformed
		}
		// A misrouted quarantine must never be wrapped and republished in
		// a loop, even if two broker addresses alias the same destination.
		var prior struct {
			Body json.RawMessage `json:"bodyBase64"`
		}
		if json.Unmarshal(b, &prior) == nil && prior.Body != nil {
			return errMalformed
		}
		// Text-only brokers must preserve even a malformed, binary payload.
		envelope, _ := json.Marshal(struct {
			Format string `json:"format"`
			Body   []byte `json:"bodyBase64"`
		}{d.Format, b})
		if s.quarantine.write(ctx, envelope) != nil {
			return errQuarantine
		}
		s.stats.rejected.Add(1)
		slog.Warn("invalid input sent to quarantine")
		return nil
	}
	if len(payload) == 0 {
		s.stats.ignored.Add(1)
		return nil
	}
	if s.managed != nil {
		err = s.managed.deliver(ctx, callbackID, payload)
	} else {
		err = s.post(ctx, payload)
	}
	if err != nil {
		return err
	}
	s.stats.delivered.Add(1)
	return nil
}

// Retry the current record while the Master or its quarantine destination
// is offline. Returning the latter failure to the broker on every retry
// could exhaust the original record's delivery limit before it is copied.
// A lost lease may cause a duplicate,
// which the Master's current-key probe handles like any repeated event.
func (s *service) handoff(ctx context.Context, b []byte) error {
	return retryDelivery(ctx, func() error { return s.forward(ctx, b) }, func(ctx context.Context, reason error, delay time.Duration) error {
		s.stats.retries.Add(1)
		if s.managed != nil && errors.Is(reason, errQuarantine) {
			s.managed.problem(failure(reason))
		}
		slog.Warn("holding current message for retry", "reason", failure(reason), "retry", delay.Round(time.Millisecond))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
			return nil
		}
	})
}

func retryDelivery(ctx context.Context, attempt func() error, pause func(context.Context, error, time.Duration) error) error {
	delay := time.Second
	for ctx.Err() == nil {
		err := attempt()
		if !errors.Is(err, errDelivery) && !errors.Is(err, errQuarantine) {
			return err
		}
		if err := pause(ctx, err, delay+rand.N(delay/4)); err != nil {
			return err
		}
		delay = min(delay*2, 30*time.Second)
	}
	return ctx.Err()
}

func (s *service) relay(ctx context.Context) {
	// Recreate the consumer on loss of the connection or a failed hand-off.
	// In particular, never continue a Kafka session past a failed record.
	delay := time.Second
	for ctx.Err() == nil {
		before := s.stats.delivered.Load()
		err := s.driver.consume(ctx, s.handoff)
		if ctx.Err() != nil {
			return
		}
		if s.stats.delivered.Load() != before {
			delay = time.Second
		}
		s.stats.retries.Add(1)
		wait := delay + rand.N(delay/4)
		if s.managed != nil {
			s.managed.problem(failure(err))
		}
		slog.Warn("consumer will reconnect", "reason", failure(err), "after", wait.Round(time.Millisecond))
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		delay = min(delay*2, 30*time.Second)
	}
}

// Keep a delivery invisible while the Master is down. Stop and join the
// renewer before settling: some brokers rotate the receipt handle on renewal.
// A failed renewal invalidates ownership even if the HTTP request succeeded.
func underLease(ctx context.Context, accept deliver, body []byte, interval time.Duration, renew func(context.Context) error) error {
	if interval <= 0 {
		return errUnconfirmed
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := make(chan struct{})
	finished := make(chan error, 1)
	go func() {
		tick := time.NewTicker(interval)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				finished <- nil
				return
			case <-ctx.Done():
				finished <- ctx.Err()
				return
			case <-tick.C:
				deadline, done := context.WithTimeout(ctx, min(interval, 10*time.Second))
				err := renew(deadline)
				done()
				if err != nil {
					cancel()
					finished <- errUnconfirmed
					return
				}
			}
		}
	}()
	err := accept(child, body)
	close(stop)
	if leaseErr := <-finished; leaseErr != nil {
		return leaseErr
	}
	if err != nil {
		return err
	}
	return ctx.Err()
}
