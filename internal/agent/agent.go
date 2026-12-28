// Package agent runs the independent execution process and its outbound connection.
package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/MoonWX/oss-transfer/internal/agentstate"
	"github.com/MoonWX/oss-transfer/internal/agenttransport"
	"github.com/MoonWX/oss-transfer/internal/cluster"
	"github.com/MoonWX/oss-transfer/internal/state"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

type Identity struct {
	InstanceID    string `json:"instanceId"`
	MasterURL     string `json:"masterUrl"`
	Credential    string `json:"credential"`
	EnrollmentID  string `json:"enrollmentId,omitempty"`
	PendingToken  string `json:"pendingToken,omitempty"`
	UsedTokenHash string `json:"usedTokenHash,omitempty"`
	Address       string `json:"address"`
	Label         string `json:"label"`
}
type Options struct {
	MasterURL     string
	JoinToken     string
	Address       string
	Label         string
	HTTPTransport http.RoundTripper
	Executor      agenttransport.Executor
	// OnReady is called after an authenticated Master poll succeeds.
	OnReady func() error
	// OnWaitingForMaster reports a transient first poll failure separately
	// from authenticated readiness. The runner keeps reconnecting.
	OnWaitingForMaster func() error
	// OnCLIAuth publishes a dedicated cluster administration grant to private
	// local storage. Its failures never stop Agent execution or readiness.
	OnCLIAuth func(token string) error
	// Logf writes a service log line when the connection to the Master is
	// established, lost or restored. Nil discards them.
	Logf func(format string, args ...any)
}
type Agent struct {
	store    *state.Store
	identity Identity
	options  Options
	bootID   string
}

const previousIdentityKey = "before-enrollment"

func tokenHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func New(store *state.Store, options Options) (*Agent, error) {
	if err := store.ClaimRole("agent"); err != nil {
		return nil, err
	}
	var identity Identity
	err := store.Update(func(tx *state.Tx) error {
		found, err := tx.Get("agent-identity", "self", &identity)
		if err != nil {
			return err
		}
		if !found {
			if options.MasterURL == "" || options.JoinToken == "" {
				return errors.New("a new Agent requires --join-url with an invitation from Nodes > Add node")
			}
			identity.InstanceID, err = cluster.Token()
			if err != nil {
				return err
			}
			identity.MasterURL = strings.TrimRight(options.MasterURL, "/")
		} else if options.MasterURL != "" && strings.TrimRight(options.MasterURL, "/") != identity.MasterURL {
			return errors.New("Agent is enrolled with another Master. Use install.sh with the new invitation to switch safely. Keep the existing Agent data.")
		}
		u, err := url.Parse(identity.MasterURL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return errors.New("Master URL must be an HTTP or HTTPS origin")
		}
		if identity.PendingToken != "" && options.JoinToken != "" && options.JoinToken != identity.PendingToken {
			return errors.New("Agent enrollment is awaiting confirmation; retry enrollment without a new invitation before replacing it")
		}
		if options.JoinToken != "" && tokenHash(options.JoinToken) != identity.UsedTokenHash && options.JoinToken != identity.PendingToken {
			if identity.EnrollmentID != "" {
				if err := tx.Put("agent-identity", previousIdentityKey, identity); err != nil {
					return err
				}
			}
			identity.PendingToken = options.JoinToken
			identity.Credential, err = cluster.Token()
			if err != nil {
				return err
			}
			identity.EnrollmentID = ""
			identity.Address = options.Address
			identity.Label = options.Label
			if identity.Label == "" {
				identity.Label, _ = os.Hostname()
			}
		}
		if identity.Credential == "" && identity.EnrollmentID == "" && identity.PendingToken == "" {
			// What a rejected first invitation leaves behind (rejectEnrollment).
			return errors.New("Agent has not joined the Master: its last invitation was rejected; start it with a new join link (--join-url) from Nodes > Add node")
		}
		if identity.Credential == "" || (identity.EnrollmentID == "" && identity.PendingToken == "") {
			return errors.New("Agent identity is incomplete; refusing to generate a replacement identity")
		}
		return tx.Put("agent-identity", "self", identity)
	})
	if err != nil {
		return nil, err
	}
	bootID, err := cluster.Token()
	if err != nil {
		return nil, err
	}
	return &Agent{store: store, identity: identity, options: options, bootID: bootID}, nil
}

// Enroll keeps the identity and secret durable before the first request. A lost
// join response is retried with exactly the same identity after restart.
func (a *Agent) Enroll(ctx context.Context) error {
	token := a.identity.PendingToken
	if a.identity.EnrollmentID != "" && a.options.JoinToken == "" {
		return nil
	}
	if a.identity.EnrollmentID != "" {
		// Explicitly repeating an invitation must revalidate it. A revoked
		// enrollment must not report success just because it is still on disk.
		token = a.options.JoinToken
	}
	data, err := json.Marshal(cluster.JoinRequest{Token: token, InstanceID: a.identity.InstanceID, Credential: a.identity.Credential, Address: a.identity.Address, Label: a.identity.Label})
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, "POST", a.identity.MasterURL+"/api/agents/join", bytes.NewReader(data))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	client := http.Client{Transport: a.options.HTTPTransport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("enroll Agent: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		// The Master's reason tells an invalid, expired or used invitation
		// (403) from a node or address that is already registered (409);
		// installers and operators act on it.
		status := fmt.Sprintf("HTTP %d", response.StatusCode)
		if reason := rejectionMessage(response.Body); reason != "" {
			status += ": " + reason
		}
		// Only definitive Join rejections release a pending identity. A lost
		// response or unavailable Master may have committed it already, so its
		// credential must remain durable for an idempotent retry.
		if a.identity.PendingToken != "" && (response.StatusCode == http.StatusForbidden || response.StatusCode == http.StatusConflict) {
			if err := a.rejectEnrollment(); err != nil {
				return fmt.Errorf("enroll Agent: %s; restore previous identity: %w", status, err)
			}
		}
		return fmt.Errorf("enroll Agent: %s", status)
	}
	var result struct {
		Success bool           `json:"success"`
		Data    cluster.Member `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 32*1024)).Decode(&result); err != nil {
		return fmt.Errorf("invalid enrollment response: %w", err)
	}
	if !result.Success || result.Data.ID != a.identity.InstanceID || result.Data.EnrollmentID == "" {
		return errors.New("Master returned an inconsistent enrollment")
	}
	next := a.identity
	next.EnrollmentID = result.Data.EnrollmentID
	next.Address = result.Data.Address
	next.Label = result.Data.Label
	next.UsedTokenHash = tokenHash(token)
	next.PendingToken = ""
	if err := a.store.Update(func(tx *state.Tx) error {
		if err := tx.Put("agent-identity", "self", next); err != nil {
			return err
		}
		return tx.Delete("agent-identity", previousIdentityKey)
	}); err != nil {
		return err
	}
	a.identity = next
	return nil
}

// rejectionMessage reads the Master's explanation from an error response, for
// example "Invalid or expired Agent invitation". A response that is not the
// Master's JSON (a proxy page, for instance) yields nothing; the text is kept
// to one short printable line because it is written to terminals and logs.
func rejectionMessage(body io.Reader) string {
	var reply struct {
		Message string `json:"message"`
	}
	if json.NewDecoder(io.LimitReader(body, 4096)).Decode(&reply) != nil {
		return ""
	}
	message := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, strings.TrimSpace(reply.Message))
	if runes := []rune(message); len(runes) > 200 {
		message = string(runes[:200]) + "…"
	}
	return message
}

func (a *Agent) rejectEnrollment() error {
	var next Identity
	err := a.store.Update(func(tx *state.Tx) error {
		var current Identity
		found, err := tx.Get("agent-identity", "self", &current)
		if err != nil {
			return err
		}
		if !found || current != a.identity {
			return errors.New("Agent identity changed during enrollment")
		}
		found, err = tx.Get("agent-identity", previousIdentityKey, &next)
		if err != nil {
			return err
		}
		if !found {
			// A rejected first invitation has no enrolled identity to restore.
			// Retain the instance ID, but require another invitation to proceed.
			next = Identity{InstanceID: current.InstanceID, MasterURL: current.MasterURL, Address: current.Address, Label: current.Label}
		} else if next.InstanceID != current.InstanceID || next.MasterURL != current.MasterURL || next.EnrollmentID == "" || next.Credential == "" || next.PendingToken != "" {
			return errors.New("previous Agent identity is inconsistent")
		}
		if err := tx.Put("agent-identity", "self", next); err != nil {
			return err
		}
		return tx.Delete("agent-identity", previousIdentityKey)
	})
	if err == nil {
		a.identity = next
	}
	return err
}

// MasterURL exposes the non-secret cluster origin for local CLI discovery.
func (a *Agent) MasterURL() string { return a.identity.MasterURL }

func (a *Agent) Session() agenttransport.Session {
	return agenttransport.Session{NodeID: a.identity.InstanceID, EnrollmentID: a.identity.EnrollmentID}
}
func (a *Agent) Run(ctx context.Context) error {
	if err := a.Enroll(ctx); err != nil {
		return err
	}
	transport, err := agenttransport.NewHTTPTransport(a.identity.MasterURL, a.identity.Credential, a.options.HTTPTransport, 0)
	if err != nil {
		return err
	}
	journal, err := agentstate.NewJournal(a.store, agentstate.Options{})
	if err != nil {
		return err
	}
	executor := runtimeExecutor{agent: a}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if a.options.OnCLIAuth != nil {
		done := make(chan struct{})
		go func() {
			defer close(done)
			a.publishCLIAuth(ctx)
		}()
		defer func() { cancel(); <-done }()
	}
	readyFailures := make(chan error, 1)
	connected := &readyTransport{
		Transport: transport, ready: a.options.OnReady, waiting: a.options.OnWaitingForMaster,
		failed: func(err error) { readyFailures <- err; cancel() },
		logf:   a.options.Logf, master: a.identity.MasterURL, now: time.Now,
	}
	err = agenttransport.NewRunner(connected, executor, journal, agenttransport.RunnerOptions{}).Run(ctx)
	select {
	case failed := <-readyFailures:
		return failed
	default:
		return err
	}
}

type runtimeExecutor struct{ agent *Agent }

func (e runtimeExecutor) ReplaySafe(operation string) bool {
	if delegate, ok := e.agent.options.Executor.(agenttransport.ReplaySafeExecutor); ok {
		return delegate.ReplaySafe(operation)
	}
	return false
}
func (e runtimeExecutor) Execute(ctx context.Context, command agenttransport.Command) (agenttransport.Response, error) {
	a := e.agent
	if command.Session != a.Session() {
		return agenttransport.Response{}, agenttransport.ErrSession
	}
	if command.Operation == "capabilities" {
		hostname, err := os.Hostname()
		if err != nil {
			return agenttransport.Response{}, err
		}
		capabilities := map[string]any{"nodeId": a.identity.InstanceID, "bootId": a.bootID, "hostname": hostname, "os": runtime.GOOS, "arch": runtime.GOARCH, "protocolVersion": 1}
		if provider, ok := a.options.Executor.(interface{ LeaseCapabilities() map[string]any }); ok {
			for key, value := range provider.LeaseCapabilities() {
				capabilities[key] = value
			}
		}
		payload, err := json.Marshal(capabilities)
		return agenttransport.Response{Status: 200, Payload: payload}, err
	}
	if a.options.Executor != nil {
		return a.options.Executor.Execute(ctx, command)
	}
	return agenttransport.Response{Status: 501, Payload: json.RawMessage(`{"code":"unsupported_operation"}`)}, nil
}

// Readiness means the current credential was accepted, including an empty poll;
// the transport's first poll is not held. Merely opening the database or
// restoring an old enrollment is not proof.
type readyTransport struct {
	agenttransport.Transport
	once    sync.Once
	ready   func() error
	waiting func() error
	failed  func(error)
	// The connection state the service log last reported. Polls run one
	// at a time.
	logf      func(format string, args ...any)
	master    string
	now       func() time.Time
	reported  bool // a poll has been reported
	connected bool
	lostAt    time.Time
}

// logConnection reports when the Master connection is established, lost or
// restored: once per change, not once per poll.
func (t *readyTransport) logConnection(ctx context.Context, err error) {
	if t.logf == nil || ctx.Err() != nil {
		return
	}
	up := err == nil || errors.Is(err, agenttransport.ErrNoCommand)
	switch {
	case up && !t.reported:
		t.logf("Connected to the Master at %s", t.master)
	case up && !t.connected:
		t.logf("Connection to the Master at %s restored after %s", t.master, t.now().Sub(t.lostAt).Round(time.Second))
	case !up && (t.connected || !t.reported):
		t.lostAt = t.now()
		t.logf("Connection to the Master at %s lost, retrying: %s", t.master, transferstore.LogText(err.Error()))
	}
	t.reported, t.connected = true, up
}

func (t *readyTransport) Poll(ctx context.Context) (agenttransport.Command, error) {
	command, err := t.Transport.Poll(ctx)
	t.logConnection(ctx, err)
	// Polls are serialized. A later disconnect must never downgrade readiness,
	// nor should a second, different failure mask a rejected first poll.
	if waiting := t.waiting; waiting != nil {
		t.waiting = nil
		if ctx.Err() == nil && agenttransport.MasterUnavailable(err) {
			if publishErr := waiting(); publishErr != nil {
				t.failed(publishErr)
			}
		}
	}
	if err == nil || errors.Is(err, agenttransport.ErrNoCommand) {
		t.once.Do(func() {
			if t.ready != nil {
				if err := t.ready(); err != nil {
					t.failed(err)
				}
			}
		})
	}
	return command, err
}
