package execution

import (
	"bufio"
	"io"
	"math"
	"os"
	"path"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Use mount metadata instead of stat on a potentially blocked network mount.
// Paths never leave the Agent. A missing or virtual device is unknown, not a
// zero-throughput signal.
type localPaths struct{ read, write string }

func pathsFor(job Job) localPaths {
	var p localPaths
	if job.Source.Kind == "LOCAL" {
		p.read = job.Source.Root
	}
	if job.Destination.Kind == "LOCAL" {
		p.write = job.Destination.Root
	}
	return p
}
func (p localPaths) present() bool { return p.read != "" || p.write != "" }

type diskDirection uint8

const (
	diskRead diskDirection = 1 << iota
	diskWrite
)

type diskCounter struct {
	direction           diskDirection
	sectors, busyMillis uint64
}
type diskCounters map[string]diskCounter

// Count each device once, even when several child tasks or bind mounts use
// the same disk. A remount, a counter reset or incomplete data invalidates
// just this interval. Kernel block counters use 512-byte sectors.
func (d diskCounters) delta(prev diskCounters, elapsed time.Duration) (int64, float64, bool) {
	if len(d) == 0 || len(prev) != len(d) || elapsed <= 0 {
		return 0, 0, false
	}
	var sectors, busy uint64
	for dev, c := range d {
		old, ok := prev[dev]
		if !ok || c.direction != old.direction || c.sectors < old.sectors || c.busyMillis < old.busyMillis {
			return 0, 0, false
		}
		n := c.sectors - old.sectors
		if n > math.MaxUint64-sectors {
			return 0, 0, false
		}
		sectors += n
		busy = max(busy, c.busyMillis-old.busyMillis)
	}
	rate := float64(sectors) * 512 / elapsed.Seconds()
	if rate >= math.MaxInt64 {
		return 0, 0, false
	}
	return int64(rate), min(100, float64(busy)/10/elapsed.Seconds()), true
}

func readDiskCounters(roots map[localPaths]struct{}) diskCounters {
	if runtime.GOOS != "linux" {
		return nil
	}
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return nil
	}
	defer f.Close()
	return countersForMounts(f, roots, os.ReadFile)
}

var unescapeMount = strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)

func countersForMounts(r io.Reader, roots map[localPaths]struct{}, read func(string) ([]byte, error)) diskCounters {
	paths := make(map[string]diskDirection)
	for p := range roots {
		if p.read != "" {
			paths[path.Clean(p.read)] |= diskRead
		}
		if p.write != "" {
			paths[path.Clean(p.write)] |= diskWrite
		}
	}
	mounts := make(map[string]string)
	lines := bufio.NewScanner(r)
	for lines.Scan() {
		// Only the numeric device and mount point are needed.
		fields := strings.Fields(lines.Text())
		if len(fields) < 6 {
			return nil
		}
		mounts[unescapeMount.Replace(fields[4])] = fields[2]
	}
	if lines.Err() != nil {
		return nil
	}
	devices := make(map[string]diskDirection)
	for dir, usage := range paths {
		if !path.IsAbs(dir) {
			return nil
		}
		for mounts[dir] == "" && dir != "/" {
			dir = path.Dir(dir)
		}
		dev := mounts[dir]
		major, minor, ok := strings.Cut(dev, ":")
		if !ok {
			return nil
		}
		a, err := strconv.ParseUint(major, 10, 32)
		if err != nil || a == 0 {
			return nil
		}
		if _, err := strconv.ParseUint(minor, 10, 32); err != nil {
			return nil
		}
		devices[dev] |= usage
	}
	result := make(diskCounters, len(devices))
	for dev, usage := range devices {
		b, err := read("/sys/dev/block/" + dev + "/stat")
		if err != nil {
			return nil
		}
		fields := strings.Fields(string(b))
		if len(fields) < 11 {
			return nil
		}
		reads, rerr := strconv.ParseUint(fields[2], 10, 64)
		writes, werr := strconv.ParseUint(fields[6], 10, 64)
		busy, berr := strconv.ParseUint(fields[9], 10, 64)
		if rerr != nil || werr != nil || berr != nil {
			return nil
		}
		if usage&diskRead == 0 {
			reads = 0
		}
		if usage&diskWrite == 0 {
			writes = 0
		}
		if reads > math.MaxUint64-writes {
			return nil
		}
		result[dev] = diskCounter{direction: usage, sectors: reads + writes, busyMillis: busy}
	}
	return result
}
