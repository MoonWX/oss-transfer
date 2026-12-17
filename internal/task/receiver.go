package task

import (
	"encoding/json"
	"errors"
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/MoonWX/oss-transfer/internal/state"
)

func receiverDrafts(tx *state.Tx, id string, now time.Time, fn func(d draftRecord) error) error {
	return tx.Scan(callbackDrafts, "", "", maxDrafts, func(key string, raw json.RawMessage) error {
		var d draftRecord
		if err := json.Unmarshal(raw, &d); err != nil {
			return err
		}
		if d.Callback.ReceiverID != id || !d.ExpiresAt.After(now) {
			return nil
		}
		if d.Callback.ID != key {
			return ErrState
		}
		return fn(d)
	})
}

func (r *Repository) DeleteReceiver(id string) error {
	return r.store.Update(func(tx *state.Tx) error {
		if !q.ValidID(id) {
			return q.ErrMissing
		}
		if err := receiverDrafts(tx, id, r.now(), func(d draftRecord) error { return q.ErrInUse }); err != nil {
			return err
		}
		return q.DeleteReceiver(tx, id)
	})
}

func grantFor(info *CallbackInfo, hash, prefix, key string) q.Grant {
	return q.Grant{ID: info.ID, Route: info.ReceiverRoute, Hash: hash, Rule: info.RuleID, Prefix: prefix, ObjectKey: key, Confirmed: !info.ConfirmedAt.IsZero()}
}

// Resolve the draft set and live route index in the same snapshot. A claim
// can never drop a callback for a poll, nor can an old token authorize a
// different task. The stable route remains valid for already queued hints.
func (r *Repository) ReceiverGrants(id string) ([]q.Grant, error) {
	if !q.ValidID(id) {
		return nil, q.ErrMissing
	}
	grants := []q.Grant{}
	err := r.store.View(func(tx *state.Tx) error {
		if _, e := q.FindReceiver(tx, id); e != nil {
			return e
		}
		err := receiverDrafts(tx, id, r.now(), func(d draftRecord) error {
			a := grantFor(&d.Callback, d.Hash, d.Prefix, d.ObjectKey)
			a.Expires = d.ExpiresAt.UnixMilli()
			grants = append(grants, a)
			return nil
		})
		if err != nil {
			return err
		}
		return q.ReceiverRoutes(tx, id, func(route q.Route) error {
			p, e := get(tx, route.TaskID)
			if e != nil {
				return e
			}
			if !callbackAllowed(p) {
				return nil
			}
			if p.Sync.QueueID != route.ID || !p.external() || p.Spec.Sync.Queue.ReceiverID != id {
				return ErrState
			}
			if p.Sync.Callback == nil {
				grants = append(grants, q.Grant{Route: route.ID, Group: route.Binding.Group, Active: true, MonitorOnly: true})
				return nil
			}
			info := p.Sync.Callback
			if info.ReceiverID != id || info.ReceiverRoute != route.ID {
				return ErrState
			}
			var hash string
			ok, e := tx.Get(callbackBucket, callbackKey(p.ID, info.SourceProvider()), &hash)
			if e != nil {
				return e
			}
			if !ok {
				return ErrState
			}
			a := grantFor(info, hash, p.Spec.Prefix, p.Spec.ObjectKey)
			a.Group = route.Binding.Group
			a.Active = true
			grants = append(grants, a)
			return nil
		})
	})
	return grants, err
}

// Only evidence of provider confirmation travels back on the control plane.
// User events exclusively reach the task through the durable queue.
func (r *Repository) ConfirmReceiver(group, id string) error {
	if !q.ValidID(group) || !q.ValidID(id) {
		return ErrCallback
	}
	return r.store.Update(func(tx *state.Tx) error {
		now := r.now().UTC()
		d, err := loadDraft(tx, id, now)
		if err == nil {
			if d.Callback.ReceiverID != group {
				return ErrCallback
			}
			if !d.Callback.ConfirmedAt.IsZero() {
				return nil
			}
			d.Callback.ConfirmedAt = now
			return tx.Put(callbackDrafts, id, d)
		}
		if !errors.Is(err, ErrCallback) {
			return err
		}
		var owner int64
		ok, err := tx.Get(callbackRoutes, id, &owner)
		if err != nil {
			return err
		}
		if !ok {
			return ErrCallback
		}
		p, err := get(tx, owner)
		if err != nil {
			return err
		}
		if !callbackAllowed(p) || p.Sync.Callback == nil || p.Sync.Callback.ReceiverID != group || p.Sync.Callback.ID != id {
			return ErrCallback
		}
		if !p.Sync.Callback.ConfirmedAt.IsZero() {
			return nil
		}
		p.Sync.Callback.ConfirmedAt = now
		return r.save(tx, p)
	})
}
