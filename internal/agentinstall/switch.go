package agentinstall

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/MoonWX/oss-transfer/internal/agent"
	"github.com/MoonWX/oss-transfer/internal/state"
)

// Only these entries belong to the enrollment. Keep files outside this list,
// the local package cache, configuration, logs and service manager in place.
var managed = []string{"agent.db", "agent.db.key", "cli-local-auth.json", "cli-cluster.json", "spool", "comparisons", awaitingMaster}

const marker = ".oss-transfer-switching"
const awaitingMaster = ".oss-transfer-awaiting-master"

func checkDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("expected a real directory at %s", path)
	}
	return nil
}

func privateDir(path string) error {
	if err := checkDir(path); err != nil {
		return err
	}
	// On Windows the installer protects the data directory with an ACL.
	if runtime.GOOS != "windows" {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if info.Mode().Perm()&0077 != 0 {
			return fmt.Errorf("Agent switch directory must be private: %s", path)
		}
	}
	return nil
}

func ensurePrivateDir(path string) error {
	if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return privateDir(path)
}

func (i Installer) archive() string {
	id := sha256.Sum256([]byte(i.Options.MasterURL + "\x00" + i.Options.JoinToken))
	return filepath.Join(i.Directory, ".oss-transfer-switch-"+hex.EncodeToString(id[:16]))
}

// Bootstrap links can expire before a retry. Stage per destination, but
// always give each successful switch its own immutable archive.
func (i Installer) incoming() string {
	key := sha256.Sum256([]byte(i.Options.MasterURL))
	return filepath.Join(i.Directory, ".oss-transfer-incoming-"+hex.EncodeToString(key[:16]))
}

func (i Installer) owns(id agent.Identity) bool {
	token := sha256.Sum256([]byte(i.Options.JoinToken))
	return id.InstanceID != "" && id.MasterURL == i.Options.MasterURL &&
		(id.UsedTokenHash == hex.EncodeToString(token[:]) || id.PendingToken == i.Options.JoinToken)
}

func (i Installer) stagedIdentity() (agent.Identity, bool, error) {
	var id agent.Identity
	staged := i.incoming()
	if err := privateDir(staged); errors.Is(err, os.ErrNotExist) {
		return id, false, nil
	} else if err != nil {
		return id, false, err
	}
	mask, err := entries(staged)
	if err != nil || mask == 0 {
		return id, false, err
	}
	err = state.InspectAgentIdentity(filepath.Join(staged, "agent.db"), &id, true)
	if err != nil {
		return id, false, err
	}
	if id.InstanceID == "" || id.MasterURL != i.Options.MasterURL {
		return id, false, errors.New("staged Agent identity does not match this invitation; use a new invitation")
	}
	return id, true, nil
}

// Stage registration with a clean database before touching the original
// files. A network timeout may mean the Master already committed the join.
// Preserve that exact pending credential for a retry with the same command.
func (i Installer) enroll(ctx context.Context, directory string) (err error) {
	db, err := state.Open(filepath.Join(directory, "agent.db"))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	runner, err := agent.New(db, i.Options)
	if err != nil {
		return err
	}
	return runner.Enroll(ctx)
}

func (i Installer) Switch(ctx context.Context) (string, error) {
	plan, err := i.Plan(ctx, false)
	if err != nil {
		return "", err
	}
	if plan.Action != "switch" {
		return "", errors.New("the Agent registration changed; run the installation again")
	}
	previous := filepath.Join(i.archive(), "previous")
	incoming := i.incoming()
	for _, dir := range []string{i.archive(), previous, incoming} {
		if err := ensurePrivateDir(dir); err != nil {
			return "", err
		}
	}
	if err := checkVacant(previous); err != nil {
		return "", err
	}
	if _, err := entries(i.Directory); err != nil {
		return "", err
	}
	if plan.retire {
		// This new invitation no longer recognizes the staged node. Keep
		// the failed attempt before starting a new registration.
		if err := renameEntry(i.Directory, i.archive(), filepath.Base(incoming)); err != nil {
			return "", err
		}
		if err := ensurePrivateDir(incoming); err != nil {
			return "", err
		}
	}
	enroller := i
	if plan.resume {
		enroller.Options.JoinToken = ""
	}
	if err := enroller.enroll(ctx, incoming); err != nil {
		return "", err
	}
	var joined agent.Identity
	if err := state.InspectAgentIdentity(filepath.Join(incoming, "agent.db"), &joined, false); err != nil {
		return "", err
	}
	if joined.InstanceID == plan.identity.InstanceID || joined.MasterURL != i.Options.MasterURL {
		return "", errors.New("staged registration does not match the new Master")
	}
	if err := writeReceipt(filepath.Join(incoming, awaitingMaster), joined.InstanceID); err != nil {
		return "", err
	}
	if err := i.saveReceipt(joined.InstanceID); err != nil {
		return "", err
	}
	// Recheck the original lock and identity after the network operation.
	var original agent.Identity
	if err := state.InspectAgentIdentity(filepath.Join(i.Directory, "agent.db"), &original, false); err != nil {
		return "", err
	}
	if original != plan.identity {
		return "", errors.New("the original Agent changed during registration")
	}
	if err := i.exchange(false); err != nil {
		return "", err
	}
	return previous, nil
}

func (i Installer) saveReceipt(instanceID string) error {
	return writeReceipt(filepath.Join(i.archive(), "joined"), instanceID)
}

func writeReceipt(path, instanceID string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		return checkReceipt(path, instanceID)
	}
	if err != nil {
		return err
	}
	if _, err = f.WriteString(instanceID); err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

// ConfirmConnection is called only after the first authenticated Master
// poll. Manual and container installations have no service manager ready file.
func ConfirmConnection(directory, instanceID string) error {
	path := filepath.Join(directory, awaitingMaster)
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err := checkReceipt(path, instanceID); err != nil {
		return err
	}
	return os.Remove(path)
}

func checkReceipt(path, instanceID string) error {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(instanceID)) {
		return errors.New("invalid Agent switch receipt")
	}
	saved, err := os.ReadFile(path)
	if err != nil || string(saved) != instanceID {
		return errors.New("current Agent does not belong to this switch")
	}
	return nil
}

// Rollback needs no network access. Never overwrite an unrelated enrollment
// or future installation. Keep the new enrollment separately for a retry.
func (i Installer) Rollback() error {
	if err := i.validate(); err != nil {
		return err
	}
	previous := filepath.Join(i.archive(), "previous")
	for _, path := range []string{i.archive(), previous} {
		if err := privateDir(path); errors.Is(err, os.ErrNotExist) && CheckSettled(i.Directory) == nil {
			// A preflight or network failure before the first rename.
			return nil
		} else if err != nil {
			return err
		}
	}
	// No old file has been moved if both the marker and archive are empty.
	// A failed preflight must not prevent the original service from starting.
	if CheckSettled(i.Directory) == nil && checkVacant(previous) == nil {
		return nil
	}
	if err := privateDir(i.incoming()); err != nil {
		return err
	}
	if err := CheckSettled(i.Directory); err != nil {
		if err := recoverInterrupted(i.Directory, filepath.Base(i.archive())); err != nil {
			return err
		}
	}
	var current agent.Identity
	if err := state.InspectAgentIdentity(filepath.Join(i.Directory, "agent.db"), &current, false); err != nil {
		return err
	}
	if err := checkVacant(previous); err == nil {
		return nil
	}
	if err := checkReceipt(filepath.Join(i.archive(), "joined"), current.InstanceID); err != nil {
		return err
	}
	if err := state.CheckArchivedAgent(filepath.Join(previous, "agent.db"), filepath.Join(i.Directory, "agent.db")); err != nil {
		return err
	}
	return i.exchange(true)
}

func entries(dir string) (uint32, error) {
	var mask uint32
	for pos, name := range managed {
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return 0, err
		}
		isDir := name == "spool" || name == "comparisons"
		if isDir && !info.IsDir() || !isDir && !info.Mode().IsRegular() {
			return 0, fmt.Errorf("refusing to move a link or unexpected file at %s", path)
		}
		mask |= 1 << pos
	}
	return mask, nil
}

func checkVacant(dir string) error {
	contents, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(contents) != 0 {
		return fmt.Errorf("refusing to overwrite previous Agent data in %s", dir)
	}
	return nil
}

func CheckSettled(dir string) error {
	if _, err := os.Lstat(filepath.Join(dir, marker)); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return errors.New("unfinished Agent switch; restart the Agent to restore the previous registration")
}

// Persist a bounded move plan before the first rename. The journal stores no
// absolute paths, credentials or invitation. Restoring is idempotent even if interrupted.
type journal struct {
	Archive, Incoming string
	Reverse           bool
	Old, New          uint32
}

func (i Installer) paths(reverse bool) (from, to string) {
	from = i.incoming()
	to = filepath.Join(i.archive(), "previous")
	if reverse {
		return to, from
	}
	return from, to
}

func renameEntry(from, to, name string) error {
	dst := filepath.Join(to, name)
	if _, err := os.Lstat(dst); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("refusing to replace %s", dst)
	}
	// No cross-device copy fallback, including for mounted subdirectories.
	return os.Rename(filepath.Join(from, name), dst)
}

func (i Installer) exchange(reverse bool) (err error) {
	lock, err := lockRegistration(i.archive())
	if err != nil {
		return err
	}
	defer lock.Close()
	from, to := i.paths(reverse)
	if err := checkVacant(to); err != nil {
		return err
	}
	j := journal{Archive: filepath.Base(i.archive()), Incoming: filepath.Base(i.incoming()), Reverse: reverse}
	if j.Old, err = entries(i.Directory); err != nil {
		return err
	}
	if j.New, err = entries(from); err != nil {
		return err
	}
	if j.Old&1 == 0 || j.New&1 == 0 {
		return errors.New("missing Agent database")
	}
	path := filepath.Join(i.Directory, marker)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err = json.NewEncoder(f).Encode(j); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, restoreExchange(i.Directory, j))
		}
	}()
	if err = syncDirectories(i.Directory, i.archive(), from, to); err != nil {
		return err
	}
	for pos, name := range managed {
		if j.Old&(1<<pos) != 0 {
			if err := renameEntry(i.Directory, to, name); err != nil {
				return err
			}
		}
	}
	for pos, name := range managed {
		if j.New&(1<<pos) != 0 {
			if err := renameEntry(from, i.Directory, name); err != nil {
				return err
			}
		}
	}
	return finishExchange(i.Directory, from, to)
}

func finishExchange(dir, from, to string) error {
	if err := syncDirectories(from, to, dir); err != nil {
		return err
	}
	return os.Remove(filepath.Join(dir, marker))
}
