package master

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/inventory"
	"github.com/MoonWX/oss-transfer/internal/task"
)

const maxRecoveryTasks = 128

var (
	errRecoverySelection  = errors.New("Select 1 to 128 distinct ended, one-time tasks with object storage sources")
	errRecoveryStale      = errors.New("Task results or destinations changed. Preview the allocation again")
	errRecoveryIncomplete = errors.New("Some results cannot be verified. Export the list and check its summary")
	errRecoverySize       = errors.New("This selection is too large to create at once. Export the list or select fewer tasks")
	errRecoveryPath       = errors.New("Some object names cannot be used as local paths. Choose a bucket or export the list")
	errRecoveryTarget     = errors.New("Check the recovery destinations and size limits")
	errRecoveryCollision  = errors.New("Several objects would use the same destination path. Choose separate directories or buckets")
)

type recoveryFile struct {
	SourceKey      string `json:"sourceKey"`
	DestinationKey string `json:"destinationKey"`
	Size           int64  `json:"size"`
	Result         string `json:"result"`
	Reason         string `json:"reasonCode,omitempty"`
	Review         string `json:"review,omitempty"`
}

type recoverySummary struct {
	ID               int64            `json:"taskId"`
	Alias            string           `json:"sourceS3Alias"`
	Bucket           string           `json:"sourceBucket"`
	Prefix           string           `json:"sourcePrefix,omitempty"`
	ResultCounts     map[string]int64 `json:"resultCounts"`
	Files            int64            `json:"files"`
	Bytes            int64            `json:"bytes"`
	Review           int64            `json:"review"`
	PartialReasons   []string         `json:"partialReasons"`
	ScanComplete     bool             `json:"scanComplete"`
	CountsReconciled bool             `json:"countsReconciled"`
}

func (s *Server) recoverySources(ids []int64) ([]task.Parent, map[string]string, error) {
	if len(ids) == 0 || len(ids) > maxRecoveryTasks {
		return nil, nil, errRecoverySelection
	}
	parents := make([]task.Parent, 0, len(ids))
	seen := map[int64]bool{}
	for _, id := range ids {
		if id <= 0 || seen[id] {
			return nil, nil, errRecoverySelection
		}
		seen[id] = true
		p, err := s.tasks.repo.Get(id)
		if err != nil || p.Purged || p.Deleted || !task.Ended(p.Status) || p.Spec.Source.Kind != "S3" || p.Legacy != nil || p.Sync != nil || p.Spec.Sync != nil {
			return nil, nil, errRecoverySelection
		}
		parents = append(parents, p)
	}
	members, err := s.onlineAgents()
	if err != nil {
		return nil, nil, err
	}
	online := make(map[string]string, len(members))
	for _, m := range members {
		online[m.ID] = m.EnrollmentID
	}
	return parents, online, nil
}

// Even a failed item may have published the target just before its durability
// check failed. Keep it visible for review, never enqueue it automatically.
func (s *Server) recoveryFiles(ctx context.Context, p task.Parent, online map[string]string, visit func(recoveryFile) error) (recoverySummary, error) {
	sum := recoverySummary{ID: p.ID, Alias: p.Spec.Source.Ref, Bucket: p.Spec.Source.Bucket}
	coverage, err := s.walkNativeResults(ctx, p, online, func(_ task.Child, item execution.Item, result execution.ItemResult, status, reason string, _ time.Time) error {
		if status == "SUCCESS" || status == "SKIPPED" {
			return nil
		}
		src := execution.EffectiveSource(item, result)
		f := recoveryFile{SourceKey: src.Key, DestinationKey: item.DestinationKey, Size: src.Size, Result: status, Reason: reason}
		dest, e := p.Spec.KeyMapping().Target(src.Key)
		switch {
		case status != "FAILED" && status != "UNPROCESSED":
			f.Review = "UNKNOWN"
		case result.TargetCommitted:
			f.Review = "TARGET_COMMITTED"
		case inventory.ValidateKey(src.Key) != nil || strings.TrimSpace(src.Key) == "":
			f.Review = "UNSUPPORTED_KEY"
		case e != nil || dest != item.DestinationKey || src.Size < 0:
			f.Review = "CHECK_MAPPING"
		}
		if f.Review != "" {
			sum.Review++
		} else {
			sum.Files++
			sum.Bytes += src.Size
		}
		return visit(f)
	})
	if err != nil {
		return sum, err
	}
	if !coverage.Stable {
		return sum, errRecoveryStale
	}
	sum.ResultCounts = coverage.ResultCounts
	sum.Prefix = p.Spec.Prefix
	sum.PartialReasons = coverage.PartialReasons
	sum.ScanComplete = coverage.ScanComplete
	sum.CountsReconciled = coverage.CountsReconciled
	return sum, nil
}

// Stream rows to the ZIP and spool just the two supplementary lists. Avoid
// retaining all file names or the original reports in memory on large tasks.
func (s *Server) exportRecoveryTask(ctx context.Context, z *zip.Writer, p task.Parent, online map[string]string) (recoverySummary, error) {
	dir := fmt.Sprintf("task-%d/", p.ID)
	var zero recoverySummary
	items, err := z.Create(dir + "items.jsonl")
	if err != nil {
		return zero, err
	}
	ready := json.NewEncoder(items)
	keys, err := os.CreateTemp("", "oss-recovery-keys-*")
	if err != nil {
		return zero, err
	}
	defer os.Remove(keys.Name())
	defer keys.Close()
	kw := bufio.NewWriter(keys)
	review, err := os.CreateTemp("", "oss-recovery-review-*")
	if err != nil {
		return zero, err
	}
	defer os.Remove(review.Name())
	defer review.Close()
	rw := bufio.NewWriter(review)
	check := json.NewEncoder(rw)
	sum, err := s.recoveryFiles(ctx, p, online, func(f recoveryFile) error {
		if f.Review != "" {
			return check.Encode(f)
		}
		if _, err := kw.WriteString(f.SourceKey + "\n"); err != nil {
			return err
		}
		return ready.Encode(f)
	})
	if err != nil {
		return zero, err
	}
	for _, item := range []struct {
		file   *os.File
		buffer *bufio.Writer
		name   string
		count  int64
	}{
		{keys, kw, "source-keys.incr", sum.Files},
		{review, rw, "review.jsonl", sum.Review},
	} {
		if item.count == 0 {
			continue
		}
		if err = item.buffer.Flush(); err != nil {
			return zero, err
		}
		if _, err = item.file.Seek(0, io.SeekStart); err != nil {
			return zero, err
		}
		w, err := z.Create(dir + item.name)
		if err != nil {
			return zero, err
		}
		if _, err = io.Copy(w, item.file); err != nil {
			return zero, err
		}
	}
	return sum, nil
}

func (s *Server) exportRecoveryHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TaskIDs []int64 `json:"taskIds"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	parents, online, err := s.recoverySources(req.TaskIDs)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	// Don't send a 200 or advertise a complete list before validating the last
	// selected task. Finished archives are private to this request.
	tmp, err := os.CreateTemp("", "oss-recovery-export-*.zip")
	if err != nil {
		fail(w, 500, "Cannot prepare the recovery list")
		return
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	z := zip.NewWriter(tmp)
	sums := make([]recoverySummary, 0, len(parents))
	var count, review int64
	incomplete := false
	for _, p := range parents {
		sum, e := s.exportRecoveryTask(r.Context(), z, p, online)
		if e != nil {
			if errors.Is(e, errRecoveryStale) {
				fail(w, 409, e.Error())
			} else {
				fail(w, 500, "Cannot prepare the recovery list")
			}
			return
		}
		count += sum.Files
		review += sum.Review
		incomplete = incomplete || !sum.CountsReconciled || !sum.ScanComplete
		sums = append(sums, sum)
	}
	index, err := z.Create("summary.json")
	if err == nil {
		err = json.NewEncoder(index).Encode(map[string]any{"tasks": sums, "files": count, "review": review, "incomplete": incomplete})
	}
	if err != nil || z.Close() != nil {
		fail(w, 500, "Cannot prepare the recovery list")
		return
	}
	size, err := tmp.Seek(0, io.SeekCurrent)
	if err != nil {
		fail(w, 500, "Cannot prepare the recovery list")
		return
	}
	if _, err = tmp.Seek(0, io.SeekStart); err != nil {
		fail(w, 500, "Cannot prepare the recovery list")
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="unfinished.zip"`)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.Header().Set("X-Recovery-Files", strconv.FormatInt(count, 10))
	w.Header().Set("X-Recovery-Review", strconv.FormatInt(review, 10))
	w.Header().Set("X-Recovery-Incomplete", strconv.FormatBool(incomplete))
	if _, err = io.Copy(w, tmp); err != nil {
		panic(http.ErrAbortHandler)
	}
}
