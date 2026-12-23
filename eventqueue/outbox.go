package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MoonWX/oss-transfer/internal/eventoutbox"
	"github.com/MoonWX/oss-transfer/internal/state"
)

// Keep the location independent of the destination. A configuration edit
// must not silently orphan a backlog or replay it to another queue.
func (s *service) journalPath(configFile string) (string, error) {
	if file := s.cfg.Ingress.OutboxFile; file != "" {
		return file, nil
	}
	if c := s.cfg.Console; c != nil {
		return filepath.Join(c.StateFile+".outbox", "events.db"), nil
	}
	if dir := os.Getenv("STATE_DIRECTORY"); dir != "" && filepath.IsAbs(dir) && len(filepath.SplitList(dir)) == 1 {
		return filepath.Join(dir, "events.db"), nil
	}
	root, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	full, err := filepath.Abs(configFile)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256([]byte(full))
	return filepath.Join(root, "oss-transfer", "receivers", hex.EncodeToString(hash[:16]), "events.db"), nil
}

func (s *service) journalOwner() string {
	i := s.cfg.Ingress
	group := ""
	if c := s.cfg.Console; c != nil {
		group = c.ReceiverID
	}
	// Include wire options such as a Redis field or a FIFO message group.
	// The driver identity also covers resolved endpoints such as Service Bus.
	var options map[string]any
	_ = json.Unmarshal(s.cfg.Queue, &options)
	for k := range options {
		if strings.HasSuffix(strings.ToLower(k), "env") {
			delete(options, k)
		}
	}
	raw, _ := json.Marshal([]any{s.driver.identity, options, s.cfg.Bucket, i.Provider, i.RuleID, i.Prefix, i.QueueFormat, group})
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}

func (s *service) openJournal(configFile string) error {
	file, err := s.journalPath(configFile)
	if err != nil {
		return errors.New("set ingress.outboxFile to a private persistent path")
	}
	db, err := state.OpenReceiverJournal(file)
	if err != nil {
		return errors.New("cannot open event journal: use a private writable directory and one file per instance")
	}
	j := eventoutbox.Journal{DB: db, Prefix: "receiver/", Owner: s.journalOwner()}
	st, err := j.Stats()
	if err != nil {
		_ = db.Close()
		if errors.Is(err, eventoutbox.ErrOwner) {
			return errors.New("pending notifications exist: restore the original receiver configuration and drain the queue before switching")
		}
		return errors.New("cannot read pending notification journal")
	}
	s.journal = &j
	limit := 1
	if s.driver.groupCommits {
		limit = cap(s.slots)
	}
	s.outbox = eventoutbox.New(j, limit, s.sendJournal)
	if s.receiver != nil {
		s.receiver.journal = s.journal
		s.receiver.awaitingAck = st.Pending > 0
	}
	slog.Info("durable notification journal", "pending", st.Pending, "bytes", st.Bytes)
	return nil
}

func (s *service) sendJournal(ctx context.Context, bodies [][]byte) error {
	if s.kafkaReceiver() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, kafkaReceiverAckTimeout)
		defer cancel()
	}
	err := s.producer.writeMany(ctx, bodies)
	if err != nil {
		if s.receiver != nil {
			s.receiver.publishFailure()
		}
		return err
	}
	if s.receiver != nil {
		s.receiver.publishConfirmed()
	}
	s.stats.published.Add(uint64(len(bodies)))
	return nil
}

// Both wire formats here are generated locally after authentication and
// normalization. Keep one large valid delivery from blocking replay forever
// on brokers with a smaller per-message limit. Split at object boundaries.
func journalBodies(body []byte) ([][]byte, error) {
	const limit = 60 << 10
	if len(body) <= limit {
		return [][]byte{body}, nil
	}
	var envelope map[string]json.RawMessage
	if len(body) > maxMessage || json.Unmarshal(body, &envelope) != nil {
		return nil, errMalformed
	}
	field := "keys"
	if _, jd := envelope["Records"]; jd {
		field = "Records"
	}
	var items []json.RawMessage
	if json.Unmarshal(envelope[field], &items) != nil || len(items) == 0 {
		return nil, errMalformed
	}
	var batches [][]byte
	for len(items) > 0 {
		// Reserve space for the route, callback and bucket identifiers.
		var part bytes.Buffer
		part.WriteByte('[')
		n := 0
		for n < len(items) && part.Len()+len(items[n])+2 <= limit-4096 {
			if n != 0 {
				part.WriteByte(',')
			}
			part.Write(items[n])
			n++
		}
		if n == 0 {
			return nil, errMalformed
		}
		part.WriteByte(']')
		envelope[field] = part.Bytes()
		var batch bytes.Buffer
		enc := json.NewEncoder(&batch)
		enc.SetEscapeHTML(false)
		if enc.Encode(envelope) != nil || batch.Len()-1 > limit {
			return nil, errMalformed
		}
		batches = append(batches, batch.Bytes()[:batch.Len()-1])
		items = items[n:]
	}
	return batches, nil
}

func (s *service) publishNotice(ctx context.Context, body []byte) error {
	if s.journal == nil {
		if s.kafkaReceiver() && !s.receiver.ready() {
			return errUnconfirmed
		}
		if err := s.enqueue(ctx, body); err != nil {
			if s.receiver != nil {
				s.receiver.publishFailure()
			}
			return err
		}
		s.stats.published.Add(1)
		return nil
	}
	batches, err := journalBodies(body)
	if err != nil {
		return err
	}
	var ticket uint64
	if err := s.journal.DB.Update(func(tx *state.Tx) error {
		for _, payload := range batches {
			seq, err := s.journal.Append(tx, payload)
			if err != nil {
				return err
			}
			ticket = seq
		}
		return nil
	}); err != nil {
		if s.receiver != nil && !errors.Is(err, eventoutbox.ErrFull) {
			s.receiver.journalFailure()
		}
		return err
	}
	// Keep accepting authenticated hints even if every broker is down.
	// Preserve the original receipt contract: a disk write alone is not
	// a successful external-queue publish.
	if s.kafkaReceiver() && !s.receiver.ready() {
		s.outbox.Notify()
		return errUnconfirmed
	}
	timeout := 12 * time.Second
	if s.kafkaReceiver() {
		timeout = kafkaReceiverAckTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return s.outbox.Wait(ctx, ticket)
}

func (s *service) runWithJournal(ctx context.Context, configFile string) error {
	if s.cfg.Ingress != nil {
		if err := s.openJournal(configFile); err != nil {
			return err
		}
		defer s.journal.DB.Close()
	}
	return s.run(ctx)
}
