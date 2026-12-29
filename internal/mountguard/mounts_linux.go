//go:build linux

package mountguard

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/MoonWX/oss-transfer/internal/state"
	"golang.org/x/sys/unix"
)

type entry struct{ point, kind, root string }

type policy struct {
	rules
	db      *state.Store
	mu      sync.Mutex
	volumes map[string]string
}

func mountTable(raw []byte) map[string]entry {
	table := map[string]entry{}
	unescape := strings.NewReplacer("\\040", " ", "\\011", "\t", "\\012", "\n", "\\134", "\\")
	for line := range bytes.Lines(raw) {
		left, right, ok := strings.Cut(string(line), " - ")
		head, tail := strings.Fields(left), strings.Fields(right)
		if !ok || len(head) < 6 || len(tail) < 3 {
			continue
		}
		table[head[0]] = entry{point: unescape.Replace(head[4]), kind: tail[0], root: unescape.Replace(head[3])}
	}
	return table
}

func load(db *state.Store, extra rules) (*policy, error) {
	raw, err := os.ReadFile("/proc/self/mountinfo")
	// An installation with no protected mounts can still run with a
	// restricted /proc. Previously saved pins stay enforced in that case.
	if err != nil {
		raw = nil
	}
	table := mountTable(raw)
	r, err := merge(db, table, extra)
	if err != nil {
		return nil, err
	}
	p := &policy{rules: r, db: db, volumes: make(map[string]string)}
	// Learn already-mounted disks before the first transfer. A missing,
	// inaccessible or mismatched disk must not disable unrelated paths.
	// Every open checks again, including disks mounted after startup.
	for _, e := range table {
		if !diskIdentity(e.kind) || r[e.point] != e.kind {
			continue
		}
		if root, err := os.OpenRoot(e.point); err == nil {
			_ = p.verify(root, e.point)
			_ = root.Close()
		}
	}
	return p, nil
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

// These filesystems expose a persistent filesystem ID via fstatfs. Do not
// pin the volatile device or mount numbers of network and pseudo filesystems.
func diskIdentity(kind string) bool {
	switch kind {
	case "ext2", "ext3", "ext4", "btrfs":
		return true
	}
	return false
}

// Match the volume and the mounted subtree, even for a bind of another
// directory on the same volume. Only the first successful use needs a write.
func (p *policy) acceptDisk(e entry, fsid [2]int32) bool {
	if fsid == [2]int32{} || e.root == "" || p.db == nil {
		return false
	}
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%d:%s", e.kind, fsid[0], fsid[1], e.root))))
	p.mu.Lock()
	defer p.mu.Unlock()
	if old, ok := p.volumes[e.point]; ok {
		return old == id
	}
	var saved string
	err := p.db.Update(func(tx *state.Tx) error {
		const bucket = "agent-mount-identities"
		found, err := tx.Get(bucket, e.point, &saved)
		if err != nil || found {
			return err
		}
		saved = id
		return tx.Put(bucket, e.point, saved)
	})
	if err != nil {
		return false
	}
	p.volumes[e.point] = saved
	return saved == id
}

func (p *policy) verify(root *os.Root, path string) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	point := p.match(absolute)
	f, err := root.OpenFile(".", unix.O_PATH|unix.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	fd := strconv.FormatUint(uint64(f.Fd()), 10)
	if real, e := os.Readlink("/proc/self/fd/" + fd); e == nil {
		if physical := p.match(real); physical != "" {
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
			e := mountTable(raw)[string(bytes.TrimSpace(value))]
			if err != nil || e.point != point || e.kind != p.rules[point] {
				break
			}
			if diskIdentity(e.kind) {
				var stat unix.Statfs_t
				if unix.Fstatfs(int(f.Fd()), &stat) != nil || !p.acceptDisk(e, stat.Fsid.Val) {
					break
				}
			}
			return nil
		}
	}
	return mountError(point)
}
