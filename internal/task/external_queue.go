package task

import (
	"errors"

	"github.com/MoonWX/oss-transfer/internal/queueconfig"
	"github.com/MoonWX/oss-transfer/internal/state"
)

// Publication is returned by a verified live callback instead of saving it
// locally. The HTTP handler waits for broker confirmation outside the write
// transaction. Drafts always use the pre-existing private staging area.
type Publication struct {
	TaskID     int64
	RouteID    string
	CallbackID string
	Bucket     string
	Keys       []string
}

func (*Publication) Error() string { return "external queue publication required" }

func (p Parent) queueRoute() queueconfig.Route {
	return queueconfig.Route{ID: p.Sync.QueueID, TaskID: p.ID, Bucket: p.Spec.Source.Bucket, Binding: *p.Spec.Sync.Queue}
}
func (p Parent) external() bool {
	return p.Sync != nil && p.Spec.Sync != nil && p.Spec.Sync.Queue != nil
}
func (p Parent) publication() (*Publication, error) {
	if p.Spec.Sync.Queue.Mode != queueconfig.Callback || p.Sync.Callback == nil || !queueconfig.ValidID(p.Sync.QueueID) {
		return nil, ErrCallback
	}
	return &Publication{TaskID: p.ID, RouteID: p.Sync.QueueID, CallbackID: p.Sync.Callback.ID, Bucket: p.Spec.Source.Bucket}, nil
}

func (r *Repository) CheckQueue(spec Spec, draft string) error {
	if spec.Sync == nil || spec.Sync.Queue == nil {
		return nil
	}
	if spec.Sync.Queue.Mode != queueconfig.Direct && draft == "" {
		return ErrCallbackDraft
	}
	id, err := queueconfig.ID()
	if err != nil {
		return err
	}
	return r.store.View(func(tx *state.Tx) error {
		_, err := queueconfig.Check(tx, queueconfig.Route{ID: id, Binding: *spec.Sync.Queue, Bucket: spec.Source.Bucket})
		return err
	})
}

func bindQueue(tx *state.Tx, p *Parent) error {
	if !p.external() {
		return nil
	}
	if p.Spec.Sync.Queue.Mode == queueconfig.Receiver {
		info := p.Sync.Callback
		if info == nil || info.ReceiverID != p.Spec.Sync.Queue.ReceiverID || !queueconfig.ValidID(info.ReceiverRoute) {
			return ErrCallbackDraft
		}
		p.Sync.QueueID = info.ReceiverRoute
		return queueconfig.Register(tx, p.queueRoute())
	}
	if p.Spec.Sync.Queue.Mode == queueconfig.Callback {
		if p.Sync.Callback == nil {
			return ErrCallbackDraft
		}
	} else if p.Sync.Callback != nil {
		// A draft can switch to a native source. Keep its already accepted
		// events and revoke the old callback atomically when the task is claimed.
		if err := clearCallback(tx, p); err != nil {
			return err
		}
	}
	id, err := queueconfig.ID()
	if err != nil {
		return err
	}
	p.Sync.QueueID = id
	return queueconfig.Register(tx, p.queueRoute())
}

// EnqueueDelivery is accessible to managed queue consumers only. A stale
// process cannot acknowledge a delivery into an unrelated or recycled task.
func (r *Repository) EnqueueDelivery(id int64, routeID, callbackID string, events []Notification) (EventReceipt, error) {
	if !queueconfig.ValidID(routeID) || id <= 0 {
		return EventReceipt{}, ErrState
	}
	receipt, _, err := r.enqueueChanges(id, nil, events, routeID, callbackID)
	return receipt, err
}

func requireDelivery(p Parent, routeID, callbackID string) error {
	if !p.external() || p.Sync.QueueID != routeID {
		return ErrState
	}
	if p.Spec.Sync.Queue.Mode != queueconfig.Direct {
		if !queueconfig.ValidID(callbackID) {
			return ErrCallback
		}
	} else if callbackID != "" {
		return ErrCallback
	}
	return nil
}

func routeChanged(tx *state.Tx, p Parent, deleted bool) error {
	if !p.external() {
		return nil
	}
	if deleted {
		return queueconfig.Recycle(tx, p.queueRoute())
	}
	if !queueconfig.ValidID(p.Sync.QueueID) {
		return errors.New("missing queue identity")
	}
	return queueconfig.Register(tx, p.queueRoute())
}
