package queueconfig

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/MoonWX/oss-transfer/internal/objectevent"
	"github.com/MoonWX/oss-transfer/internal/state"
)

const receiverPrefix = "receiver/"
const MaxReplicas = 16
const MaxGrants = 128 // 64 drafts plus 64 live subscriptions
var ErrReceiver = errors.New("Check the receiver, source, queue and replica settings")
var ErrReceiverOffline = errors.New("No receiver replica is ready")

// A public URL is only displayed to an administrator. Master never follows
// this URL or takes a target or an Authorization header from a notification.
type ReceiverGroup struct {
	ID        string   `json:"id,omitempty"`
	Name      string   `json:"name"`
	PublicURL string   `json:"publicUrl"`
	Alias     string   `json:"sourceS3Alias"`
	Bucket    string   `json:"sourceBucket"`
	Prefix    string   `json:"prefix,omitempty"`
	Provider  string   `json:"provider"`
	Queue     Binding  `json:"queue"`
	Replicas  []string `json:"replicas"`
}

type receiverRecord struct {
	ReceiverGroup
	Hashes map[string][32]byte `json:"hashes"`
}

// Control URLs can only use a plaintext connection on an IP loopback.
func ValidOrigin(raw string) bool {
	u, ok := endpoint(raw, "https", "http", false)
	return ok && clean(raw, 512) && u.Path == "" && u.Opaque == "" && !u.ForceQuery && (strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://"))
}
func (g ReceiverGroup) Matches(alias, bucket, provider, prefix, key string) bool {
	if key != "" {
		prefix = key
	}
	return g.Alias == alias && g.Bucket == bucket && g.Provider == provider && strings.HasPrefix(prefix, g.Prefix)
}
func (g ReceiverGroup) validate() error {
	if !ValidID(g.ID) || g.Queue.Mode != Receiver || g.Queue.ReceiverID != g.ID || g.Queue.Validate() != nil ||
		g.Name == "" || !clean(g.Name, 100) || !ValidOrigin(g.PublicURL) || g.Alias == "" || !clean(g.Alias, 255) ||
		g.Bucket == "" || !clean(g.Bucket, 255) || !valid(g.Prefix, 1024) || objectevent.Auth(g.Provider) == "" ||
		len(g.Replicas) < 1 || len(g.Replicas) > MaxReplicas {
		return ErrReceiver
	}
	names := map[string]bool{}
	for _, name := range g.Replicas {
		k := strings.ToLower(name)
		if !partPattern.MatchString(name) || names[k] {
			return ErrReceiver
		}
		names[k] = true
	}
	return nil
}
func ValidReplicaName(name string) bool { return partPattern.MatchString(name) }

func receiverRecords(tx *state.Tx, fn func(receiverRecord) error) error {
	return tx.Scan(credentials, receiverPrefix, "", maxProfiles+1, func(name string, raw json.RawMessage) error {
		var g receiverRecord
		if json.Unmarshal(raw, &g) != nil || g.validate() != nil || name != receiverPrefix+g.ID {
			return ErrReceiver
		}
		return fn(g)
	})
}
func ReceiverGroups(db *state.Store) ([]ReceiverGroup, error) {
	out := []ReceiverGroup{}
	err := db.View(func(tx *state.Tx) error {
		return receiverRecords(tx, func(g receiverRecord) error {
			out = append(out, g.ReceiverGroup)
			return nil
		})
	})
	slices.SortFunc(out, func(a, b ReceiverGroup) int { return strings.Compare(a.Name, b.Name) })
	return out, err
}
func receiverByID(tx *state.Tx, id string) (receiverRecord, error) {
	var rec receiverRecord
	if !ValidID(id) {
		return rec, ErrMissing
	}
	ok, err := tx.Get(credentials, receiverPrefix+id, &rec)
	if err != nil {
		return receiverRecord{}, err
	}
	if !ok || rec.ID != id || rec.validate() != nil {
		return receiverRecord{}, ErrMissing
	}
	return rec, nil
}
func FindReceiver(tx *state.Tx, id string) (ReceiverGroup, error) {
	rec, err := receiverByID(tx, id)
	return rec.ReceiverGroup, err
}
func LookupReceiver(db *state.Store, id string) (g ReceiverGroup, err error) {
	err = db.View(func(tx *state.Tx) error { var e error; g, e = FindReceiver(tx, id); return e })
	return
}
func AuthenticateReplica(db *state.Store, id, name, token string) (group ReceiverGroup, err error) {
	if len(token) != 43 || !partPattern.MatchString(name) {
		return group, ErrReceiver
	}
	err = db.View(func(tx *state.Tx) error {
		rec, e := receiverByID(tx, id)
		if e != nil {
			return ErrReceiver
		}
		hash, found := rec.Hashes[name]
		got := sha256.Sum256([]byte(token))
		if !found || subtle.ConstantTimeCompare(hash[:], got[:]) != 1 {
			return ErrReceiver
		}
		group = rec.ReceiverGroup
		return nil
	})
	return
}

// Each replica gets a distinct control credential. Only the first response
// contains the values. Neither these nor callback secrets enter task specs.
func RegisterReceiver(db *state.Store, g ReceiverGroup) (ReceiverGroup, map[string]string, error) {
	if g.ID != "" || g.Queue.ReceiverID != "" || g.Queue.Mode != "" && g.Queue.Mode != Receiver {
		return ReceiverGroup{}, nil, ErrReceiver
	}
	id, err := ID()
	if err != nil {
		return ReceiverGroup{}, nil, err
	}
	g.ID, g.Queue.Mode, g.Queue.ReceiverID = id, Receiver, id
	g.PublicURL = strings.TrimSuffix(g.PublicURL, "/")
	if g.validate() != nil {
		return ReceiverGroup{}, nil, ErrReceiver
	}
	tokens := map[string]string{}
	rec := receiverRecord{ReceiverGroup: g, Hashes: map[string][32]byte{}}
	for _, name := range g.Replicas {
		var b [32]byte
		if _, err = rand.Read(b[:]); err != nil {
			return ReceiverGroup{}, nil, err
		}
		tokens[name] = base64.RawURLEncoding.EncodeToString(b[:])
		rec.Hashes[name] = sha256.Sum256([]byte(tokens[name]))
	}
	err = db.Update(func(tx *state.Tx) error {
		conn, e := Find(tx, g.Queue.ConnectionID)
		if e != nil {
			return e
		}
		resolved, e := g.Queue.Resolve(conn, id)
		if e != nil {
			return e
		}
		if e = checkReceiverRegistration(tx, g, conn, resolved); e != nil {
			return e
		}
		if err := state.RequireSchema(tx, "master", state.SchemaReceiver); err != nil {
			return err
		}
		return tx.Put(credentials, receiverPrefix+id, rec)
	})
	if err != nil {
		return ReceiverGroup{}, nil, err
	}
	return g, tokens, nil
}

// A receiver can publish before the task exists. Reserve its source and
// quarantine channel during registration, even without a live consumer.
func checkReceiverChannel(tx *state.Tx, c Connection, b Binding, other Binding) error {
	if b.ReceiverID != "" && b.ReceiverID == other.ReceiverID {
		return nil
	}
	old, e := Find(tx, other.ConnectionID)
	if e != nil {
		return e
	}
	if !c.sameBroker(old) {
		return nil
	}
	if other.Mode == Receiver {
		// Resolve automatic groups only for checking account-wide group name collisions.
		other, e = other.Resolve(old, other.ReceiverID)
		if e != nil {
			return e
		}
	}
	if conflict(c.Type, b, other) || b.Quarantine != "" && strings.EqualFold(b.Quarantine, other.Quarantine) ||
		(b.Mode == Receiver && other.Mode == Receiver && (b.Channel == other.Channel || c.Type == "jetstream" && b.Subject == other.Subject)) {
		return ErrInUse
	}
	return nil
}
func checkReceiverRegistration(tx *state.Tx, g ReceiverGroup, c Connection, b Binding) error {
	count := 0
	err := receiverRecords(tx, func(old receiverRecord) error {
		count++
		if old.ID == g.ID || strings.EqualFold(old.Name, g.Name) || strings.EqualFold(old.PublicURL, g.PublicURL) {
			return ErrName
		}
		return checkReceiverChannel(tx, c, b, old.Queue)
	})
	if err != nil {
		return err
	}
	if count >= maxProfiles {
		return ErrFull
	}
	return ownedRoutes(tx, func(r Route) error { return checkReceiverChannel(tx, c, b, r.Binding) })
}

func ReceiverRoutes(tx *state.Tx, id string, fn func(Route) error) error {
	return routes(tx, func(r Route) error {
		if r.Binding.ReceiverID == id && r.Binding.Mode == Receiver {
			return fn(r)
		}
		return nil
	})
}
func DeleteReceiver(tx *state.Tx, id string) error {
	if _, err := FindReceiver(tx, id); err != nil {
		return err
	}
	if err := ownedRoutes(tx, func(r Route) error {
		if r.Binding.ReceiverID == id {
			return ErrInUse
		}
		return nil
	}); err != nil {
		return err
	}
	return tx.Delete(credentials, receiverPrefix+id)
}
