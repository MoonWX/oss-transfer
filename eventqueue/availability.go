package main

import (
	"context"
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
)

// Keep connectivity separate from rejected bodies, failed settlements and
// rebalance warnings. None of those alone should cost a full source listing.
// Only use probes that do not create resources or require account-wide access.
func brokerCheck(d driver) func(context.Context) error {
	switch d.name {
	case "kafka", "jetstream":
		return d.ready
	case "redis", "rabbitmq":
		return d.probe
	}
	return nil
}

func (m *managedQueue) checkSoon() {
	select {
	case m.check <- struct{}{}:
	default:
	}
}

func (m *managedQueue) watchBroker(probe func(context.Context) error) {
	var known, previous bool
	for m.ctx.Err() == nil {
		ctx, cancel := context.WithTimeout(m.ctx, probeTimeout)
		// Metadata can stay readable when the producer is denied or the
		// queue stops accepting writes. The Master retries the saved head
		// independently, so only a real receipt clears repeated refusals.
		online := probe(ctx) == nil && ctx.Err() == nil && m.publishFailures.Load() < 2
		cancel()
		if !known || online != previous {
			select {
			case <-m.ctx.Done():
				return
			case m.availability <- q.Availability{Online: online}:
			}
			previous, known = online, true
		}
		// Some SDKs silently reconnect or wait indefinitely on idle topics.
		// Probe those paths even without deliveries. Coalesce errors while
		// offline and cap request-driven checks to one per probe interval.
		select {
		case <-m.ctx.Done():
			return
		case <-time.After(probeInterval):
		}
		if online {
			select {
			case <-m.ctx.Done():
				return
			case <-m.check:
			case <-time.After(30*time.Second - probeInterval):
			}
		}
	}
}
