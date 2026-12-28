package agentinstall

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// The receipt exists before the first rename and survives both commit and
// rollback. Its OS lock is released even after an unclean installer exit.
func lockRegistration(archive string) (*os.File, error) {
	if err := privateDir(archive); err != nil {
		return nil, err
	}
	path := filepath.Join(archive, "joined")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > 128 {
		return nil, errors.New("missing or invalid Agent switch receipt")
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || tryLock(f) != nil {
		f.Close()
		return nil, errors.New("cannot lock Agent registration; another switch may be in progress")
	}
	return f, nil
}

func validName(name, prefix string) bool {
	suffix, ok := strings.CutPrefix(name, prefix)
	if !ok || len(suffix) != 32 {
		return false
	}
	_, err := hex.DecodeString(suffix)
	return err == nil
}

func readJournal(dir string) (journal, error) {
	var j journal
	path := filepath.Join(dir, marker)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1024 {
		return j, errors.New("cannot read Agent switch journal")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return j, err
	}
	if json.Unmarshal(data, &j) != nil || !validName(j.Archive, ".oss-transfer-switch-") ||
		!validName(j.Incoming, ".oss-transfer-incoming-") || j.Old&1 == 0 || j.New&1 == 0 ||
		(j.Old|j.New)>>len(managed) != 0 {
		return j, errors.New("invalid Agent switch journal; files retained")
	}
	return j, nil
}

// RecoverInterrupted only reverses an unfinished local file exchange. A
// completed switch has no marker and must never be undone by normal startup.
// No invitation, network access or new database is needed to recover.
func RecoverInterrupted(dir string) error {
	return recoverInterrupted(dir, "")
}

func recoverInterrupted(dir, expected string) error {
	if CheckSettled(dir) == nil {
		return nil
	}
	if err := checkDir(dir); err != nil {
		return err
	}
	j, err := readJournal(dir)
	if err != nil {
		return err
	}
	if expected != "" && expected != j.Archive {
		return errors.New("Agent switch journal does not match this invitation")
	}
	lock, err := lockRegistration(filepath.Join(dir, j.Archive))
	if err != nil {
		return err
	}
	defer lock.Close()
	if current, err := readJournal(dir); err != nil || current != j {
		return errors.New("Agent switch journal changed during recovery")
	}
	return restoreExchange(dir, j)
}

func restoreExchange(dir string, j journal) error {
	from := filepath.Join(dir, j.Incoming)
	to := filepath.Join(dir, j.Archive, "previous")
	for _, path := range []string{from, to} {
		if err := privateDir(path); err != nil {
			return err
		}
	}
	// Interrupted rollbacks must finish restoring the original Agent too.
	if j.Reverse {
		j.Old, j.New = j.New, j.Old
	}
	saved, err := entries(to)
	if err != nil {
		return err
	}
	pending, err := entries(from)
	if err != nil {
		return err
	}
	active, err := entries(dir)
	if err != nil {
		return err
	}
	if saved&^j.Old != 0 || pending&^j.New != 0 || (saved != j.Old && pending != j.New) ||
		active != (j.Old&^saved)|(j.New&^pending) {
		return errors.New("unexpected Agent files during rollback; all files retained")
	}
	for pos, name := range managed {
		if (j.New&^pending)&(1<<pos) != 0 {
			if err := renameEntry(dir, from, name); err != nil {
				return err
			}
		}
	}
	for pos, name := range managed {
		if saved&(1<<pos) != 0 {
			if err := renameEntry(to, dir, name); err != nil {
				return err
			}
		}
	}
	return finishExchange(dir, from, to)
}
