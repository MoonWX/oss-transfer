package master

import (
	"archive/zip"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MoonWX/oss-transfer/internal/agentservice"
	"github.com/MoonWX/oss-transfer/internal/execution"
	"github.com/MoonWX/oss-transfer/internal/objectfilter"
	"github.com/MoonWX/oss-transfer/internal/task"
	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

type reportTicket struct {
	parentID int64
	session  string
	expires  time.Time
}
type reportAPI struct {
	server  *Server
	mu      sync.Mutex
	tickets map[string]reportTicket
}

func installReportRoutes(s *Server) {
	a := &reportAPI{server: s, tickets: make(map[string]reportTicket)}
	s.mux.HandleFunc("GET /api/master/task-reports/{id}", s.adminOnly(a.download))
	s.mux.HandleFunc("GET /api/master/task-reports/{id}/download-ticket", s.adminOnly(a.issueTicket))
	s.mux.HandleFunc("POST /api/master/task-reports/{id}/download", a.consumeTicket)
	s.mux.HandleFunc("GET /api/master/local-transfers/report", s.adminOnly(a.downloadLocal))
}

func (a *reportAPI) exportable(w http.ResponseWriter, r *http.Request) (task.Parent, bool) {
	id, ok := taskPathID(w, r)
	if !ok {
		return task.Parent{}, false
	}
	p, err := a.server.tasks.repo.Get(id)
	if err != nil {
		if errors.Is(err, task.ErrNotFound) {
			fail(w, 404, "Task not found")
		} else {
			fail(w, 500, "Cannot read task")
		}
		return p, false
	}
	if p.Purged {
		fail(w, 404, "Task not found")
		return p, false
	}
	if !task.Ended(p.Status) {
		fail(w, 409, "任务尚未结束或仍在停止中，请完全停止后再导出报告")
		return p, false
	}
	return p, true
}

func (a *reportAPI) issueTicket(w http.ResponseWriter, r *http.Request) {
	p, ok := a.exportable(w, r)
	if !ok {
		return
	}
	value, err := randomToken()
	if err != nil {
		fail(w, 500, "Cannot create download ticket")
		return
	}
	a.mu.Lock()
	now := a.server.options.Now()
	for key, ticket := range a.tickets {
		if !now.Before(ticket.expires) {
			delete(a.tickets, key)
		}
	}
	if len(a.tickets) >= 2048 {
		a.mu.Unlock()
		fail(w, 429, "Too many unused download tickets")
		return
	}
	a.tickets[tokenKey(value)] = reportTicket{p.ID, bearer(r), now.Add(2 * time.Minute)}
	a.mu.Unlock()
	writeJSON(w, 200, map[string]any{"success": true, "data": map[string]string{"ticket": value}})
}

func (a *reportAPI) consumeTicket(w http.ResponseWriter, r *http.Request) {
	id, ok := taskPathID(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil {
		fail(w, 400, "Invalid download form")
		return
	}
	values := r.PostForm["ticket"]
	if len(values) != 1 || len(values[0]) != 43 {
		fail(w, 401, "Invalid or expired download ticket")
		return
	}
	a.mu.Lock()
	ticket, found := a.tickets[tokenKey(values[0])]
	delete(a.tickets, tokenKey(values[0]))
	a.mu.Unlock()
	if !found || ticket.parentID != id || !a.server.options.Now().Before(ticket.expires) {
		fail(w, 401, "Invalid or expired download ticket")
		return
	}
	// A ticket is subordinate to the original login session. Logging out or
	// changing the account password revokes even an unused download ticket.
	clone := r.Clone(r.Context())
	clone.Header.Set("Authorization", "Bearer "+ticket.session)
	user, valid, err := a.server.authenticated(clone)
	if err != nil {
		fail(w, 500, "Cannot validate download session")
		return
	}
	if !valid || user.Role != "admin" || user.MustChangePassword {
		fail(w, 401, "Sign in required")
		return
	}
	a.download(w, r)
}

func (a *reportAPI) download(w http.ResponseWriter, r *http.Request) {
	p, ok := a.exportable(w, r)
	if !ok {
		return
	}
	a.stream(w, r, []task.Parent{p}, fmt.Sprintf("task-%d-report.zip", p.ID))
}
func (a *reportAPI) downloadLocal(w http.ResponseWriter, r *http.Request) {
	all, truncated, err := a.server.allTaskParents()
	if err != nil {
		fail(w, 500, "Cannot read local tasks")
		return
	}
	if truncated {
		fail(w, 409, "Use single-task reports for this task history")
		return
	}
	parents := []task.Parent{}
	for _, p := range all {
		if !task.LocalDirection(p.Spec.Direction) || p.Deleted || p.Purged {
			continue
		}
		if !task.Ended(p.Status) {
			fail(w, 409, "Stop or finish all local transfers before exporting")
			return
		}
		parents = append(parents, p)
	}
	a.stream(w, r, parents, "local-transfer-report.zip")
}

func (a *reportAPI) stream(w http.ResponseWriter, r *http.Request, parents []task.Parent, filename string) {
	// Only an exception index is spooled on the Master. It contains metadata,
	// never source/target data, and is removed on completion or cancellation.
	exceptions, err := os.CreateTemp(a.server.options.DataDirectory, ".report-exceptions-*.csv")
	if err != nil {
		fail(w, 500, "Cannot prepare report")
		return
	}
	defer os.Remove(exceptions.Name())
	defer exceptions.Close()
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Cache-Control", "no-store")
	if err := a.server.writeTaskReport(r.Context(), w, exceptions, parents); err != nil {
		// Headers may already be sent. Reset the connection instead of appending
		// JSON to a ZIP or presenting a truncated transfer as successful.
		panic(http.ErrAbortHandler)
	}
}

var reportFileHeader = []string{"parentTaskId", "childTaskId", "direction", "logicalKey", "sourceS3Alias", "sourceBucket", "sourceKey", "sourcePath", "destinationS3Alias", "destinationBucket", "destinationKey", "destinationPath", "size", "node", "result", "reasonCode", "errorMessage", "discoveredAt", "completedAt", "ledgerObservedAt", "targetCommitted", "nodeId"}
var reportErrorHeader = []string{"parentTaskId", "childTaskId", "direction", "logicalKey", "size", "node", "reasonCode", "errorMessage", "timestamp", "nodeId"}
var reportSummaryHeader = []string{"rowType", "parentTaskId", "childTaskId", "direction", "node", "status", "sourceEndpoint", "destinationEndpoint", "sourcePrefix", "startKey", "endKey", "objectKey", "targetRelativePath", "dateAfter", "dateBefore", "overwrite", "conflictPolicy", "distributionMode", "scannedCount", "scannedBytes", "successCount", "successBytes", "skippedCount", "skippedBytes", "failedCount", "failedBytes", "createTime", "startTime", "endTime", "keyMappingMode", "keyMappingSourcePrefix", "keyMappingTargetPrefix", "keyMappingTargetKey", "requestLimitScope", "listQpsLimit", "headQpsLimit", "putQpsLimit", "bandwidthBitsPerSecond", "nodeId", "executionDurationMillis", "executionDurationEstimated", "executionDurationIncomplete", "sharedCheckSkipped"}

// reportReasonMeanings explains, in words, the codes the report files use:
// partialReasons in report-metadata.json and reasonCode in the CSV files.
var reportReasonMeanings = map[string]string{
	"SCAN_INCOMPLETE":             "Not every source object was listed.",
	"TASK_STOPPED":                "The task was stopped before every object was migrated.",
	"UNPROCESSED_OBJECTS":         "Some objects were not processed.",
	"NODE_REPORT_INCOMPLETE":      "Some object results could not be read from the execution nodes; those objects are reported as UNKNOWN.",
	"STATE_CHANGED_DURING_EXPORT": "The task changed during the export; export the report again.",
	"COUNTS_DO_NOT_RECONCILE":     "The object rows do not add up to the task's success, skip and failure totals.",
	"TASK_ERROR":                  "The task recorded an error.",
	"LEDGER_UNAVAILABLE":          "The object's result could not be read from its execution node, so its outcome is unknown.",
	"NOT_COMPLETED":               "The object was not processed before the task ended or stopped.",
	"TRANSFER_FAILED":             "The object could not be migrated; errorMessage has the cause.",
	"DESTINATION_EXISTS":          "The object was skipped by the task's conflict policy.",
	"SOURCE_DELETED":              "The source object was deleted after it was listed, so there was nothing to migrate and it was skipped.",
	"SOURCE_CHANGED":              "The source object changed after it was listed; retrying the failed objects migrates its current version.",
	"SOURCE_REFRESHED":            "The source object changed after it was listed; a retry migrated its current version, so its size can differ from the listed one.",
	"SOURCE_MISSING":              "An object recorded by the imported V4.0.x task was not found at the source.",
	"LEGACY_REPROCESSED":          "The imported V4.0.x task had not migrated the object, so it was migrated again.",
}

type reportCoverage struct {
	Filters              []objectfilter.Rule `json:"filters,omitempty"`
	LegacyHistorical     bool                `json:"legacyHistorical,omitempty"`
	LegacyOriginalStatus string              `json:"legacyOriginalStatus,omitempty"`
	ParentTaskID         int64               `json:"parentTaskId"`
	Complete             bool                `json:"complete"`
	Status               string              `json:"status"`
	ScanComplete         bool                `json:"scanComplete"`
	Stable               bool                `json:"stableSnapshot"`
	CountsReconciled     bool                `json:"countsReconciled"`
	FileRows             int64               `json:"fileRows"`
	ResultCounts         map[string]int64    `json:"resultCounts"`
	ResultBytes          map[string]int64    `json:"resultBytes"`
	PartialReasons       []string            `json:"partialReasons"`
	NodeIssues           map[string]string   `json:"nodeIssues"`
	// SharedCheckSkipped does not make a report incomplete: the report is
	// complete about what the nodes did, but not about which storage they saw.
	SharedCheckSkipped bool `json:"sharedCheckSkipped,omitempty"`
}

const sharedCheckSkippedMeaning = "The shared directory check was skipped at the operator's request, so some or all of the execution nodes were not verified to see the same storage: every node when the skip was chosen at creation, and the added nodes when it was chosen while adding nodes. If they did not, an upload can miss files or read them from different copies, and a download leaves the files split across separate directories with none of them complete; every row can still report success."

func newCoverage(p task.Parent) reportCoverage {
	return reportCoverage{Filters: p.Spec.Filters, SharedCheckSkipped: p.Spec.SharedCheckSkipped, ParentTaskID: p.ID, Status: p.Status, ScanComplete: p.ScanComplete, Stable: true, ResultCounts: map[string]int64{"SUCCESS": 0, "SKIPPED": 0, "FAILED": 0, "UNPROCESSED": 0, "UNKNOWN": 0}, ResultBytes: map[string]int64{}, PartialReasons: []string{}, NodeIssues: map[string]string{}}
}

// reportIssueTimestamps explains the timestamp column of exception-details.csv
// for rows that are not object results.
const reportIssueTimestamps = "In exception-details.csv, a TASK_ERROR row has no timestamp because the time of a task error is not recorded, and a NODE_REPORT_INCOMPLETE row carries the export time, when its node could not be read."

func csvValue(value any) string {
	if value == nil {
		return ""
	}
	switch v := value.(type) {
	case time.Time:
		if v.IsZero() {
			return ""
		}
		return v.UTC().Format(time.RFC3339Nano)
	case *time.Time:
		if v == nil {
			return ""
		}
		return csvValue(*v)
	case string:
		if len(v) > 0 && strings.ContainsRune("'=+-@\t\r\n", rune(v[0])) {
			return "'" + v
		}
		return v
	default:
		return fmt.Sprint(value)
	}
}
func reportCSV(writer *csv.Writer, values ...any) error {
	row := make([]string, len(values))
	for i, v := range values {
		row[i] = csvValue(v)
	}
	return writer.Write(row)
}
func reportWriter(zipper *zip.Writer, name string, generated time.Time) (*csv.Writer, error) {
	entry, err := reportEntry(zipper, name, generated)
	if err != nil {
		return nil, err
	}
	writer := csv.NewWriter(entry)
	writer.UseCRLF = true
	return writer, nil
}

// reportEntry adds a ZIP entry dated at the export time; without it entries
// show 1979/1980 dates.
func reportEntry(zipper *zip.Writer, name string, generated time.Time) (io.Writer, error) {
	return zipper.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: generated})
}
func flushReport(writer *csv.Writer) error { writer.Flush(); return writer.Error() }
func reportEndpoint(ep execution.Endpoint) string {
	if ep.Kind == "LOCAL" {
		return "LOCAL:" + ep.Root
	}
	return "OSS:" + ep.Ref + "/" + ep.Bucket
}

func reportRequestLimits(limits *execution.RequestLimits) []any {
	if limits == nil {
		return []any{"", "", "", "", ""}
	}
	scope := limits.Scope
	if scope == "" {
		scope = "CLUSTER"
	}
	decimal := func(value float64) string { return strconv.FormatFloat(value, 'f', -1, 64) }
	return []any{scope, decimal(limits.ListQPS), decimal(limits.HeadQPS), decimal(limits.PutQPS), decimal(limits.BandwidthBitsPerSecond)}
}

func reportNodeLabel(id, address string, sets ...nodeDisplaySet) string {
	if address == "" {
		return ""
	}
	if len(sets) > 0 {
		return sets[0].lookup(id, address).DisplayLabel
	}
	return makeNodeDisplay(address, "", "", nodeRuntimeInfo{}).DisplayLabel
}

func summaryCSV(writer *csv.Writer, p task.Parent, c *task.Child, sets ...nodeDisplaySet) error {
	rowType, childID, node, status := "TASK", "", "", p.Status
	nodeID := ""
	src, dst := p.Spec.Source, p.Spec.Destination
	counters := p.Counters
	scanned, scannedBytes := max(p.ScannedObjects, p.DispatchedObjects), max(p.ScannedBytes, p.DispatchedBytes, p.Counters.TotalBytes)
	created := any(p.CreatedAt)
	started, finished := any(p.StartedAt), any(p.FinishedAt)
	timing := p.ExecutionTime()
	if c != nil {
		rowType, childID, node, status = "CHILD_TASK", c.Job.ChildID, reportNodeLabel(c.Node.ID, c.Node.Address, sets...), "PENDING"
		nodeID = c.Node.Address
		src, dst = c.Job.Source, c.Job.Destination
		counters = execution.Counters{}
		scanned = int64(len(c.Job.Items))
		scannedBytes = 0
		for _, item := range c.Job.Items {
			scannedBytes += item.Source.Size
		}
		created, started, finished = nil, nil, nil
		timing = execution.ActiveTime{}
		if c.Record != nil {
			status = string(c.Record.Status)
			counters = c.Record.Counters
			scannedBytes = max(scannedBytes, counters.TotalBytes)
			created, started, finished = c.Record.CreatedAt, c.Record.StartedAt, c.Record.FinishedAt
			timing = c.Record.ExecutionTime()
		}
	}
	targetRelative := ""
	if p.Spec.Direction == "OSS_TO_LOCAL" {
		targetRelative = p.Spec.TargetKey
	}
	values := []any{rowType, p.ID, childID, p.Spec.Direction, node, status, reportEndpoint(src), reportEndpoint(dst), p.Spec.Prefix, p.Spec.StartKey, p.Spec.EndKey, p.Spec.ObjectKey, targetRelative, p.Spec.ModifiedFrom, p.Spec.ModifiedUntil, p.Spec.ConflictPolicy == "OVERWRITE", p.Spec.ConflictPolicy, p.Spec.DistributionMode, scanned, scannedBytes, counters.Succeeded, counters.SucceededBytes, counters.Skipped, counters.SkippedBytes, counters.Failed, counters.FailedBytes, created, started, finished, p.Spec.MappingMode, p.Spec.ReplaceSourcePrefix, p.Spec.TargetPrefix, p.Spec.TargetKey}
	values = append(values, reportRequestLimits(p.Spec.RequestLimits)...)
	return reportCSV(writer, append(values, nodeID, timing.Duration(time.Now()).Milliseconds(), timing.Estimated, timing.Incomplete, p.Spec.SharedCheckSkipped)...)
}

func (s *Server) walkReportChildren(ctx context.Context, p task.Parent, visit func(task.Child) error) error {
	after := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		children, err := s.tasks.repo.Children(p.ID, after, 128)
		if err != nil {
			return err
		}
		for _, child := range children {
			if err := visit(child); err != nil {
				return err
			}
			after = child.Job.Number
		}
		if len(children) < 128 {
			return nil
		}
	}
}

// walkNativeResults is shared by reports and recovery. The failure summary
// samples one child, whereas this reads the final ledger of every child.
func (s *Server) walkNativeResults(ctx context.Context, p task.Parent, online map[string]string,
	visit func(task.Child, execution.Item, execution.ItemResult, string, string, time.Time) error) (reportCoverage, error) {
	coverage := newCoverage(p)
	// unreachable holds the nodes whose later children are not requested:
	// the Agent is offline or did not answer. An Agent that answered for one
	// child (for example, refused that child's ledger) is still asked for the
	// others, so one bad child cannot turn a whole node's results UNKNOWN.
	// Only a node that holds a child of this task is a node issue: an
	// offline or removed node without children leaves no result unread.
	unreachable := map[string]string{}
	// resolvedDelta is what source pins add to the dispatched sizes: the
	// whole size of an inventory key resolved after discovery (dispatched
	// with size 0), and the size difference of a source refreshed on a
	// retry after it changed. It is counted from the rows themselves.
	var resolvedDelta int64
	addResolved := func(item execution.Item, result execution.ItemResult) {
		if result.ResolvedSource != nil {
			resolvedDelta += result.ResolvedSource.Size - item.Source.Size
		}
	}
	err := s.walkReportChildren(ctx, p, func(child task.Child) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		resolved := map[string]*transferstore.Object{}
		if child.Record != nil {
			for _, result := range child.Record.Results {
				if result.ResolvedSource != nil {
					resolved[result.ID] = result.ResolvedSource
				}
			}
		}
		items, observed, readErr := s.reportChild(ctx, p, child, online, unreachable)
		if readErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if _, found := coverage.NodeIssues[child.Node.Address]; !found {
				coverage.NodeIssues[child.Node.Address] = readErr.Error()
			}
			var agentErr *AgentError
			if !errors.As(readErr, &agentErr) {
				unreachable[child.Node.Address] = readErr.Error()
			}
			for _, item := range child.Job.Items {
				message := "The object result could not be read from its execution node: " + readErr.Error()
				if err := visit(child, item, execution.ItemResult{ID: item.ID, Error: message, ResolvedSource: resolved[item.ID]}, "UNKNOWN", "LEDGER_UNAVAILABLE", time.Time{}); err != nil {
					return err
				}
				coverage.FileRows++
				coverage.ResultCounts["UNKNOWN"]++
				coverage.ResultBytes["UNKNOWN"] += execution.EffectiveSource(item, execution.ItemResult{ResolvedSource: resolved[item.ID]}).Size
				addResolved(item, execution.ItemResult{ResolvedSource: resolved[item.ID]})
			}
			return nil
		}
		for _, entry := range items {
			result, reason := string(entry.Result.Status), ""
			switch entry.Result.Status {
			case execution.ItemPending:
				result = "UNPROCESSED"
				reason = "NOT_COMPLETED"
			case execution.ItemFailed:
				reason = "TRANSFER_FAILED"
			case execution.ItemSkipped:
				// The object's own reason (fileCSV appends it) says why
				// it was skipped when not because the target existed.
				if entry.Result.Reconciliation != execution.ReasonSourceDeleted {
					reason = "DESTINATION_EXISTS"
				}
			}
			if err := visit(child, entry.Item, entry.Result, result, reason, observed); err != nil {
				return err
			}
			coverage.FileRows++
			coverage.ResultCounts[result]++
			coverage.ResultBytes[result] += execution.EffectiveSource(entry.Item, entry.Result).Size
			addResolved(entry.Item, entry.Result)
		}
		return nil
	})
	if err != nil {
		return coverage, err
	}
	current, err := s.tasks.repo.Get(p.ID)
	if err != nil {
		return coverage, err
	}
	coverage.Stable = current.Generation == p.Generation && current.Status == p.Status && current.Deleted == p.Deleted && current.Purged == p.Purged && current.ChildCount == p.ChildCount && current.ScanComplete == p.ScanComplete && current.Counters == p.Counters
	coverage.CountsReconciled = coverage.ResultCounts["UNKNOWN"] == 0 && coverage.FileRows == p.DispatchedObjects && coverage.ResultCounts["SUCCESS"] == p.Counters.Succeeded && coverage.ResultCounts["SKIPPED"] == p.Counters.Skipped && coverage.ResultCounts["FAILED"] == p.Counters.Failed && coverage.ResultBytes["SUCCESS"] == p.Counters.SucceededBytes && coverage.ResultBytes["SKIPPED"] == p.Counters.SkippedBytes && coverage.ResultBytes["FAILED"] == p.Counters.FailedBytes
	var fileBytes int64
	for _, bytes := range coverage.ResultBytes {
		fileBytes += bytes
	}
	coverage.CountsReconciled = coverage.CountsReconciled && fileBytes == p.DispatchedBytes+resolvedDelta && (!p.ScanComplete || (coverage.FileRows == p.ScannedObjects && fileBytes == p.ScannedBytes+resolvedDelta))
	if !p.ScanComplete {
		coverage.PartialReasons = append(coverage.PartialReasons, "SCAN_INCOMPLETE")
	}
	if p.Status == "STOPPED" {
		coverage.PartialReasons = append(coverage.PartialReasons, "TASK_STOPPED")
	}
	if coverage.ResultCounts["UNPROCESSED"] > 0 {
		coverage.PartialReasons = append(coverage.PartialReasons, "UNPROCESSED_OBJECTS")
	}
	if len(coverage.NodeIssues) > 0 {
		coverage.PartialReasons = append(coverage.PartialReasons, "NODE_REPORT_INCOMPLETE")
	}
	if !coverage.Stable {
		coverage.PartialReasons = append(coverage.PartialReasons, "STATE_CHANGED_DURING_EXPORT")
	}
	if !coverage.CountsReconciled {
		coverage.PartialReasons = append(coverage.PartialReasons, "COUNTS_DO_NOT_RECONCILE")
	}
	if p.Error != "" {
		coverage.PartialReasons = append(coverage.PartialReasons, "TASK_ERROR")
	}
	coverage.Complete = len(coverage.PartialReasons) == 0
	return coverage, nil
}

func (s *Server) writeTaskReport(ctx context.Context, output io.Writer, exceptions *os.File, parents []task.Parent) error {
	displays := s.nodeDisplaySnapshot()
	reportNodes := map[string]NodeDisplay{}
	for _, parent := range parents {
		for _, node := range parent.Spec.Nodes {
			reportNodes[node.Address] = displays.lookup(node.ID, node.Address)
		}
	}
	zipper := zip.NewWriter(output)
	generated := s.options.Now().UTC()
	summary, err := reportWriter(zipper, "task-summary.csv", generated)
	if err != nil {
		return err
	}
	if err := summary.Write(reportSummaryHeader); err != nil {
		return err
	}
	for _, p := range parents {
		if err := summaryCSV(summary, p, nil, displays); err != nil {
			return err
		}
		if task.Historical(p) {
			if err := s.walkLegacyChildren(ctx, p, func(c task.LegacyChild) error {
				reportNodes[c.Node] = displays.lookup("", c.Node)
				return legacySummaryCSV(summary, p, c, displays)
			}); err != nil {
				return err
			}
			continue
		}
		if err := s.walkReportChildren(ctx, p, func(c task.Child) error {
			reportNodes[c.Node.Address] = displays.lookup(c.Node.ID, c.Node.Address)
			return summaryCSV(summary, p, &c, displays)
		}); err != nil {
			return err
		}
	}
	if err := flushReport(summary); err != nil {
		return err
	}
	files, err := reportWriter(zipper, "file-results.csv", generated)
	if err != nil {
		return err
	}
	if err := files.Write(reportFileHeader); err != nil {
		return err
	}
	issues := csv.NewWriter(exceptions)
	issues.UseCRLF = true
	if err := issues.Write(reportErrorHeader); err != nil {
		return err
	}
	onlineMembers, err := s.onlineAgents()
	if err != nil {
		return err
	}
	online := map[string]string{}
	for _, member := range onlineMembers {
		online[member.ID] = member.EnrollmentID
	}
	coverages := make([]reportCoverage, 0, len(parents))
	for _, p := range parents {
		if task.Historical(p) {
			coverage, err := s.writeLegacyReport(ctx, p, files, issues, displays)
			if err != nil {
				return err
			}
			coverages = append(coverages, coverage)
			continue
		}
		coverage, err := s.walkNativeResults(ctx, p, online, func(child task.Child, item execution.Item, result execution.ItemResult, status, reason string, observed time.Time) error {
			return fileCSV(files, issues, p, child, item, result, status, reason, observed, displays)
		})
		if err != nil {
			return err
		}
		if p.Error != "" {
			// The task does not record when its error happened. An export
			// time here would read as the time of the error.
			if err := reportCSV(issues, p.ID, "", p.Spec.Direction, "", "", "", "TASK_ERROR", p.Error, nil, ""); err != nil {
				return err
			}
		}
		for node, message := range coverage.NodeIssues {
			if err := reportCSV(issues, p.ID, "", p.Spec.Direction, "", "", reportNodeLabel("", node, displays), "NODE_REPORT_INCOMPLETE", message, s.options.Now(), node); err != nil {
				return err
			}
		}
		coverages = append(coverages, coverage)
	}
	if err := flushReport(files); err != nil {
		return err
	}
	if err := flushReport(issues); err != nil {
		return err
	}
	if _, err := exceptions.Seek(0, io.SeekStart); err != nil {
		return err
	}
	entry, err := reportEntry(zipper, "exception-details.csv", generated)
	if err != nil {
		return err
	}
	if _, err := io.Copy(entry, exceptions); err != nil {
		return err
	}
	complete := true
	unreachable := map[string]bool{}
	for _, coverage := range coverages {
		complete = complete && coverage.Complete
		for node := range coverage.NodeIssues {
			unreachable[node] = true
		}
	}
	unreachableNodes := make([]string, 0, len(unreachable))
	for node := range unreachable {
		unreachableNodes = append(unreachableNodes, node)
	}
	sort.Strings(unreachableNodes)
	metadata := map[string]any{"schemaVersion": 4, "nodeDisplays": reportNodes, "generatedAt": generated, "complete": complete, "contentVerified": false, "tasks": coverages, "unreachableNodes": unreachableNodes, "completenessMeaning": "Complete covers the task's discovered objects, not an independent inventory or checksum verification.", "timestampMeaning": "ledgerObservedAt is the child ledger update time. Per-object discovery and completion timestamps are not recorded. " + reportIssueTimestamps, "reasonCodeMeaning": reportReasonMeanings, "csvStringEscaping": "Strings starting with apostrophe, =, +, -, @, TAB, CR or LF gain one leading apostrophe. Remove that added apostrophe after CSV parsing to recover the original value."}
	for _, coverage := range coverages {
		if coverage.LegacyHistorical {
			metadata["containsLegacyHistory"] = true
			metadata["timestampMeaning"] = "Legacy rows retain recorded discovery/completion timestamps when available. Native Go rows use ledgerObservedAt. Empty fields were not recorded. " + reportIssueTimestamps
			metadata["legacyContentMeaning"] = "V4.0.x object results are retained historical records. Their source and destination contents have not been reverified by this export."
			break
		}
	}
	for _, coverage := range coverages {
		if coverage.SharedCheckSkipped {
			metadata["sharedCheckSkipped"] = true
			metadata["sharedCheckSkippedMeaning"] = sharedCheckSkippedMeaning
			break
		}
	}
	if len(coverages) == 1 {
		c := coverages[0]
		metadata["parentTaskId"] = c.ParentTaskID
		metadata["resultCounts"] = c.ResultCounts
		metadata["resultBytes"] = c.ResultBytes
		metadata["partialReasons"] = c.PartialReasons
		metadata["fileRows"] = c.FileRows
		metadata["scanComplete"] = c.ScanComplete
		metadata["stableSnapshot"] = c.Stable
		metadata["countsReconciled"] = c.CountsReconciled
	}
	entry, err = reportEntry(zipper, "report-metadata.json", generated)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(entry)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(metadata); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return zipper.Close()
}

func (s *Server) reportChild(ctx context.Context, p task.Parent, child task.Child, online map[string]string, unreachable map[string]string) ([]agentservice.ReportItem, time.Time, error) {
	if previous := unreachable[child.Node.Address]; previous != "" {
		return nil, time.Time{}, errors.New(previous)
	}
	if online[child.Node.ID] != child.Node.EnrollmentID {
		return nil, time.Time{}, errors.New("execution Agent is unavailable in its recorded enrollment")
	}
	page, job, err := s.reportChildPage(ctx, p, child)
	if err != nil {
		return nil, time.Time{}, err
	}
	if page.Status != execution.Completed && page.Status != execution.Failed && page.Status != execution.PartialFailed && page.Status != execution.Stopped {
		return nil, time.Time{}, errors.New("Agent child is not ended")
	}
	for index, entry := range page.Items {
		if !reflect.DeepEqual(entry.Item, child.Job.Items[index]) || entry.Result.ID != entry.Item.ID {
			return nil, time.Time{}, errors.New("Agent returned an unrelated object result")
		}
		switch entry.Result.Status {
		case execution.ItemSucceeded, execution.ItemSkipped, execution.ItemFailed, execution.ItemPending:
		default:
			return nil, time.Time{}, errors.New("Agent returned an unknown object status")
		}
	}
	record := execution.Record{Job: job}
	for _, entry := range page.Items {
		record.Results = append(record.Results, entry.Result)
	}
	if err := record.ValidateResolvedSources(p.Spec.InventoryID != "", child.Record); err != nil {
		return nil, time.Time{}, err
	}
	return page.Items, page.ObservedAt, nil
}

// reportChildGenerations lists the generations whose Agent ledger may hold a
// child's final results, most recent first. A child keeps the generation it
// last ran in: resuming a stopped task or retrying failed objects readmits
// only unfinished children at the new generation, so a child that completed
// earlier keeps its older generation and ledger. A child that was readmitted
// but stopped again before its Agent accepted it still has its ledger at the
// generation of its last observed record.
func reportChildGenerations(p task.Parent, child task.Child) []uint64 {
	var generations []uint64
	for _, generation := range []uint64{child.Job.Generation, recordGeneration(child)} {
		if generation == 0 || generation > p.Generation || (len(generations) > 0 && generations[0] == generation) {
			continue
		}
		generations = append(generations, generation)
	}
	return generations
}

func recordGeneration(child task.Child) uint64 {
	if child.Record == nil {
		return 0
	}
	return child.Record.Job.Generation
}

func staleLedgerGeneration(err error) bool {
	var agentErr *AgentError
	return errors.As(err, &agentErr) && agentErr.Status == http.StatusConflict && agentErr.Message == execution.ErrGeneration.Error()
}

// reportChildPage reads a child's whole ledger at the generation it ran in and
// returns it with the job it describes.
func (s *Server) reportChildPage(ctx context.Context, p task.Parent, child task.Child) (agentservice.ReportPage, execution.Job, error) {
	generations := reportChildGenerations(p, child)
	if len(generations) == 0 {
		return agentservice.ReportPage{}, execution.Job{}, errors.New("child ledger generation is not valid for this task")
	}
	var firstErr error
	for _, generation := range generations {
		job := child.Job
		job.Generation = generation
		page, err := s.reportChildPageAt(ctx, p, job, child.Node)
		if err == nil {
			return page, job, nil
		}
		if firstErr == nil {
			firstErr = err
		}
		if !staleLedgerGeneration(err) {
			break
		}
	}
	return agentservice.ReportPage{}, execution.Job{}, firstErr
}

func (s *Server) reportChildPageAt(ctx context.Context, p task.Parent, job execution.Job, node task.Node) (agentservice.ReportPage, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var page agentservice.ReportPage
	err := s.agentCall(ctx, nodeSession(node), "report_page", false, agentservice.ReportRequest{ParentID: p.ID, Generation: job.Generation, ChildID: job.ChildID, Limit: 128}, &page)
	if err != nil {
		return page, err
	}
	if page.ParentID != p.ID || page.Generation != job.Generation || page.ChildID != job.ChildID || page.JobDigest != agentservice.ReportJobDigest(job) || page.Total != len(job.Items) || page.Offset != 0 || !page.Done || page.NextOffset != len(job.Items) || len(page.Items) != len(job.Items) {
		return page, errors.New("Agent returned a different or incomplete child ledger")
	}
	return page, nil
}

func fileCSV(files, issues *csv.Writer, p task.Parent, child task.Child, item execution.Item, result execution.ItemResult, status, reason string, observed time.Time, sets ...nodeDisplaySet) error {
	item.Source = execution.EffectiveSource(item, result)
	if result.Reconciliation != "" {
		if reason != "" {
			reason += ";"
		}
		reason += result.Reconciliation
	}
	src, dst := child.Job.Source, child.Job.Destination
	sourceKey, sourcePath, destinationKey, destinationPath := item.Source.Key, "", item.DestinationKey, ""
	if src.Kind == "LOCAL" {
		sourcePath = joinAgentPath(src.Root, sourceKey)
		sourceKey = ""
	}
	if dst.Kind == "LOCAL" {
		destinationPath = joinAgentPath(dst.Root, destinationKey)
		destinationKey = ""
	}
	if err := reportCSV(files, p.ID, child.Job.ChildID, p.Spec.Direction, item.Source.Key, src.Ref, src.Bucket, sourceKey, sourcePath, dst.Ref, dst.Bucket, destinationKey, destinationPath, item.Source.Size, reportNodeLabel(child.Node.ID, child.Node.Address, sets...), status, reason, result.Error, nil, nil, observed, strconv.FormatBool(result.TargetCommitted), child.Node.Address); err != nil {
		return err
	}
	if status == "FAILED" || status == "UNKNOWN" {
		return reportCSV(issues, p.ID, child.Job.ChildID, p.Spec.Direction, item.Source.Key, item.Source.Size, reportNodeLabel(child.Node.ID, child.Node.Address, sets...), reason, result.Error, observed, child.Node.Address)
	}
	return nil
}
