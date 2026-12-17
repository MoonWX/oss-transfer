package queueconfig

import (
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/MoonWX/oss-transfer/internal/state"
)

// The credential bucket is sealed by state.Tx with a per-database key. The
// storage service only ever sends its "master" record to Agents. No queue
// credential is included in a storage snapshot or an unencrypted index.
const (
	credentials      = "storage-configuration"
	connPrefix       = "queue/"
	subscriptions    = "master-queue-subscriptions"
	maxProfiles      = 256
	maxSubscriptions = 64 // Each route owns a bounded independent SDK process.
)

func Find(tx *state.Tx, id string) (Connection, error) {
	var c Connection
	if !ValidID(id) {
		return c, ErrMissing
	}
	found, err := tx.Get(credentials, connPrefix+id, &c)
	if err != nil {
		return Connection{}, err
	}
	if !found || c.ID != id {
		return Connection{}, ErrMissing
	}
	return c, c.Validate()
}

func connections(tx *state.Tx, fn func(Connection) error) error {
	return tx.Scan(credentials, connPrefix, "", maxProfiles+1, func(name string, raw json.RawMessage) error {
		var c Connection
		if err := json.Unmarshal(raw, &c); err != nil {
			return err
		}
		if !ValidID(c.ID) || name != connPrefix+c.ID {
			return ErrConnection
		}
		return fn(c)
	})
}

func Profiles(db *state.Store) ([]Profile, error) {
	result := []Profile{}
	err := db.View(func(tx *state.Tx) error {
		return connections(tx, func(c Connection) error {
			result = append(result, c.Profile)
			return nil
		})
	})
	slices.SortFunc(result, func(a, b Profile) int { return strings.Compare(a.Name, b.Name) })
	return result, err
}

// An exact retry returns the same reference. A name cannot be rebound to a
// different connection by an overlapping dialog or a lost creation response.
func Save(db *state.Store, c Connection) (Profile, error) {
	if c.ID != "" {
		return Profile{}, ErrConnection
	}
	if err := c.Validate(); err != nil {
		return Profile{}, err
	}
	id, err := ID()
	if err != nil {
		return Profile{}, err
	}
	var saved Profile
	err = db.Update(func(tx *state.Tx) error {
		count := 0
		if err := connections(tx, func(previous Connection) error {
			count++
			if previous.ID == id {
				return ErrName
			}
			if strings.EqualFold(previous.Name, c.Name) {
				before := previous.Profile
				previous.ID = ""
				if previous != c {
					return ErrName
				}
				saved = before
			}
			return nil
		}); err != nil {
			return err
		}
		if saved.ID != "" {
			return nil
		}
		if count >= maxProfiles {
			return ErrFull
		}
		c.ID = id
		if err := tx.Put(credentials, connPrefix+c.ID, c); err != nil {
			return err
		}
		saved = c.Profile
		return nil
	})
	return saved, err
}

func routes(tx *state.Tx, fn func(Route) error) error {
	return tx.Scan(subscriptions, "", "", maxSubscriptions+1, func(key string, raw json.RawMessage) error {
		var r Route
		if err := json.Unmarshal(raw, &r); err != nil {
			return err
		}
		if !ValidID(r.ID) || r.TaskID < 1 || key != routeKey(r.TaskID) {
			return ErrBinding
		}
		return fn(r)
	})
}
func routeKey(task int64) string { return strconv.FormatInt(task, 10) }

func Routes(db *state.Store) ([]Route, error) {
	var out []Route
	err := db.View(func(tx *state.Tx) error {
		return routes(tx, func(r Route) error {
			out = append(out, r)
			return nil
		})
	})
	return out, err
}
func Lookup(db *state.Store, id string) (c Connection, err error) {
	err = db.View(func(tx *state.Tx) error { var e error; c, e = Find(tx, id); return e })
	return
}
func (c Connection) sameBroker(other Connection) bool {
	if c.Type != other.Type {
		return false
	}
	switch c.Type {
	case "kafka":
		for _, a := range c.BrokerList() {
			for _, b := range other.BrokerList() {
				if strings.EqualFold(a, b) {
					return true
				}
			}
		}
		return false
	case "servicebus":
		a, _, _ := c.ServiceBus()
		b, _, _ := other.ServiceBus()
		return a == b
	case "sqs":
		return true // Queue URL includes region and account.
	case "rocketmq":
		return strings.EqualFold(c.Address, other.Address) && c.Namespace == other.Namespace
	default:
		a, _ := url.Parse(c.Address)
		b, _ := url.Parse(other.Address)
		if a != nil && b != nil && a.Host != "" && b.Host != "" {
			return strings.EqualFold(a.Host, b.Host) && strings.TrimSuffix(a.Path, "/") == strings.TrimSuffix(b.Path, "/")
		}
		return c.Address == other.Address
	}
}
func conflict(kind string, a, b Binding) bool {
	x, y := a.Channel, b.Channel
	if kind == "jetstream" {
		if x == y && a.Group == b.Group {
			return true
		}
		x, y = a.Subject, b.Subject
	}
	// Quarantine topics must not feed another managed subscription.
	eq := func(u, v string) bool { return u != "" && (u == v || kind == "servicebus" && strings.EqualFold(u, v)) }
	if eq(a.Quarantine, y) || eq(b.Quarantine, x) {
		return true
	}
	// Group membership for these services spans topics. In particular a
	// consumer must never change another RocketMQ group's subscription.
	if (kind == "pubsub" || kind == "rocketmq" || kind == "kafka") && a.Group == b.Group {
		return true
	}
	if !eq(x, y) {
		return false
	}
	// Raw and scoped callback messages must not mix.
	if a.Mode != b.Mode {
		return true
	}
	return a.Group == b.Group
}

// Reservations for competing consumers are checked and recorded alongside
// the parent task. Two concurrent requests cannot both pass a stale preflight.
func Check(tx *state.Tx, r Route) (Route, error) {
	if r.Binding.Mode == Receiver {
		g, err := FindReceiver(tx, r.Binding.ReceiverID)
		if err != nil || g.Queue != r.Binding || g.Bucket != r.Bucket {
			return Route{}, ErrBinding
		}
	}
	c, err := Find(tx, r.Binding.ConnectionID)
	if err != nil {
		return Route{}, err
	}
	r.Binding, err = r.Binding.Resolve(c, r.ID)
	if err != nil {
		return Route{}, err
	}
	if err = receiverRecords(tx, func(g receiverRecord) error { return checkReceiverChannel(tx, c, r.Binding, g.Queue) }); err != nil {
		return Route{}, err
	}
	count := 0
	err = routes(tx, func(old Route) error {
		if old.TaskID == r.TaskID && r.TaskID > 0 {
			if old != r {
				return ErrInUse
			}
			return nil
		}
		count++
		if old.ID == r.ID {
			return ErrInUse
		}
		if conflict(c.Type, r.Binding, old.Binding) {
			other, err := Find(tx, old.Binding.ConnectionID)
			if err != nil {
				return err
			}
			if c.sameBroker(other) {
				return ErrInUse
			}
		}
		return nil
	})
	if err != nil {
		return Route{}, err
	}
	if count >= maxSubscriptions {
		return Route{}, ErrFull
	}
	return r, nil
}

func Register(tx *state.Tx, r Route) error {
	if r.TaskID <= 0 || r.Bucket == "" {
		return ErrBinding
	}
	eff, err := Check(tx, r)
	if err != nil {
		return err
	}
	if err := state.RequireSchema(tx, "master", state.SchemaExternalQueue); err != nil {
		return err
	}
	return tx.Put(subscriptions, routeKey(r.TaskID), eff)
}
func Remove(tx *state.Tx, taskID int64) error { return tx.Delete(subscriptions, routeKey(taskID)) }

func Delete(db *state.Store, id string) error {
	return db.Update(func(tx *state.Tx) error {
		if _, err := Find(tx, id); err != nil {
			return err
		}
		if err := receiverRecords(tx, func(g receiverRecord) error {
			if g.Queue.ConnectionID == id {
				return ErrInUse
			}
			return nil
		}); err != nil {
			return err
		}
		if err := routes(tx, func(r Route) error {
			if r.Binding.ConnectionID == id {
				return ErrInUse
			}
			return nil
		}); err != nil {
			return err
		}
		return tx.Delete(credentials, connPrefix+id)
	})
}

// PublicError suppresses raw SDK responses, URL parameters and database errors.
func PublicError(err error) string {
	for _, e := range []error{ErrConnection, ErrName, ErrMissing, ErrBinding, ErrInUse, ErrUnavailable, ErrProbe, ErrFull, ErrReceiver, ErrReceiverOffline} {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	return "Cannot access queue settings"
}
