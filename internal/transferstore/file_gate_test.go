package transferstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// withFileGate replaces the file gate for one test with one of n tokens,
// whose calls run held first.
func withFileGate(t *testing.T, n int, held func()) {
	t.Helper()
	previous := files.Load()
	files.Store(&fileGate{tokens: make(chan struct{}, n), held: held})
	t.Cleanup(func() { files.Store(previous) })
}

func TestFileCallsAreAThirdOfTheThreadLimitWithinBounds(t *testing.T) {
	for threads, want := range map[int]int{0: 512, 100: 64, 192: 64, 512: 170, 1024: 341, 1500: 500, 1536: 512, 4096: 512, 6144: 512, 10000: 512} {
		if got := FileCallsFor(threads); got != want {
			t.Errorf("%d threads: %d file calls, want %d", threads, got, want)
		}
	}
}

// The Agent logs its file gate and thread limit when it starts, and warns of
// a thread limit low enough to stop transfers.
func TestFileCallsAreLoggedWithTheThreadLimit(t *testing.T) {
	previous := files.Load()
	defer files.Store(previous)
	for threads, want := range map[int][]string{
		0:    {"Local file calls: at most 512 at once; this process has no thread limit of its own"},
		4096: {"Local file calls: at most 512 at once, for a limit of 4096 threads on this process"},
		512: {"Local file calls: at most 170 at once, for a limit of 512 threads on this process",
			"Warning: this process may have only 512 threads; raise the service's task limit (TasksMax, or the container's pids limit) to at least 1024"},
	} {
		var lines []string
		configureFileCalls(threads, func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) })
		if strings.Join(lines, "\n") != strings.Join(want, "\n") {
			t.Errorf("%d threads: %q", threads, lines)
		}
		if size, _, _ := FileCalls(); size != FileCallsFor(threads) {
			t.Errorf("%d threads: a gate of %d", threads, size)
		}
	}
}

func TestThreadLimitFromCgroupOrSysctl(t *testing.T) {
	files := map[string]string{
		"/sys/fs/cgroup/system.slice/oss-transfer-agent.service/pids.max": "4096\n",
		"/sys/fs/cgroup/pids/system.slice/legacy.service/pids.max":        "512\n",
		"/sys/fs/cgroup/pids.max":                                         "max\n",
	}
	read := func(file string) (string, error) {
		if value, ok := files[file]; ok {
			return value, nil
		}
		return "", os.ErrNotExist
	}
	for procCgroup, want := range map[string]int{
		"0::/system.slice/oss-transfer-agent.service\n":                                            4096,
		"12:pids:/system.slice/legacy.service\n4:memory:/system.slice/legacy.service\n0::/other\n": 512,
		"0::/\n":                 0,
		"0::/missing.service\n":  0,
		"3:cpu,cpuacct:/a\n":     0,
		"":                       0,
		"garbage without fields": 0,
	} {
		if got := cgroupPidsMax(procCgroup, read); got != want {
			t.Errorf("%q: %d, want %d", procCgroup, got, want)
		}
	}
	sysctl := func(value uint32, err error) func(string) (uint32, error) {
		return func(string) (uint32, error) { return value, err }
	}
	if got := sysctlThreads(sysctl(6144, nil), "kern.num_taskthreads"); got != 6144 {
		t.Fatal(got)
	}
	if got := sysctlThreads(sysctl(0, errors.New("unknown sysctl")), "kern.threads.max_threads_per_proc"); got != 0 {
		t.Fatal(got)
	}
}

// Writes wait at the file gate: with two tokens and eight writes, two are
// inside and six wait, and a call that leaves lets exactly one more in.
func TestFileGateBoundsLocalWrites(t *testing.T) {
	var entries atomic.Int64
	release := make(chan struct{})
	withFileGate(t, 2, func() {
		entries.Add(1)
		<-release
	})
	store, err := NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	done := make(chan error, 8)
	for index := range 8 {
		go func() {
			_, err := store.Write(ctx, fmt.Sprintf("dir/object-%d", index), strings.NewReader("data"), WriteOptions{Size: 4, Overwrite: true})
			done <- err
		}()
	}
	await := func(want string, ok func() bool) {
		t.Helper()
		for !ok() {
			select {
			case <-ctx.Done():
				size, inside, waiting := FileCalls()
				t.Fatalf("%s: %d entries, gate %d, inside %d, waiting %d", want, entries.Load(), size, inside, waiting)
			case <-time.After(time.Millisecond):
			}
		}
	}
	await("two inside, six waiting", func() bool {
		size, inside, waiting := FileCalls()
		return entries.Load() == 2 && size == 2 && inside == 2 && waiting == 6
	})
	release <- struct{}{}
	await("a third entry", func() bool { return entries.Load() == 3 })
	// Both tokens are held again: no fourth call can enter.
	if _, inside, _ := FileCalls(); inside != 2 || entries.Load() != 3 {
		t.Fatal(inside, entries.Load())
	}
	close(release)
	for range 8 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

// The scan's lookups and directory reads, and a spooled upload part's
// create, writes, reads and removal, are all file calls.
func TestScansAndSpooledPartsUseTheFileGate(t *testing.T) {
	var calls atomic.Int64
	withFileGate(t, 2, func() { calls.Add(1) })
	directory := t.TempDir()
	for index := range 20 {
		if err := os.WriteFile(filepath.Join(directory, fmt.Sprintf("file-%02d", index)), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	store, err := NewLocal(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	found := 0
	if err := store.ScanPages(context.Background(), ListOptions{Limit: 1000}, func(page Page) error {
		found += len(page.Objects)
		return nil
	}); err != nil || found != 20 {
		t.Fatal(found, err)
	}
	// An open and a read of the directory, and a lookup of each file.
	if n := calls.Load(); n < 22 {
		t.Fatalf("the scan made %d file calls", n)
	}
	calls.Store(0)
	size := int64(maxMemoryPart + 1)
	body, err := readPart(io.LimitReader(repeatingReader('q'), size), size, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	written := calls.Load()
	if written < 2 {
		t.Fatalf("spooling made %d file calls", written)
	}
	read, err := io.Copy(io.Discard, body.reader)
	if err != nil || read != size || calls.Load() == written {
		t.Fatal(read, err, calls.Load(), written)
	}
	before := calls.Load()
	if err := body.close(); err != nil || calls.Load() < before+2 {
		t.Fatal(err, calls.Load()-before)
	}
}
