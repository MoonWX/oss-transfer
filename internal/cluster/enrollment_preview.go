package cluster

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"

	"github.com/MoonWX/oss-transfer/internal/state"
)

// EnrollmentProbe contains only the new invitation and a public node ID.
// Never send the current Agent credential or local CLI grant to a candidate Master.
type EnrollmentProbe struct {
	Token      string `json:"token"`
	InstanceID string `json:"instanceId"`
}

type EnrollmentPreview struct {
	Status    string `json:"status"`
	MasterURL string `json:"masterUrl,omitempty"`
	Proof     string `json:"proof,omitempty"`
}

// Bind the response to this invitation and its administrator-selected origin.
// The Agent can check a changed address offline before using its credential there.
func (p EnrollmentPreview) proof(req EnrollmentProbe, enrollmentID, credentialHash string) string {
	mac := hmac.New(sha256.New, []byte(credentialHash))
	for _, field := range []string{"agent-enrollment-preview-v1", req.Token, req.InstanceID, enrollmentID, p.Status, p.MasterURL} {
		mac.Write([]byte(field))
		mac.Write([]byte{0})
	}
	return hex.EncodeToString(mac.Sum(nil))
}

func (p EnrollmentPreview) Matches(req EnrollmentProbe, enrollmentID, credential string) bool {
	return hmac.Equal([]byte(p.Proof), []byte(p.proof(req, enrollmentID, digest(credential))))
}

// PreviewEnrollment is advisory. Join remains the authoritative transaction
// for registration, address ownership and consumption of a one-use invitation.
func (r *Registry) PreviewEnrollment(req EnrollmentProbe) (EnrollmentPreview, error) {
	var result EnrollmentPreview
	if !secret(req.Token) || !safeLabel(req.InstanceID, 128) {
		return result, ErrInvitation
	}
	err := r.store.View(func(tx *state.Tx) error {
		var invite invitation
		found, err := tx.Get("agent-invitations", digest(req.Token), &invite)
		if err != nil {
			return err
		}
		if !found || (invite.MemberID == "" && !r.now().Before(invite.ExpiresAt)) {
			return ErrInvitation
		}
		var member Member
		found = false
		if req.InstanceID != "" {
			found, err = tx.Get("agent-members", req.InstanceID, &member)
			if err != nil {
				return err
			}
		}
		if invite.MemberID != "" && (!found || member.Revoked || invite.MemberID != req.InstanceID || invite.EnrollmentID != member.EnrollmentID) {
			return ErrInvitation
		}
		// Without the local grant we do not know yet whether the running
		// node itself owns this address. Check again with the offline ID.
		if req.InstanceID != "" && invite.Address != "" {
			var owner string
			taken, err := tx.Get("agent-addresses", invite.Address, &owner)
			if err != nil {
				return err
			}
			if taken && owner != req.InstanceID {
				return ErrConflict
			}
		}
		result = EnrollmentPreview{Status: "new", MasterURL: invite.MasterURL}
		if found {
			result.Status = "active"
			if member.Revoked {
				result.Status = "removed"
			}
			result.Proof = result.proof(req, member.EnrollmentID, member.CredentialHash)
		}
		return nil
	})
	return result, err
}
