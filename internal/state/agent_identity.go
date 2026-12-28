package state

import (
	"errors"
	"fmt"

	bolt "go.etcd.io/bbolt"
)

// InspectAgentIdentity reads only the enrollment and its prerequisites. It
// never opens a writable store, initializes a key, or snapshots transfer data.
// A staged enrollment may still be awaiting its first join response.
func InspectAgentIdentity(path string, into any, staged bool) error {
	return inspectAgentIdentity(path, path, into, staged)
}

// CheckArchivedAgent verifies the original database and its own key before
// rollback. An imported store remains bound to its intended active path.
func CheckArchivedAgent(path, restorePath string) error {
	return inspectAgentIdentity(path, restorePath, &struct{}{}, false)
}

func inspectAgentIdentity(path, active string, into any, staged bool) error {
	info, err := offlineFileInfo(path)
	if err != nil {
		return err
	}
	db, err := openExistingOffline(path, info, true)
	if err != nil {
		return fmt.Errorf("open Agent database (stop the Agent first): %w", err)
	}
	defer db.Close()
	return db.View(func(raw *bolt.Tx) error {
		if err := validateOfflineTransaction(raw, "agent", active); err != nil && !(staged && errors.Is(err, errIncompleteEnrollment)) {
			return err
		}
		if _, err := offlineCredentialCipher(raw, path); err != nil {
			return err
		}
		tx := &Tx{tx: raw}
		found, err := tx.Get("agent-identity", "self", into)
		if err != nil {
			return err
		}
		if !found {
			return errors.New("missing Agent identity")
		}
		return nil
	})
}
