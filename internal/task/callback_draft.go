package task

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/MoonWX/oss-transfer/internal/changes"
	"github.com/MoonWX/oss-transfer/internal/objectevent"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/MoonWX/oss-transfer/internal/state"
)

const (
	callbackDrafts = "master-callback-drafts"
	callbackKeys   = "master-callback-keys"
	callbackRoutes = "master-callback-routes"
	draftLifetime  = 24 * time.Hour
	maxDrafts      = 64
	maxDraftKeys   = 1024
)

var ErrCallbackDraft = errors.New("Callback expired or source changed. Generate a new callback address.")

// The user can continue editing filters, mapping, destination and Agents.
// Switching the source or range requires a new address.
type CallbackSource struct {
	Alias     string `json:"sourceS3Alias"`
	Bucket    string `json:"sourceBucket"`
	Prefix    string `json:"prefix,omitempty"`
	ObjectKey string `json:"objectKey,omitempty"`
}

type CallbackDraft struct {
	CallbackSource
	// A status lookup can recover a successful submission whose HTTP reply
	// was lost. Never return a verifier or make a consumed address reusable.
	TaskID    int64        `json:"taskId,omitempty"`
	Callback  CallbackInfo `json:"callback"`
	ExpiresAt time.Time    `json:"expiresAt"`
	Pending   int          `json:"pending"`
}

// Only this private record contains a verifier. Never return it in an API.
type draftRecord struct {
	CallbackDraft
	Hash     string `json:"hash"`
	Replaces string `json:"replaces,omitempty"`
}

type draftChange struct {
	Key     string    `json:"key"`
	Count   int64     `json:"count"`
	Carried int64     `json:"carried,omitempty"` // Received before the current credential was issued.
	Last    time.Time `json:"last"`
}

func (r *Repository) PrepareCallback(source CallbackSource, provider, rule, token string) (CallbackDraft, error) {
	return r.PrepareReceiverCallback(source, provider, rule, token, "")
}

func (r *Repository) PrepareReceiverCallback(source CallbackSource, provider, rule, token, receiverID string) (CallbackDraft, error) {
	if !changes.ValidKey(source.Alias) || !changes.ValidKey(source.Bucket) ||
		source.Prefix != "" && (!changes.ValidKey(source.Prefix) || source.ObjectKey != "") ||
		source.ObjectKey != "" && !changes.ValidKey(source.ObjectKey) {
		return CallbackDraft{}, ErrInvalidEvent
	}
	if provider == objectevent.JDCloud && rule == "" {
		rule = "oss-transfer-" + callbackID(token)[:12]
	}
	var d CallbackDraft
	err := r.store.Update(func(tx *state.Tx) error {
		now := r.now().UTC()
		info, err := newCallback(provider, rule, token, now)
		if err != nil {
			return err
		}
		var exclusive bool
		if receiverID != "" {
			g, e := q.FindReceiver(tx, receiverID)
			if e != nil || !g.Matches(source.Alias, source.Bucket, provider, source.Prefix, source.ObjectKey) {
				return ErrInvalidEvent
			}
			info.ReceiverID, info.ReceiverRoute = receiverID, info.ID
			reservation, err := q.Check(tx, q.Route{ID: info.ReceiverRoute, Binding: g.Queue, Bucket: source.Bucket})
			if err != nil {
				return err
			}
			// Without a generated, independent consumer group a second
			// draft would race the first for the same prefetched events.
			exclusive = g.Queue.Group != "" || reservation.Binding.Group == ""
		}
		if err := state.RequireSchema(tx, "master", state.SchemaTaskOptions); err != nil {
			return err
		}
		// Limit abandoned addresses across all browser sessions. Expiry is also
		// checked on every inbound request, independent of this garbage collection.
		var expired []string
		active := 0
		if err := tx.Scan(callbackDrafts, "", "", maxDrafts, func(id string, raw json.RawMessage) error {
			var saved CallbackDraft
			if err := json.Unmarshal(raw, &saved); err != nil {
				return err
			}
			if !saved.ExpiresAt.After(now) {
				expired = append(expired, id)
			} else if exclusive && saved.Callback.ReceiverID == receiverID {
				return q.ErrInUse
			} else {
				active++
			}
			if id == info.ID {
				return ErrConflict
			}
			return nil
		}); err != nil {
			return err
		}
		if active >= maxDrafts {
			return ErrEventCapacity
		}
		for _, id := range expired {
			if err := removeDraft(tx, id); err != nil {
				return err
			}
		}
		var bound int64
		if found, err := tx.Get(callbackRoutes, info.ID, &bound); err != nil {
			return err
		} else if found {
			return ErrConflict
		}
		d = CallbackDraft{CallbackSource: source, Callback: *info, ExpiresAt: now.Add(draftLifetime)}
		return tx.Put(callbackDrafts, info.ID, draftRecord{CallbackDraft: d, Hash: callbackDigest(token)})
	})
	if err != nil {
		return CallbackDraft{}, err
	}
	return d, nil
}

func loadDraft(tx *state.Tx, id string, now time.Time) (*draftRecord, error) {
	if !callbackIDPattern.MatchString(id) {
		return nil, ErrCallback
	}
	var d draftRecord
	found, err := tx.Get(callbackDrafts, id, &d)
	if err != nil {
		return nil, err
	}
	if !found || d.Callback.ID != id || !d.ExpiresAt.After(now) {
		return nil, ErrCallback
	}
	return &d, nil
}

func (r *Repository) CallbackDraft(id string) (CallbackDraft, error) {
	if !callbackIDPattern.MatchString(id) {
		return CallbackDraft{}, ErrCallback
	}
	var draft CallbackDraft
	err := r.store.View(func(tx *state.Tx) error {
		var owner int64
		found, err := tx.Get(callbackRoutes, id, &owner)
		if err != nil {
			return err
		}
		if found {
			p, err := get(tx, owner)
			if err != nil {
				return err
			}
			if !callbackAllowed(p) || p.Sync.Callback == nil || p.Sync.Callback.ID != id {
				return ErrCallback
			}
			draft = CallbackDraft{TaskID: p.ID, Callback: *p.Sync.Callback, Pending: p.Sync.Pending, CallbackSource: CallbackSource{Alias: p.Spec.Source.Ref, Bucket: p.Spec.Source.Bucket, Prefix: p.Spec.Prefix, ObjectKey: p.Spec.ObjectKey}}
			return nil
		}
		d, err := loadDraft(tx, id, r.now().UTC())
		if err != nil {
			return err
		}
		draft = d.CallbackDraft
		return nil
	})
	return draft, err
}

func (d *draftRecord) heldChanges(tx *state.Tx) ([]draftChange, error) {
	if d.Pending < 0 || d.Pending > maxDraftKeys {
		return nil, ErrConflict
	}
	prefix := d.Callback.ID + "/"
	held := make([]draftChange, 0, d.Pending)
	err := tx.Scan(callbackKeys, prefix, "", maxDraftKeys+1, func(k string, raw json.RawMessage) error {
		var c draftChange
		if err := json.Unmarshal(raw, &c); err != nil {
			return err
		}
		if k != prefix+changeSuffix(c.Key) || c.Count <= 0 || c.Carried < 0 || c.Carried > c.Count {
			return ErrConflict
		}
		held = append(held, c)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(held) != d.Pending {
		return nil, ErrConflict
	}
	return held, nil
}

// RotateCallbackDraft only exchanges a live, unclaimed draft. Delivery and
// claim re-resolve the route under the same writer lock. Each acknowledged
// event therefore moves with the draft or has already gone to the task.
func (r *Repository) RotateCallbackDraft(id, token string) (CallbackDraft, error) {
	var result CallbackDraft
	err := r.store.Update(func(tx *state.Tx) error {
		now := r.now().UTC()
		d, err := loadDraft(tx, id, now)
		if err != nil {
			return err
		}
		info, err := newCallback(d.Callback.SourceProvider(), d.Callback.RuleID, token, now)
		if err != nil {
			return err
		}
		info.ReceiverID, info.ReceiverRoute = d.Callback.ReceiverID, d.Callback.ReceiverRoute
		for _, bucket := range []string{callbackDrafts, callbackRoutes} {
			var existing json.RawMessage
			if found, err := tx.Get(bucket, info.ID, &existing); err != nil {
				return err
			} else if found {
				return ErrConflict
			}
		}
		held, err := d.heldChanges(tx)
		if err != nil {
			return err
		}
		for _, c := range held {
			c.Carried = c.Count
			suffix := "/" + changeSuffix(c.Key)
			if err := tx.Put(callbackKeys, info.ID+suffix, c); err != nil {
				return err
			}
			if err := tx.Delete(callbackKeys, id+suffix); err != nil {
				return err
			}
		}
		if err := tx.Delete(callbackDrafts, id); err != nil {
			return err
		}
		d.Callback = *info
		d.Hash, d.Replaces = callbackDigest(token), id
		d.ExpiresAt = now.Add(draftLifetime)
		result = d.CallbackDraft
		return tx.Put(callbackDrafts, info.ID, d)
	})
	if err != nil {
		return CallbackDraft{}, err
	}
	return result, nil
}

// CallbackReplacement is an admin-only recovery lookup after a lost rotation
// response. It returns metadata, never a secret. It is deliberately separate
// from route resolution, deletion and task creation, which require the new ID.
func (r *Repository) CallbackReplacement(id string) (CallbackDraft, error) {
	if !callbackIDPattern.MatchString(id) {
		return CallbackDraft{}, ErrCallback
	}
	var result CallbackDraft
	err := r.store.View(func(tx *state.Tx) error {
		now := r.now().UTC()
		return tx.Scan(callbackDrafts, "", "", maxDrafts, func(k string, raw json.RawMessage) error {
			var d draftRecord
			if err := json.Unmarshal(raw, &d); err != nil {
				return err
			}
			if d.Replaces == id && d.ExpiresAt.After(now) && d.Callback.ID == k {
				result = d.CallbackDraft
			}
			return nil
		})
	})
	if err == nil && result.Callback.ID == "" {
		err = ErrCallback
	}
	return result, err
}

// DELETE of a consumed draft must never revoke the live task's callback.
func (r *Repository) DiscardCallbackDraft(id string) error {
	if !callbackIDPattern.MatchString(id) {
		return ErrCallback
	}
	return r.store.Update(func(tx *state.Tx) error {
		return removeDraft(tx, id)
	})
}

func removeDraft(tx *state.Tx, id string) error {
	var keys []string
	if err := tx.ScanKeys(callbackKeys, id+"/", "", maxDraftKeys, func(k string, _ int64) error {
		keys = append(keys, k)
		return nil
	}); err != nil {
		return err
	}
	for _, k := range keys {
		if err := tx.Delete(callbackKeys, k); err != nil {
			return err
		}
	}
	return tx.Delete(callbackDrafts, id)
}

// A draft has no task, execution nodes or destination. Acknowledge a write
// only after the key has been saved. Repeated writes consume one queue slot.
func (d *draftRecord) buffer(tx *state.Tx, events []Notification, now time.Time) (EventReceipt, error) {
	var result EventReceipt
	scope := changes.Scope{Prefix: d.Prefix, ObjectKey: d.ObjectKey}
	for _, event := range events {
		accepted, err := acceptEvent(event, d.Bucket, scope, nil)
		if err != nil {
			return EventReceipt{}, err
		}
		if !accepted {
			result.Ignored++
			continue
		}
		k := d.Callback.ID + "/" + changeSuffix(event.Key)
		var c draftChange
		found, err := tx.Get(callbackKeys, k, &c)
		if err != nil {
			return EventReceipt{}, err
		}
		if found {
			if c.Key != event.Key {
				return EventReceipt{}, ErrConflict
			}
			result.Coalesced++
		} else {
			if d.Pending >= maxDraftKeys {
				return EventReceipt{}, ErrEventCapacity
			}
			c.Key = event.Key
			d.Pending++
		}
		c.Count++
		c.Last = now
		if err := tx.Put(callbackKeys, k, c); err != nil {
			return EventReceipt{}, err
		}
		result.Accepted++
	}
	result.Pending = d.Pending
	d.Callback.record(result, now)
	return result, tx.Put(callbackDrafts, d.Callback.ID, d)
}

func (d *draftRecord) matchesSource(s Spec) bool {
	return s.Sync != nil && s.Source.Kind == "S3" && d.Alias == s.Source.Ref && d.Bucket == s.Source.Bucket &&
		d.Prefix == s.Prefix && d.ObjectKey == s.ObjectKey
}

func (r *Repository) CheckCallbackDraft(id string, s Spec) error {
	return r.store.View(func(tx *state.Tx) error {
		_, err := draftForSpec(tx, id, s, r.now().UTC())
		return err
	})
}

func draftForSpec(tx *state.Tx, id string, s Spec, now time.Time) (*draftRecord, error) {
	d, err := loadDraft(tx, id, now)
	if errors.Is(err, ErrCallback) {
		return nil, ErrCallbackDraft
	}
	if err != nil {
		return nil, err
	}
	if !d.matchesSource(s) {
		return nil, ErrCallbackDraft
	}
	var receiverID string
	if s.Sync.Queue != nil {
		receiverID = s.Sync.Queue.ReceiverID
	}
	if d.Callback.ReceiverID != receiverID {
		return nil, ErrCallbackDraft
	}
	if receiverID != "" {
		g, err := q.FindReceiver(tx, receiverID)
		if err != nil || g.Queue != *s.Sync.Queue || !g.Matches(d.Alias, d.Bucket, d.Callback.SourceProvider(), d.Prefix, d.ObjectKey) {
			return nil, ErrCallbackDraft
		}
	}
	return d, nil
}

// Run inside CreateConfigured, after idempotent replay detection. The draft,
// pending keys and task switch ownership in one commit. A concurrent delivery
// either lands here or resolves to the new task, never between the two.
func claimCallback(tx *state.Tx, id string, p *Parent, now time.Time) error {
	d, err := draftForSpec(tx, id, p.Spec, now)
	if err != nil {
		return err
	}
	scope := p.Spec.ChangeScope()
	matcher, err := objectfilter.Compile(scope.Filters)
	if err != nil {
		return err
	}
	held, err := d.heldChanges(tx)
	if err != nil {
		return err
	}
	for _, c := range held {
		if !scope.Includes(matcher, c.Key) {
			// Counters describe this address only. Transferred keys still
			// belong to the task, but cannot verify a new connection.
			d.Callback.Accepted -= c.Count - c.Carried
			d.Callback.Ignored += c.Count - c.Carried
			continue
		}
		p.Sync.Received += c.Count
		if c.Last.After(p.Sync.LastReceived) {
			p.Sync.LastReceived = c.Last
		}
		e := queuedChange{Key: c.Key, Due: now.UnixMilli(), Revision: p.Sync.Received}
		if err := storeChange(tx, p.ID, e, nil); err != nil {
			return err
		}
		p.Sync.Pending++
	}
	p.Sync.Callback = &d.Callback
	if err := tx.Put(callbackBucket, callbackKey(p.ID, d.Callback.SourceProvider()), d.Hash); err != nil {
		return err
	}
	if err := tx.Put(callbackRoutes, id, p.ID); err != nil {
		return err
	}
	return removeDraft(tx, id)
}
