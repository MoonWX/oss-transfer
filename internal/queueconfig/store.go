package queueconfig

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net"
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
	recycledRoutes   = "master-queue-recycled"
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

func scanRoutes(tx *state.Tx, bucket string, limit int, fn func(Route) error) error {
	return tx.Scan(bucket, "", "", limit, func(key string, raw json.RawMessage) error {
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

func routes(tx *state.Tx, fn func(Route) error) error {
	return scanRoutes(tx, subscriptions, maxSubscriptions+1, fn)
}

// Only configuration changes consult the recycle bin. Workers, grants and
// health checks enumerate the bounded set of live subscriptions as before.
func ownedRoutes(tx *state.Tx, fn func(Route) error) error {
	if err := routes(tx, fn); err != nil {
		return err
	}
	return scanRoutes(tx, recycledRoutes, math.MaxInt, fn)
}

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

// Use the same implicit ports as the broker clients. Two profiles with
// different credentials or explicit versus implicit ports can share a cursor.
func brokerPort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return strings.TrimLeft(port, "0")
	}
	switch u.Scheme {
	case "amqp":
		return "5672"
	case "amqps":
		return "5671"
	case "nats", "tls":
		return "4222"
	}
	return ""
}

func sameHost(a, b string) bool {
	a, b = strings.TrimSuffix(a, "."), strings.TrimSuffix(b, ".")
	if strings.EqualFold(a, b) {
		return true
	}
	ip := net.ParseIP(a)
	return ip != nil && ip.Equal(net.ParseIP(b))
}

func sameHostPort(a, b string) bool {
	ha, pa, ea := net.SplitHostPort(a)
	hb, pb, eb := net.SplitHostPort(b)
	return ea == nil && eb == nil && strings.TrimLeft(pa, "0") == strings.TrimLeft(pb, "0") && sameHost(ha, hb)
}

func (c Connection) sameBroker(other Connection) bool {
	if c.Type != other.Type {
		return false
	}
	switch c.Type {
	case "kafka":
		brokers := other.BrokerList()
		for _, a := range c.BrokerList() {
			for _, b := range brokers {
				if sameHostPort(a, b) {
					return true
				}
			}
		}
		return false
	case "servicebus":
		a, _, _ := c.ServiceBus()
		b, _, _ := other.ServiceBus()
		return sameHost(a, b)
	case "sqs":
		return true // Queue URL includes region and account.
	case "rocketmq":
		return sameHostPort(c.Address, other.Address) && c.Namespace == other.Namespace
	default:
		a, _ := url.Parse(c.Address)
		b, _ := url.Parse(other.Address)
		if a != nil && b != nil && a.Host != "" && b.Host != "" {
			return sameHost(a.Hostname(), b.Hostname()) &&
				brokerPort(a) == brokerPort(b) && strings.TrimSuffix(a.Path, "/") == strings.TrimSuffix(b.Path, "/")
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
	// A Redis consumer group reads every stream entry. Even independent
	// groups need the same payload field or they block on each other's data.
	if a.Mode != b.Mode || kind == "redis" && cmp.Or(a.Field, "body") != cmp.Or(b.Field, "body") {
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
	check := func(old Route) error {
		if old.TaskID == r.TaskID && r.TaskID > 0 {
			if old != r {
				return ErrInUse
			}
			return nil
		}
		if old.ID == r.ID {
			return ErrInUse
		}
		if conflict(c.Type, r.Binding, old.Binding) {
			if old.Binding.ConnectionID == r.Binding.ConnectionID {
				return ErrInUse
			}
			other, err := Find(tx, old.Binding.ConnectionID)
			if err != nil {
				return err
			}
			if c.sameBroker(other) {
				return ErrInUse
			}
		}
		return nil
	}
	count := 0
	err = routes(tx, func(old Route) error {
		if old.TaskID != r.TaskID {
			count++
		}
		return check(old)
	})
	if err != nil {
		return Route{}, err
	}
	if count >= maxSubscriptions {
		return Route{}, ErrFull
	}
	if err := scanRoutes(tx, recycledRoutes, math.MaxInt, check); err != nil {
		return Route{}, err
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
	if err := tx.Delete(recycledRoutes, routeKey(r.TaskID)); err != nil {
		return err
	}
	return tx.Put(subscriptions, routeKey(r.TaskID), eff)
}

// Recycle stops the worker but keeps its cursor exclusive until the task
// is restored or permanently purged. Reconstruct the effective binding
// from the parent so this also works on pre-index recycle-bin entries.
func Recycle(tx *state.Tx, r Route) error {
	if r.TaskID <= 0 || r.Bucket == "" {
		return ErrBinding
	}
	c, err := Find(tx, r.Binding.ConnectionID)
	if err != nil {
		return err
	}
	r.Binding, err = r.Binding.Resolve(c, r.ID)
	if err != nil {
		return err
	}
	k := routeKey(r.TaskID)
	if err := tx.Put(recycledRoutes, k, r); err != nil {
		return err
	}
	return tx.Delete(subscriptions, k)
}

func Remove(tx *state.Tx, taskID int64) error {
	k := routeKey(taskID)
	if err := tx.Delete(recycledRoutes, k); err != nil {
		return err
	}
	return tx.Delete(subscriptions, k)
}

// ResetRecycledForMigration clears reservations left by an older Master
// after a rollback. The caller must rebuild them in the same transaction.
func ResetRecycledForMigration(tx *state.Tx) error {
	after := ""
	for {
		page, err := tx.DeletePrefixPage(context.Background(), recycledRoutes, "", after, state.DefaultCleanupBudget())
		if err != nil || page.Done {
			return err
		}
		after = page.After
	}
}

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
		if err := ownedRoutes(tx, func(r Route) error {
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
