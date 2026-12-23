//go:build linux

package mountguard

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/MoonWX/oss-transfer/internal/state"
	"golang.org/x/sys/unix"
)

type entry struct{ point, kind string }

func mountTable(raw []byte) map[string]entry {
	table := map[string]entry{}
	unescape := strings.NewReplacer("\\040", " ", "\\011", "\t", "\\012", "\n", "\\134", "\\")
	for line := range bytes.Lines(raw) {
		left, right, ok := strings.Cut(string(line), " - ")
		head, tail := strings.Fields(left), strings.Fields(right)
		if !ok || len(head) < 6 || len(tail) < 3 {
			continue
		}
		table[head[0]] = entry{unescape.Replace(head[4]), tail[0]}
	}
	return table
}

func load(db *state.Store, extra rules) (rules, error) {
	raw, err := os.ReadFile("/proc/self/mountinfo")
	// An installation with no protected mounts can still run with a
	// restricted /proc. Previously saved pins stay enforced in that case.
	if err != nil {
		raw = nil
	}
	return merge(db, mountTable(raw), extra)
}

func merge(db *state.Store, table map[string]entry, extra rules) (rules, error) {
	if err := db.ClaimRole("agent"); err != nil {
		return nil, err
	}
	learned := rules{}
	err := db.Update(func(tx *state.Tx) error {
		const bucket = "agent-required-mounts"
		if _, err := tx.Get(bucket, "shared", &learned); err != nil {
			return err
		}
		if learned == nil {
			return errors.New("invalid saved mount requirements")
		}
		changed := false
		for _, e := range table {
			switch e.kind {
			case "jdufs", "nfs", "nfs4", "cifs", "ceph", "lustre", "fuse.glusterfs":
			default:
				continue
			}
			if e.point == "/" || !filepath.IsAbs(e.point) || filepath.Clean(e.point) != e.point || learned[e.point] != "" {
				continue
			}
			learned[e.point] = e.kind
			changed = true
		}
		if changed {
			return tx.Put(bucket, "shared", learned)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for point, kind := range extra {
		learned[point] = kind
	}
	return learned, err
}

func verify(root *os.Root, path string, pins rules) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	point := pins.match(absolute)
	f, err := root.OpenFile(".", unix.O_PATH|unix.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	fd := strconv.FormatUint(uint64(f.Fd()), 10)
	if real, e := os.Readlink("/proc/self/fd/" + fd); e == nil {
		if physical := pins.match(real); physical != "" {
			if point != "" && point != physical {
				return mountError(point)
			}
			point = physical
		}
	}
	if point == "" {
		return nil
	}
	// A device number alone cannot distinguish bind mounts or an old
	// detached directory. Match the open descriptor's mount namespace ID.
	info, err := os.ReadFile("/proc/self/fdinfo/" + fd)
	if err != nil {
		return mountError(point)
	}
	for line := range bytes.Lines(info) {
		if value, ok := bytes.CutPrefix(line, []byte("mnt_id:")); ok {
			raw, err := os.ReadFile("/proc/self/mountinfo")
			if err == nil && mountTable(raw)[string(bytes.TrimSpace(value))] == (entry{point, pins[point]}) {
				return nil
			}
			break
		}
	}
	return mountError(point)
}
