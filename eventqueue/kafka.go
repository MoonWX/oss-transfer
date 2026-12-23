package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
	"github.com/twmb/franz-go/pkg/kversion"
	"github.com/twmb/franz-go/pkg/sasl/scram"
)

func init() { drivers["kafka"] = kafkaDriver }

type kafkaSettings struct {
	options
	Brokers        []string `json:"brokers"`
	Topic          string   `json:"topic"`
	Group          string   `json:"group"`
	SessionSeconds int      `json:"sessionTimeoutSeconds,omitempty"`
	Plaintext      bool     `json:"plaintext"`
	Username       string   `json:"username"`
	PasswordEnv    string   `json:"passwordEnv"`
	SASL           string   `json:"sasl"`
}

func kafkaDriver(raw json.RawMessage, read, write bool) (driver, error) {
	var o kafkaSettings
	if !strict(raw, &o) || len(o.Brokers) == 0 || !validTopic(o.Topic) || read && o.Group == "" {
		return driver{}, errSettings
	}
	if o.SessionSeconds == 0 {
		o.SessionSeconds = 12
	}
	if o.SessionSeconds < 9 || o.SessionSeconds > 300 {
		return driver{}, errSettings
	}
	for _, addr := range o.Brokers {
		host, port, err := net.SplitHostPort(addr)
		if err != nil || host == "" || !validPort(port) || o.Plaintext && !loopback(host) {
			return driver{}, errSettings
		}
	}
	base := []kgo.Opt{kgo.SeedBrokers(o.Brokers...), kgo.DialTimeout(5 * time.Second)}
	if o.Plaintext {
		// Broker discovery can return addresses other than the bootstrap seed.
		base = append(base, kgo.Dialer(func(ctx context.Context, _ string, addr string) (net.Conn, error) {
			return localDial(ctx, addr)
		}))
	} else {
		base = append(base, kgo.DialTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12}))
	}
	if o.Username != "" || o.PasswordEnv != "" || o.SASL != "" {
		pass, err := secret(o.PasswordEnv)
		if err != nil || pass == "" || o.Username == "" {
			return driver{}, errSettings
		}
		auth := scram.Auth{User: o.Username, Pass: pass}
		switch o.SASL {
		case "scram-sha-256":
			base = append(base, kgo.SASL(auth.AsSha256Mechanism()))
		case "scram-sha-512":
			base = append(base, kgo.SASL(auth.AsSha512Mechanism()))
		default:
			return driver{}, errSettings
		}
	}
	// Publication and consumption have independent clients. Never let
	// appending options share spare backing storage across the two.
	base = base[:len(base):len(base)]
	brokers := slices.Clone(o.Brokers)
	slices.Sort(brokers)
	var gaps *kafkaGapWatch
	return driver{identity: strings.Join(brokers, ",") + "/" + o.Topic,
		watchGaps: func(report gapReporter) {
			gaps = newKafkaGapWatch(o.Topic, o.Group, report)
		},
		observe: kafkaObserver(base, o.Topic),
		ready: func(ctx context.Context) error {
			// v4 is the first Metadata request with the auto-create switch.
			c, err := kgo.NewClient(append(base, kgo.MinVersions(kversion.V0_11_0()))...)
			if err != nil {
				return err
			}
			defer c.Close()
			req := kmsg.NewPtrMetadataRequest()
			req.AllowAutoTopicCreation = false
			req.IncludeTopicAuthorizedOperations = true
			req.Topics = []kmsg.MetadataRequestTopic{{Topic: &o.Topic}}
			metadata, err := req.RequestWith(ctx, c)
			if err != nil {
				return err
			}
			return topicReady(metadata, o.Topic)
		},
		probe: func(ctx context.Context) error {
			c, err := kgo.NewClient(base...)
			if err != nil {
				return err
			}
			defer c.Close()
			return c.Ping(ctx)
		},
		publish: func(ctx context.Context) (*sender, error) {
			c, err := kgo.NewClient(append(base, kgo.RequiredAcks(kgo.AllISRAcks()), kgo.ProducerBatchMaxBytes(maxMessage+4096), kgo.RecordDeliveryTimeout(10*time.Second))...)
			if err != nil {
				return nil, err
			}
			return &sender{close: c.Close, sendMany: func(ctx context.Context, batch [][]byte) error {
				records := make([]*kgo.Record, len(batch))
				for j, body := range batch {
					records[j] = &kgo.Record{Topic: o.Topic, Value: body}
				}
				// A partial result fails the batch. Redelivery of a probe for
				// the same object is safe, acknowledging an unsent probe is not.
				return c.ProduceSync(ctx, records...).FirstErr()
			}}, nil
		},
		consume: func(ctx context.Context, accept deliver) error {
			opts := append(base, kgo.ConsumerGroup(o.Group), kgo.ConsumeTopics(o.Topic),
				kgo.SessionTimeout(time.Duration(o.SessionSeconds)*time.Second),
				kgo.DisableAutoCommit(), kgo.BlockRebalanceOnPoll(),
				kgo.FetchIsolationLevel(kgo.ReadCommitted()), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
			poll := ctx
			limit := 1
			if gaps != nil {
				// The managed Master records and coalesces each key before
				// acknowledging it. Keep standalone HTTP relays on single commits.
				limit = kafkaPollLimit
				// A failed hand-off survives the consumer reconnect, even if
				// the partition is empty or another member now owns it.
				if err := gaps.flush(ctx); err != nil {
					return err
				}
				poll = gaps.arm(ctx)
				defer gaps.stop()
				opts = append(opts, kgo.OnOffsetsFetched(func(ctx context.Context, c *kgo.Client, r *kmsg.OffsetFetchResponse) error {
					gaps.assigned(ctx, c, r)
					return nil
				}))
			}
			c, err := kgo.NewClient(opts...)
			if err != nil {
				return err
			}
			defer c.CloseAllowingRebalance()
			commits := kafkaCommits{topic: o.Topic, seen: make(map[int32]bool), commit: c.CommitRecords}
			for ctx.Err() == nil {
				fetch := c.PollRecords(poll, limit)
				if gaps != nil {
					gaps.inspect(fetch, c.CommittedOffsets)
					if wake := poll.Err(); wake != nil {
						if err := ctx.Err(); err != nil {
							return err
						}
						gaps.recheck(ctx, c, c.CommittedOffsets)
						if err := ctx.Err(); err != nil {
							return err
						}
						poll = gaps.arm(ctx)
						// A wake-up can race a real record. Only a synthetic
						// empty poll may release ownership before the receipt.
						emptyWake := fetch.Err0() == wake && fetch.Empty() && fetch[0].Topics[0].Topic == ""
						if emptyWake {
							c.AllowRebalance()
						}
						if err := gaps.flush(ctx); err != nil {
							return err
						}
						if emptyWake {
							continue
						}
					}
				}
				if failures := fetch.Errors(); len(failures) != 0 {
					return failures[0].Err
				}
				records := fetch.Records()
				started := time.Now()
				if err := commits.deliver(ctx, records, accept); err != nil {
					return err
				}
				// A stalled delivery can outlive every later record in the
				// log. Let buffered records settle before checking again.
				if gaps != nil && len(records) > 0 && time.Since(started) >= 5*time.Second {
					gaps.schedule(0, true)
				}
				c.AllowRebalance()
			}
			return ctx.Err()
		},
	}, nil
}

// Group offset commits only within a single poll. An isolated delivery never
// waits for more traffic. On a crash, confirmed records from the current
// batch can be replayed alongside the unconfirmed ones.
const kafkaPollLimit = 16

type kafkaCommits struct {
	topic  string
	seen   map[int32]bool
	commit func(context.Context, ...*kgo.Record) error
}

func (k kafkaCommits) flush(ctx context.Context, confirmed []*kgo.Record) error {
	if len(confirmed) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	ack, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return k.commit(ack, confirmed...)
}

// Keep delivery serial and retain the assignment until the commit returns.
// On any failure, stop at the first unconfirmed record, even if later
// records belong to other partitions. Never commit the fetch's high water.
func (k kafkaCommits) deliver(ctx context.Context, records []*kgo.Record, accept deliver) error {
	start := time.Now()
	first := 0
	for i, r := range records {
		if err := ctx.Err(); err != nil {
			return err
		}
		var err error
		if r == nil || r.Topic != k.topic || r.Partition < 0 || r.Offset < 0 {
			err = errMalformed
		} else {
			err = accept(ctx, r.Value)
		}
		if err != nil {
			if commitErr := k.flush(ctx, records[first:i]); commitErr != nil {
				return commitErr
			}
			return err
		}
		// Establish each partition's first durable position right away:
		// expiry can only be detected with an actual committed offset.
		end := i + 1
		if !k.seen[r.Partition] || end == len(records) ||
			end-first >= kafkaPollLimit || time.Since(start) >= 50*time.Millisecond {
			if err := k.flush(ctx, records[first:end]); err != nil {
				return err
			}
			k.seen[r.Partition] = true
			first = end
			start = time.Now()
		}
	}
	return nil
}

func validTopic(s string) bool {
	if len(s) == 0 || len(s) > 249 || s == "." || s == ".." {
		return false
	}
	for _, c := range s {
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func topicReady(m *kmsg.MetadataResponse, name string) error {
	if m == nil || len(m.Topics) != 1 {
		return errUnconfirmed
	}
	t := m.Topics[0]
	if t.ErrorCode != 0 || t.IsInternal || t.Topic == nil || *t.Topic != name || len(t.Partitions) == 0 {
		return errUnconfirmed
	}
	// A Describe-only producer can read healthy metadata but cannot send.
	// Older brokers and proxies may omit the optional operations bitmap.
	omitted := kmsg.NewMetadataResponseTopic().AuthorizedOperations
	if m.Version >= 8 && t.AuthorizedOperations != omitted && t.AuthorizedOperations&(1<<kmsg.ACLOperationWrite) == 0 {
		return errUnconfirmed
	}
	for _, p := range t.Partitions {
		if p.ErrorCode != 0 || p.Leader < 0 || !slices.Contains(p.ISR, p.Leader) {
			return errUnconfirmed
		}
	}
	return nil
}
