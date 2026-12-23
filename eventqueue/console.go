package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
)

// The console is optional. A standalone receiver never contacts Master.
type consoleConfig struct {
	MasterURL  string `json:"masterUrl"`
	ReceiverID string `json:"receiverId"`
	Replica    string `json:"replica"`
	TokenEnv   string `json:"tokenEnv"`
	StateFile  string `json:"stateFile"`
}
type queueObserver func(context.Context, []q.Grant, string) map[string]q.QueueSample

// Backends without independent consumer groups already have an exclusive
// subscription. A resource query must not dequeue or acknowledge a message.
func queueDepth(read func(context.Context) (int64, error)) queueObserver {
	return func(ctx context.Context, grants []q.Grant, _ string) map[string]q.QueueSample {
		if len(grants) != 1 {
			return nil
		}
		n, err := read(ctx)
		if err != nil || n < 0 {
			return nil
		}
		return map[string]q.QueueSample{grants[0].Route: {Lag: n}}
	}
}

type receiverConsole struct {
	config     consoleConfig
	token      string
	report     q.ReplicaReport
	client     *http.Client
	wake       chan struct{}
	mu         sync.RWMutex
	current    q.ReceiverSnapshot
	savedUntil int64
	// The offline lease lets a known grant keep working. Only a recent
	// successful heartbeat is evidence that an unknown grant is invalid.
	controlUntil    time.Time
	revoked         bool
	savedRevocation bool
	retired         []string // bounded hashes of credentials removed by Master
	// Only the control loop reads this. An interrupted heartbeat forces
	// one complete window on reconnect, even if no new sample is available.
	incremental bool
	verified    map[string]bool
	history     map[string][]q.QueueSample
}

func newReceiverConsole(c config) (*receiverConsole, error) {
	opt := *c.Console
	token, err := secret(opt.TokenEnv)
	if err != nil || !tokenPattern.MatchString(token) || !q.ValidID(opt.ReceiverID) || !q.ValidReplicaName(opt.Replica) || !q.ValidOrigin(opt.MasterURL) ||
		!filepath.IsAbs(opt.StateFile) || filepath.Clean(opt.StateFile) != opt.StateFile {
		return nil, errors.New("invalid receiver console settings or missing replica token")
	}
	var queue struct {
		Type, URL, Topic, Queue, Stream, Subject, Field, QueueType, MessageGroup string
		Endpoint, Namespace, Project, Region, ConnectionEnv                      string
		Brokers                                                                  []string
		Plaintext                                                                bool
	}
	if json.Unmarshal(c.Queue, &queue) != nil {
		return nil, errSettings
	}
	broker := q.Connection{Profile: q.Profile{Type: queue.Type, Address: queue.URL, Namespace: queue.Namespace, Plaintext: queue.Plaintext}}
	switch queue.Type {
	case "servicebus":
		broker.ConnectionString, err = secret(queue.ConnectionEnv)
		if err != nil {
			return nil, errSettings
		}
	case "kafka":
		broker.Address = strings.Join(queue.Brokers, ",")
	case "rocketmq", "smq":
		broker.Address = queue.Endpoint
	case "sqs":
		broker.Address = queue.Region
	case "pubsub":
		broker.Address = queue.Project
	}
	brokerKey := broker.BrokerKey()
	channel := queue.Queue
	switch queue.Type {
	case "kafka", "pulsar", "rocketmq", "pubsub":
		channel = queue.Topic
	case "jetstream", "redis":
		channel = queue.Stream
	case "sqs":
		channel = queue.URL
	}
	if queue.Type == "redis" && queue.Field == "" {
		queue.Field = "body"
	}
	if channel == "" || brokerKey == "" {
		return nil, errSettings
	}
	return &receiverConsole{
		config: opt, token: token,
		report:   q.ReplicaReport{BrokerKey: brokerKey, QueueType: queue.QueueType, MessageGroup: queue.MessageGroup, Type: queue.Type, Provider: c.Ingress.Provider, Bucket: c.Bucket, Prefix: c.Ingress.Prefix, Channel: channel, Field: queue.Field, Subject: queue.Subject},
		client:   &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		verified: make(map[string]bool), history: make(map[string][]q.QueueSample), wake: make(chan struct{}, 1),
	}, nil
}

func (c *receiverConsole) valid(now time.Time) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return !c.revoked && c.current.Until > now.UnixMilli()
}

func (c *receiverConsole) lookup(token string, now time.Time) *q.Grant {
	grant, _ := c.authorize(callbackHash(token), now)
	return grant
}

func callbackHash(token string) string {
	if !tokenPattern.MatchString(token) {
		return ""
	}
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

// A retry never grants access. Another replica may already know a newly
// issued token, or a draft may have become a task during a disconnection.
func (c *receiverConsole) authorize(hash string, now time.Time) (grant *q.Grant, retry bool) {
	if hash == "" {
		return nil, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.revoked {
		return nil, false
	}
	expired := now.UnixMilli() >= c.current.Until
	for i := range c.current.Grants {
		a := &c.current.Grants[i]
		if !a.MonitorOnly && hmac.Equal([]byte(hash), []byte(a.Hash)) {
			if expired || a.Expires != 0 && a.Expires <= now.UnixMilli() {
				return nil, true
			}
			known := *a
			return &known, false
		}
	}
	if !expired && now.Before(c.controlUntil) {
		return nil, false
	}
	for _, old := range c.retired {
		if hmac.Equal([]byte(hash), []byte(old)) {
			return nil, false
		}
	}
	return nil, true
}
func (c *receiverConsole) confirm(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.verified[id] {
		return
	}
	for _, a := range c.current.Grants {
		if a.ID == id && !a.Confirmed {
			c.verified[id] = true
			select {
			case c.wake <- struct{}{}:
			default:
			}
			return
		}
	}
}

func (c *receiverConsole) acceptable(s q.ReceiverSnapshot, now time.Time) bool {
	if s.ReceiverID != c.config.ReceiverID || s.Until <= now.UnixMilli() || s.Until > now.Add(q.ReceiverLease+time.Minute).UnixMilli() || s.Grants == nil || len(s.Grants) > q.MaxGrants {
		return false
	}
	ids, routes := map[string]bool{}, map[string]bool{}
	for _, a := range s.Grants {
		if a.MonitorOnly {
			if !q.ValidID(a.Route) || routes[a.Route] || a != (q.Grant{MonitorOnly: true, Route: a.Route, Group: a.Group, Active: true}) {
				return false
			}
			routes[a.Route] = true
			continue
		}
		hash := sha256.Sum256([]byte(a.Hash))
		scope := a.Prefix
		if a.ObjectKey != "" {
			scope = a.ObjectKey
		}
		if _, e := hex.DecodeString(a.Hash); e != nil || !q.ValidID(a.Route) || a.ID != hex.EncodeToString(hash[:16]) || len(a.Hash) != 64 || ids[a.ID] || routes[a.Route] || !validateFormat(c.report.Provider, a.Rule) ||
			(a.ObjectKey != "" && a.Prefix != "") || len(scope) > 1024 || !bytes.HasPrefix([]byte(scope), []byte(c.report.Prefix)) ||
			a.Active != (a.Expires == 0) || a.Expires < 0 {
			return false
		}
		ids[a.ID] = true
		routes[a.Route] = true
	}
	return true
}

// The cache contains only scoped hashes and routing metadata. Bind it to
// this replica, queue, scope and operator-issued token to reject stale files
// left by a different installation. Never store a plaintext callback token.
func (c *receiverConsole) mac(raw []byte) []byte {
	m := hmac.New(sha256.New, []byte(c.token))
	_ = json.NewEncoder(m).Encode(c.config)
	_ = json.NewEncoder(m).Encode(c.report)
	m.Write(raw)
	return m.Sum(nil)
}

const cacheMarker = "OSS-TRANSFER-RECEIVER-1\n"

// Never replace an unrelated file, directory, or symlink specified by mistake.
func readReceiverCache(path string) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() <= int64(len(cacheMarker)+sha256.Size) || fi.Size() > 1<<20 {
		return nil, errSettings
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	current, e := f.Stat()
	if e != nil || !os.SameFile(fi, current) {
		return nil, errSettings
	}
	raw, e := io.ReadAll(io.LimitReader(f, 1<<20))
	if e != nil || len(raw) <= len(cacheMarker)+sha256.Size || !bytes.HasPrefix(raw, []byte(cacheMarker)) {
		return nil, errSettings
	}
	return raw[len(cacheMarker):], nil
}

func (c *receiverConsole) load(now time.Time) bool {
	raw, err := readReceiverCache(c.config.StateFile)
	if err != nil || len(raw) <= sha256.Size || !hmac.Equal(raw[:sha256.Size], c.mac(raw[sha256.Size:])) {
		return false
	}
	var snapshot q.ReceiverSnapshot
	if !strict(raw[sha256.Size:], &snapshot) {
		return false
	}
	// An authenticated empty snapshot records an explicit rejection by
	// Master. Restarting offline must not turn that into a transient error.
	revoked := snapshot.ReceiverID == "" && snapshot.Until == 0 && snapshot.Grants == nil
	if !revoked && !c.acceptable(snapshot, now) {
		return false
	}
	c.mu.Lock()
	c.current, c.savedUntil = snapshot, snapshot.Until
	c.controlUntil, c.revoked = time.Time{}, revoked
	c.savedRevocation = revoked
	c.mu.Unlock()
	return !revoked
}
func (c *receiverConsole) persist(s q.ReceiverSnapshot) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	path := c.config.StateFile
	if _, e := readReceiverCache(path); e != nil && !errors.Is(e, os.ErrNotExist) {
		return e
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".receiver-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(append(append([]byte(cacheMarker), c.mac(raw)...), raw...)); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (c *receiverConsole) update(next q.ReceiverSnapshot) error {
	// The control loop is the sole writer. Keep filesystem operations out
	// of the read path for incoming events.
	c.mu.Lock()
	changed := c.current.ReceiverID != next.ReceiverID || c.current.Quarantine != next.Quarantine || !slices.Equal(c.current.Grants, next.Grants)
	save := changed || next.Until-c.savedUntil >= time.Hour.Milliseconds() || next.ReceiverID == "" && !c.savedRevocation
	if next.ReceiverID == "" {
		c.revoked = true
	}
	c.mu.Unlock()
	var err error
	if save {
		err = c.persist(next)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.current = q.ReceiverSnapshot{}
		c.savedUntil = 0
		c.savedRevocation = false
		return err
	}
	if save {
		c.savedUntil = next.Until
		c.savedRevocation = next.ReceiverID == ""
	}
	if changed && next.ReceiverID != "" {
		// During a subsequent outage keep explicitly withdrawn credentials
		// distinct from new credentials this replica has not yet seen.
		for _, old := range c.current.Grants {
			if !old.MonitorOnly && !slices.ContainsFunc(next.Grants, func(a q.Grant) bool { return a.ID == old.ID }) {
				c.retired = append(c.retired, old.Hash)
			}
		}
		if n := len(c.retired) - q.MaxGrants; n > 0 {
			c.retired = c.retired[n:]
		}
		// Tell Master immediately which credentials are safe to display.
		select {
		case c.wake <- struct{}{}:
		default:
		}
	}
	c.current = next
	c.revoked = next.ReceiverID == ""
	for id := range c.verified {
		if !slices.ContainsFunc(next.Grants, func(a q.Grant) bool { return a.ID == id && !a.Confirmed }) {
			delete(c.verified, id)
		}
	}
	for route := range c.history {
		if !slices.ContainsFunc(next.Grants, func(a q.Grant) bool { return a.Route == route && a.Active }) {
			delete(c.history, route)
		}
	}
	return nil
}
func (c *receiverConsole) heartbeat(ctx context.Context, ready bool) (err error) {
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if err != nil {
			c.controlUntil = time.Time{}
		} else {
			c.controlUntil = time.Now().Add(q.ReceiverFresh)
		}
	}()
	r := c.report
	r.Ready = ready && c.valid(time.Now())
	c.mu.RLock()
	for _, a := range c.current.Grants {
		if a.MonitorOnly {
			continue
		}
		r.Applied = append(r.Applied, a.ID)
		if c.verified[a.ID] {
			r.Confirmed = append(r.Confirmed, a.ID)
		}
	}
	r.History = make(map[string][]q.QueueSample, len(c.history))
	for route, points := range c.history {
		if c.incremental && len(points) > 1 {
			points = points[len(points)-1:]
		}
		r.History[route] = points
	}
	c.incremental = false
	body, err := json.Marshal(r)
	c.mu.RUnlock()
	if err != nil {
		return err
	}
	target := c.config.MasterURL + "/api/receivers/" + c.config.ReceiverID + "/replicas/" + c.config.Replica + "/sync"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.token)
	res, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == 403 || res.StatusCode == 409 || res.StatusCode == 410 {
		if err = c.update(q.ReceiverSnapshot{}); err != nil {
			return err
		}
		return errSettings
	}
	if res.StatusCode != 200 {
		return errSettings
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	var next q.ReceiverSnapshot
	if err != nil || len(raw) >= 1<<20 || !strict(raw, &next) || !c.acceptable(next, time.Now()) {
		return errSettings
	}
	c.incremental = !next.Refill
	next.Refill = false
	return c.update(next)
}

func (c *receiverConsole) run(ctx context.Context, s *service) {
	defer c.client.CloseIdleConnections()
	c.load(time.Now())
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	var last bool
	for first := true; ctx.Err() == nil; first = false {
		ok := c.heartbeat(ctx, s.receiver.brokerReady()) == nil
		if ctx.Err() != nil {
			return
		}
		if first || last != ok {
			slog.Info("receiver control connection", "connected", ok)
		}
		last = ok
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-c.wake:
		}
	}
}

// Observe independently of the heartbeat. A slow or denied lag query must
// never affect readiness or publishing. Re-send a bounded window so the
// graph includes observations from a Master outage.
func (c *receiverConsole) sample(ctx context.Context, observe queueObserver) {
	tick := time.NewTicker(q.SampleInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		c.mu.RLock()
		s := c.current
		c.mu.RUnlock()
		if time.Now().UnixMilli() >= s.Until {
			continue
		}
		var active []q.Grant
		for _, a := range s.Grants {
			if a.Active {
				active = append(active, a)
			}
		}
		if len(active) == 0 {
			continue
		}
		probe, cancel := context.WithTimeout(ctx, 4*time.Second)
		points := observe(probe, active, s.Quarantine)
		cancel()
		c.mu.Lock()
		for route, v := range points {
			if !slices.ContainsFunc(c.current.Grants, func(a q.Grant) bool { return a.Route == route && a.Active }) {
				continue
			}
			v.At = time.Now().UnixMilli()
			h := c.history[route]
			if len(h) > 0 && h[len(h)-1].At >= v.At {
				continue
			}
			if len(h) == q.MaxSamples {
				h = h[1:]
			}
			c.history[route] = append(h, v)
		}
		c.mu.Unlock()
	}
}
