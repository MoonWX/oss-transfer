package task

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"regexp"
	"time"

	"github.com/MoonWX/oss-transfer/internal/objectevent"
	"github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/MoonWX/oss-transfer/internal/state"
)

// Credentials never belong to a parent, a template or the event ledger.
// Keep only a digest, scoped to one endpoint.
const callbackBucket = "master-task-callbacks"

var ErrCallback = errors.New("inactive or mismatched callback")
var ruleIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
var callbackIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)
var tokenPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{43}$`)

type CallbackInfo struct {
	ID            string    `json:"id"`
	ReceiverID    string    `json:"receiverId,omitempty"`
	ReceiverRoute string    `json:"receiverRoute,omitempty"`
	Provider      string    `json:"provider,omitempty"`
	RuleID        string    `json:"ruleId,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
	ConfirmedAt   time.Time `json:"confirmedAt,omitzero"`
	LastReceived  time.Time `json:"lastReceived,omitzero"`
	Accepted      int64     `json:"accepted"`
	Ignored       int64     `json:"ignored"`
}

// Pre-existing addresses were all signed JD Cloud notifications.
func (b *CallbackInfo) SourceProvider() string {
	if b == nil || b.Provider == "" {
		return objectevent.JDCloud
	}
	return b.Provider
}

// CallbackTarget identifies one delivery, including the rule extracted from
// a signed message. Public handlers must always supply a credential.
type CallbackTarget struct {
	TaskID   int64
	DraftID  string
	Provider string
	Token    string `json:"-"`
	RuleID   string
}

func callbackKey(id int64, provider string) string { return key(id) + "/" + provider }
func callbackID(token string) string               { return callbackDigest(callbackDigest(token))[:32] }
func callbackDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func newCallback(provider, rule, token string, now time.Time) (*CallbackInfo, error) {
	if objectevent.Auth(provider) == "" || !tokenPattern.MatchString(token) {
		return nil, ErrInvalidEvent
	}
	id := callbackID(token)
	if provider == objectevent.JDCloud {
		if !ruleIDPattern.MatchString(rule) {
			return nil, ErrInvalidEvent
		}
	} else if rule != "" {
		return nil, ErrInvalidEvent
	}
	return &CallbackInfo{ID: id, Provider: provider, RuleID: rule, CreatedAt: now}, nil
}

func callbackAllowed(p Parent) bool {
	return p.Spec.Sync != nil && p.Sync != nil && !p.Deleted && !p.Purged && p.Cleanup == nil
}

func (r *Repository) ReplaceCallback(id int64, expected, rule, token string) (*CallbackInfo, error) {
	return r.ReplaceProviderCallback(id, expected, objectevent.JDCloud, rule, token)
}

// Compare the identifier seen by the operator. Rotation may not switch
// providers or accidentally invalidate another administrator's new address.
func (r *Repository) ReplaceProviderCallback(id int64, expected, provider, rule, token string) (*CallbackInfo, error) {
	if token == "" && (expected == "" || rule != "") || objectevent.Auth(provider) == "" {
		return nil, ErrInvalidEvent
	}
	var result *CallbackInfo
	err := r.store.Update(func(tx *state.Tx) error {
		p, err := get(tx, id)
		if err != nil {
			return err
		}
		if !callbackAllowed(p) || p.external() && p.Spec.Sync.Queue.Mode == queueconfig.Direct {
			return ErrState
		}
		current := p.Sync.Callback
		var receiverID string
		if p.external() && p.Spec.Sync.Queue.Mode == queueconfig.Receiver {
			receiverID = p.Spec.Sync.Queue.ReceiverID
			g, e := queueconfig.FindReceiver(tx, receiverID)
			if e != nil || g.Provider != provider || current != nil && token != "" && rule != current.RuleID {
				return ErrState
			}
		}
		if current == nil && expected != "" || current != nil && (current.ID != expected || current.SourceProvider() != provider) {
			return ErrConflict
		}
		if current != nil {
			if err := clearCallback(tx, &p); err != nil {
				return err
			}
		}
		if token != "" {
			result, err = newCallback(provider, rule, token, r.now().UTC())
			if err != nil {
				return err
			}
			if receiverID != "" {
				result.ReceiverID, result.ReceiverRoute = receiverID, p.Sync.QueueID
				if err := tx.Put(callbackRoutes, result.ID, p.ID); err != nil {
					return err
				}
			}
			if err := tx.Put(callbackBucket, callbackKey(id, provider), callbackDigest(token)); err != nil {
				return err
			}
			p.Sync.Callback = result
		}
		return r.save(tx, p)
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func clearCallback(tx *state.Tx, p *Parent) error {
	if p.Sync == nil || p.Sync.Callback == nil {
		return nil
	}
	info := p.Sync.Callback
	if err := tx.Delete(callbackRoutes, info.ID); err != nil {
		return err
	}
	p.Sync.Callback = nil
	return tx.Delete(callbackBucket, callbackKey(p.ID, info.SourceProvider()))
}

func (t CallbackTarget) valid() bool {
	return tokenPattern.MatchString(t.Token) && objectevent.Auth(t.Provider) != "" &&
		(t.TaskID > 0 && t.DraftID == "" || t.TaskID == 0 && callbackIDPattern.MatchString(t.DraftID))
}

// Resolve again in the transaction that acknowledges a challenge or queues
// a change. A create may have claimed a draft since the request began.
func (t CallbackTarget) resolve(tx *state.Tx, now time.Time) (Parent, *draftRecord, error) {
	if !t.valid() {
		return Parent{}, nil, ErrCallback
	}
	id := t.TaskID
	if t.DraftID != "" {
		found, err := tx.Get(callbackRoutes, t.DraftID, &id)
		if err != nil {
			return Parent{}, nil, err
		}
		if !found {
			d, err := loadDraft(tx, t.DraftID, now)
			if err != nil {
				return Parent{}, nil, err
			}
			if !t.matches(&d.Callback, d.Hash) {
				return Parent{}, nil, ErrCallback
			}
			return Parent{}, d, nil
		}
	}
	p, err := get(tx, id)
	if err != nil {
		return Parent{}, nil, err
	}
	if !callbackAllowed(p) || p.Sync.Callback == nil {
		return Parent{}, nil, ErrCallback
	}
	var hash string
	found, err := tx.Get(callbackBucket, callbackKey(id, t.Provider), &hash)
	if err != nil {
		return Parent{}, nil, err
	}
	if !found || !t.matches(p.Sync.Callback, hash) {
		return Parent{}, nil, ErrCallback
	}
	return p, nil, nil
}

func (t CallbackTarget) matches(info *CallbackInfo, hash string) bool {
	return info.ReceiverID == "" && subtle.ConstantTimeCompare([]byte(hash), []byte(callbackDigest(t.Token))) == 1 &&
		info.SourceProvider() == t.Provider && (t.DraftID == "" || t.DraftID == info.ID) && (t.RuleID == "" || t.RuleID == info.RuleID)
}

// Check the credential before accepting a potentially large request body.
func (r *Repository) VerifyCallback(target CallbackTarget) error {
	return r.store.View(func(tx *state.Tx) error {
		_, _, err := target.resolve(tx, r.now().UTC())
		return err
	})
}

func (r *Repository) ConfirmCallback(id int64, token string) error {
	return r.ConfirmSourceCallback(CallbackTarget{TaskID: id, Provider: objectevent.JDCloud, Token: token})
}

func (r *Repository) ConfirmSourceCallback(target CallbackTarget) error {
	return r.store.Update(func(tx *state.Tx) error {
		now := r.now().UTC()
		p, d, err := target.resolve(tx, now)
		if err != nil {
			return err
		}
		if d != nil {
			if !d.Callback.ConfirmedAt.IsZero() {
				return nil
			}
			d.Callback.ConfirmedAt = now
			return tx.Put(callbackDrafts, d.Callback.ID, d)
		}
		if !p.Sync.Callback.ConfirmedAt.IsZero() {
			return nil
		}
		p.Sync.Callback.ConfirmedAt = now
		return r.save(tx, p)
	})
}

func (r *Repository) EnqueueCallback(id int64, token, rule string, events []Notification) (EventReceipt, error) {
	receipt, _, err := r.EnqueueSourceCallback(CallbackTarget{TaskID: id, Token: token, RuleID: rule, Provider: objectevent.JDCloud}, events)
	return receipt, err
}

// A zero returned task ID means the event was buffered for an unclaimed
// draft. There is no task or Agent to signal yet.
func (r *Repository) EnqueueSourceCallback(target CallbackTarget, events []Notification) (EventReceipt, int64, error) {
	if !target.valid() || target.Provider == objectevent.JDCloud && target.RuleID == "" {
		return EventReceipt{}, 0, ErrCallback
	}
	return r.enqueueChanges(0, &target, events, "", "")
}
