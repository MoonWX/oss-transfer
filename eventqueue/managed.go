package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/rpc"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MoonWX/oss-transfer/internal/objectevent"
	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
)

// One process per subscription keeps cloud SDK state, credentials and broker
// discovery isolated. Only its parent can access the anonymous pipes.
type managedQueue struct {
	publishFailures atomic.Uint32

	check        chan struct{}
	availability chan q.Availability
	consumer     *consumerHealth
	ctx          context.Context
	opened       atomic.Bool
	service      *service
	route        q.Route
	messages     chan q.Message
	problems     chan string
	mu           sync.Mutex
	sequence     uint64
	waiting      chan bool
	kafkaDone    chan struct{}
}

type controlPipe struct {
	io.Reader
	io.Writer
}

func (controlPipe) Close() error { return nil }

func runManaged() error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := rpc.NewServer()
	client := &managedQueue{ctx: ctx, messages: make(chan q.Message), problems: make(chan string, 1)}
	if err := server.RegisterName("Queue", client); err != nil {
		return errors.New("cannot start private queue service")
	}
	// EOF cancels outstanding deliveries even if an RPC is still waiting.
	pipe := controlPipe{Reader: os.Stdin, Writer: os.Stdout}
	finished := make(chan struct{})
	go func() { server.ServeConn(cancelOnEOF{pipe, cancel}); close(finished) }()
	select {
	case <-ctx.Done():
	case <-finished:
	}
	cancel()
	// Give Kafka a bounded chance to release its assignments. Do not depend
	// on the Master still being alive to reap a stuck child.
	client.waitForKafka()
	return nil
}

func (m *managedQueue) waitForKafka() {
	m.mu.Lock()
	done := m.kafkaDone
	m.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-time.After(1500 * time.Millisecond):
	}
}

type cancelOnEOF struct {
	controlPipe
	cancel context.CancelFunc
}

func (c cancelOnEOF) Read(b []byte) (int, error) {
	n, err := c.Reader.Read(b)
	if err != nil {
		c.cancel()
	}
	return n, err
}

func (m *managedQueue) Open(in q.Launch, res *q.Result) error {
	if in.Version != q.Protocol || !m.opened.CompareAndSwap(false, true) {
		return errSettings
	}
	res.Version = q.Protocol
	c, r := in.Connection, in.Route
	if c.Validate() != nil {
		return nil
	}
	if in.Probe {
		partial, err := probeConnection(m.ctx, c)
		res.OK = err == nil
		res.TransportOnly = partial
		return nil
	}
	if r.TaskID < 1 || r.Bucket == "" {
		return nil
	}
	binding, err := r.Binding.Resolve(c, r.ID)
	if err != nil || binding != r.Binding {
		return nil
	}
	d, err := managedDriver(c, binding, false)
	if err != nil {
		return nil
	}
	format := binding.Format
	if binding.Mode == q.Callback || binding.Mode == q.Receiver {
		format = objectevent.Webhook
	}
	s := &service{cfg: config{Bucket: r.Bucket, Delivery: &deliveryConfig{Format: format, RuleID: binding.RuleID}}, driver: d, managed: m, slots: make(chan struct{}, 16)}
	if binding.Quarantine != "" {
		dlq, err := managedDriver(c, binding, true)
		if err != nil || dlq.identity == d.identity {
			return nil
		}
		s.quarantine = newPublisher(dlq)
	}
	if binding.Mode == q.Callback {
		s.producer = newPublisher(d)
		if d.groupCommits {
			s.commits = make(chan pendingWrite, cap(s.slots))
			go s.commitLoop(m.ctx)
		}
	}
	m.mu.Lock()
	if m.ctx.Err() != nil {
		m.mu.Unlock()
		return m.ctx.Err()
	}
	if in.ReportGaps && d.watchGaps != nil {
		d.watchGaps(func(ctx context.Context, gap q.QueueGap) error {
			return m.transfer(ctx, q.Message{Gap: &gap})
		})
	}
	m.service = s
	m.route = r
	if in.ReportConsumerHealth && d.consumer != nil {
		m.consumer = d.consumer
		m.consumer.changes = make(chan q.Availability, 1)
		res.ConsumerHealth = true
	}
	if probe := brokerCheck(d); in.ReportAvailability && probe != nil {
		m.check = make(chan struct{}, 1)
		m.availability = make(chan q.Availability)
		go m.watchBroker(probe)
	}
	if c.Type == "kafka" {
		m.kafkaDone = make(chan struct{})
	}
	done := m.kafkaDone
	m.mu.Unlock()
	go func() {
		if done != nil {
			defer close(done)
		}
		s.relay(m.ctx)
	}()
	res.OK = true
	return nil
}

func (m *managedQueue) Publish(input q.Envelope, ok *bool) error {
	m.mu.Lock()
	s, route := m.service, m.route
	m.mu.Unlock()
	if s == nil || s.producer == nil || route.ID != input.RouteID || input.Bucket != route.Bucket || !q.ValidID(input.CallbackID) || len(input.Keys) == 0 || len(input.Keys) > objectevent.MaxRecords {
		return errSettings
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(input) != nil || buf.Len()-1 > maxMessage {
		return errMalformed
	}
	payload := buf.Bytes()[:buf.Len()-1]
	if _, err := normalize(objectevent.Webhook, "", route.Bucket, payload); err != nil {
		return errMalformed
	}
	*ok = s.enqueue(m.ctx, payload) == nil
	if *ok {
		m.publishFailures.Store(0)
	} else {
		m.publishFailures.Add(1)
		m.checkSoon()
	}
	return nil
}

func (m *managedQueue) Next(_ struct{}, out *q.Message) error {
	m.mu.Lock()
	availability := m.availability
	var changes <-chan q.Availability
	if m.consumer != nil {
		changes = m.consumer.changes
	}
	m.mu.Unlock()
	select {
	case *out = <-m.messages:
	case status := <-availability:
		out.Broker = &status
	case status := <-changes:
		out.Consumer = &status
	case out.Problem = <-m.problems:
	case <-m.ctx.Done():
		return m.ctx.Err()
	}
	return nil
}
func (m *managedQueue) problem(what string) {
	m.checkSoon()
	if m.consumer != nil {
		m.consumer.report(false)
		return
	}
	select {
	case m.problems <- what:
	default:
	}
}
func (m *managedQueue) Settle(in q.Receipt, ok *bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.waiting != nil && in.Sequence == m.sequence {
		m.waiting <- in.Success
		m.waiting = nil
		*ok = true
	}
	return nil
}

// A lost lease invalidates this sequence. A late reply cannot settle the next
// delivery, even when a broker redelivers the same key after a restart.
func (m *managedQueue) deliver(ctx context.Context, callback string, body []byte) error {
	return m.transfer(ctx, q.Message{CallbackID: callback, Body: body})
}

// Loss reports must be as durable as regular deliveries. In particular, a
// message sent on the lossy health channel cannot request a repair.
func (m *managedQueue) transfer(ctx context.Context, msg q.Message) error {
	ch := make(chan bool, 1)
	m.mu.Lock()
	if m.waiting != nil {
		m.mu.Unlock()
		return errDelivery
	}
	m.sequence++
	msg.Sequence = m.sequence
	m.waiting = ch
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		if m.waiting == ch {
			m.waiting = nil
		}
		m.mu.Unlock()
	}()
	select {
	case m.messages <- msg:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case yes := <-ch:
		if !yes {
			return errDelivery
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Callback producers tag each normalized publish with a stable task route.
// Independent Kafka/Redis consumer groups may read the same physical topic.
// A foreign route is acknowledged only within this group's own cursor.
func (m *managedQueue) decode(raw []byte) ([]byte, string, error) {
	b := m.route.Binding
	if b.Mode == q.Direct {
		payload, err := normalize(b.Format, b.RuleID, m.route.Bucket, raw)
		return payload, "", err
	}
	var msg q.Envelope
	if len(raw) > maxMessage || !strict(raw, &msg) || !q.ValidID(msg.RouteID) || !q.ValidID(msg.CallbackID) {
		return nil, "", errMalformed
	}
	if msg.RouteID != m.route.ID {
		return nil, "", nil
	}
	payload, err := normalize(objectevent.Webhook, "", m.route.Bucket, raw)
	return payload, msg.CallbackID, err
}
