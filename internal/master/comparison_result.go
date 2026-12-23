package master

import (
	"github.com/MoonWX/oss-transfer/internal/agenttransport"
	"github.com/MoonWX/oss-transfer/internal/comparison"
	"github.com/MoonWX/oss-transfer/internal/state"
)

// A route may follow a node when it enrolls again. A result follows it only
// after the new session reports the same completed run. Keep this separate
// from EnrollmentID on the route, which changes before the first Agent RPC.
type comparisonResult struct {
	Proof        string `json:"proof"`
	EnrollmentID string `json:"enrollmentId,omitempty"`
	Unavailable  bool   `json:"unavailable,omitempty"`
}

func (r comparisonResult) confirms(proof, enrollment string) bool {
	return proof != "" && proof == r.Proof && enrollment == r.EnrollmentID && !r.Unavailable
}

type comparisonObservation struct {
	session  agenttransport.Session
	progress comparison.Progress
}

func comparisonProof(node string, p comparison.Progress) string {
	if p.Status != comparison.StateCompleted || p.Error != "" || p.ErrorDetail != "" {
		return ""
	}
	p.Request = p.Request.Summary()
	// Checkpoints can be omitted from large history responses. They do not
	// identify a completed selection or its counters.
	p.Checkpoint, p.LastStoredKey = "", ""
	return inventoryDigest([]any{node, p})
}

// Applies equally to an immediate reply, a later poll, and a poll after a
// restart. The assignment, not the reply, defines the endpoint and scope.
func saveObservedGroup(tx *state.Tx, g comparisonGroup, index int, o comparisonObservation) error {
	part := &g.Parts[index]
	if part.Status != "COMPLETED" && !(part.Standalone && part.ID == g.ID && part.Status == "RUNNING") {
		return saveGroup(tx, g)
	}
	var a comparisonAssignment
	ok, err := tx.Get(comparisonAssignmentsBucket, part.ID, &a)
	if err != nil {
		return err
	}
	if !ok || o.session.NodeID != a.NodeID || o.session.EnrollmentID != a.EnrollmentID ||
		inventoryDigest(a.Request) != inventoryDigest(o.progress.Request.Summary()) {
		if part.Status == "RUNNING" {
			return nil
		}
		part.Probe = false
		part.unavailable("UNKNOWN")
	} else if part.Status == "COMPLETED" {
		part.Proof = comparisonProof(a.NodeID, o.progress)
		a.Result = comparisonResult{Proof: part.Proof, EnrollmentID: a.EnrollmentID}
		if err := tx.Put(comparisonAssignmentsBucket, part.ID, a); err != nil {
			return err
		}
	}
	return saveGroup(tx, g)
}

type comparisonResultUpdate struct {
	id      string
	session agenttransport.Session
	before  comparisonResult
	after   comparisonResult
}

// Reconcile results seen in an existing history request. Never issue extra
// RPCs for task details or rewrite the database for unchanged observations.
func (a comparisonAssignment) resultUpdate(p comparison.Progress) (comparisonResultUpdate, bool) {
	if a.Result.Proof == "" {
		return comparisonResultUpdate{}, false
	}
	next := a.Result
	next.Unavailable = comparisonProof(a.NodeID, p) != a.Result.Proof
	if !next.Unavailable {
		next.EnrollmentID = a.EnrollmentID
	}
	if a.Result == next {
		return comparisonResultUpdate{}, false
	}
	return comparisonResultUpdate{
		id: a.Request.ID, session: agenttransport.Session{NodeID: a.NodeID, EnrollmentID: a.EnrollmentID},
		before: a.Result, after: next,
	}, true
}

func (c *comparisonAPI) refreshComparisonResult(a comparisonAssignment, p comparison.Progress) error {
	if u, changed := a.resultUpdate(p); changed {
		return c.saveResultUpdates([]comparisonResultUpdate{u})
	}
	return nil
}

func (l *comparisonNodeListing) checkResult(a comparisonAssignment, p comparison.Progress, compact bool) {
	// comparison_list normally omits the selection, and may omit local
	// roots. Those omissions cannot invalidate a known result on its own
	// session, but a compact listing cannot attest to a new enrollment.
	if compact && a.Result.EnrollmentID == a.EnrollmentID {
		if p.Selection == nil {
			p.Selection = a.Request.Selection
		}
		if p.Source.Root == "" {
			p.Source.Root = a.Request.Source.Root
		}
		if p.Destination.Root == "" {
			p.Destination.Root = a.Request.Destination.Root
		}
	}
	if u, changed := a.resultUpdate(p); changed {
		l.updates = append(l.updates, u)
	}
}

func (c *comparisonAPI) saveResultUpdates(changes []comparisonResultUpdate) error {
	if len(changes) == 0 {
		return nil
	}
	return c.server.store.Update(func(tx *state.Tx) error {
		for _, u := range changes {
			var a comparisonAssignment
			ok, err := tx.Get(comparisonAssignmentsBucket, u.id, &a)
			if err != nil {
				return err
			}
			if !ok || a.NodeID != u.session.NodeID || a.EnrollmentID != u.session.EnrollmentID || a.Result != u.before {
				continue
			}
			a.Result = u.after
			if err := tx.Put(comparisonAssignmentsBucket, u.id, a); err != nil {
				return err
			}
		}
		return nil
	})
}
