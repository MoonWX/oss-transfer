package main

import (
	"fmt"
	"io"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"
)

// The Master estimates from net progress, not from gross throughput. Never
// invent an ETA from a stale rate, an incomplete scan or an idle subscription.
func compactTaskRates(out io.Writer, task map[string]interface{}) (speed, eta string) {
	speed, eta = "—", "—"
	if getString(task, "status") != "RUNNING" || taskCleanup(task) != nil {
		return
	}
	switch getString(task, "liveProgress") {
	case "PARTIAL", "STALE":
		return
	}
	speed = cliTaskSpeed(task, "currentSpeedBytesPerSecond")
	rate, _ := cliFinite(task["currentSpeedBytesPerSecond"])
	if rate > 0 && rate < 1 {
		speed = "<1 B/s"
	}
	seconds, valid := cliFinite(task["estimatedRemainingSeconds"])
	failed, _ := cliFinite(task["failedObjectCount"])
	syncState, _ := task["syncState"].(map[string]interface{})
	if syncState["ready"] == true && rate == 0 && getInt64(syncState, "pending") == 0 && getInt64(task, "inFlightObjectCount") == 0 {
		return "—", "—"
	}
	if valid && seconds > 0 && seconds < float64(math.MaxInt64/int64(time.Second)) &&
		rate > 0 && speed != "—" && task["scanComplete"] == true && failed == 0 && syncState["ready"] != true {
		eta = cliElapsed(out, time.Duration(math.Ceil(seconds))*time.Second)
	}
	return
}

// The source ledger remains unchanged after a transfer to another target.
// Match the console's outcome, counting only confirmed writes as recovered.
func compactOutcome(out io.Writer, task map[string]interface{}) (status, progress, failures string) {
	status = cliTaskStatusLabel(out, getString(task, "status"))
	progress = cliTaskProgress(task)
	failures = cliTaskCount(task, "failedObjectCount")
	if progress == "—" && cliScanActivity(task["scanActivity"]) != nil {
		progress = cliText(out, "扫描中")
	}
	if cleanup := taskCleanup(task); cleanup != nil {
		return taskCleanupLabel(out, cleanup), progress, failures
	}
	if syncState, ok := task["syncState"].(map[string]any); ok && task["status"] == "RUNNING" {
		if phase := getString(syncState, "phase"); phase != "" {
			status = cliSyncPhase(out, phase)
		}
	}
	recovery, _ := task["recoverySummary"].(map[string]any)
	code := getString(recovery, "status")
	switch code {
	case "RECOVERED", "RECOVERY_INCOMPLETE", "RECOVERY_REVIEW", "RECOVERING":
		status = cliTaskStatusLabel(out, code)
	default:
		return
	}
	total, hasTotal := cliFinite(recovery["total"])
	written, hasWritten := cliFinite(recovery["written"])
	if !hasTotal || !hasWritten || written > total {
		return cliTaskStatusLabel(out, "RECOVERY_REVIEW"), "—", failures
	}
	if n, ok := cliFinite(task["failedObjectCount"]); ok {
		failures = strconv.FormatFloat(min(n, total-written), 'f', 0, 64)
	}
	progress = "—"
	if found, ok := cliFinite(task["listObjectCount"]); ok && found > 0 {
		put, _ := cliFinite(task["putObjectCount"])
		skipped, _ := cliFinite(task["skippedObjectCount"])
		capPercent := 99
		if code == "RECOVERED" {
			capPercent = 100
		}
		progress = strconv.Itoa(min(capPercent, int(min(100, (put+skipped+written)*100/found)))) + "%"
	}
	return
}

func renderCompactTasks(out io.Writer, tasks []map[string]interface{}) {
	if len(tasks) == 0 {
		fmt.Fprintln(out, cliText(out, "暂无记录"))
		return
	}
	w := newCLITable(out)
	fmt.Fprintln(w, cliText(out, "ID\t状态\t进度\t速度\t预计剩余\t失败"))
	var missing, legacy bool
	var unchecked []string
	for _, task := range tasks {
		status, progress, failures := compactOutcome(out, task)
		speed, eta := compactTaskRates(out, task)
		if task["status"] == "RUNNING" && (task["liveProgress"] == "PARTIAL" || nonEmptyCLICollection(task["unreportedNodes"])) {
			missing = true
		}
		if speed != "—" && (task["transferBasis"] == "SOURCE" || task["transferBasis"] == "MIXED") {
			legacy = true
			speed += "*"
		}
		id := fmt.Sprintf("#%d", getInt(task, "taskIndex"))
		if task["sharedCheckSkipped"] == true {
			unchecked = append(unchecked, id)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", id, safeCLIText(status), progress, speed, eta, failures)
	}
	w.Flush()
	if missing {
		fmt.Fprintln(out, cliText(out, "部分节点未上报，速度和剩余时间暂不可用。"))
	}
	if legacy {
		fmt.Fprintln(out, cliText(out, "* 含旧版节点的源端读取速度。"))
	}
	if len(unchecked) != 0 {
		fmt.Fprintln(out, strings.Join(unchecked, ", "), cliText(out, "跳过了共享目录校验，目标文件可能不完整。"))
	}
	for _, task := range tasks {
		if cleanup := taskCleanup(task); cleanup != nil {
			renderTaskCleanup(out, getInt(task, "taskIndex"), cleanup)
		}
	}
}

// Refresh only the preceding frame when it fits. Never clear the user's
// scrollback, move the cursor on a pipe or discard rows in a short window.
type taskMonitor struct{ columns, rows, lines int }

func (m *taskMonitor) render(out io.Writer, result map[string]interface{}, refresh bool) {
	var buf strings.Builder
	fmt.Fprintln(&buf, time.Now().Format("2006-01-02 15:04:05"))
	renderCLIResult(&cliLocaleWriter{Writer: &buf, locale: localeOf(out)}, result)
	var columns, rows int
	if w, ok := out.(*cliLocaleWriter); ok {
		f, isFile := w.Writer.(*os.File)
		kind := os.Getenv("TERM")
		if refresh && isFile && kind != "" && kind != "dumb" && runtime.GOOS != "windows" && term.IsTerminal(int(f.Fd())) {
			columns, rows, _ = term.GetSize(int(f.Fd()))
		}
	}
	m.write(out, buf.String(), columns, rows)
}

func (m *taskMonitor) write(out io.Writer, frame string, columns, rows int) {
	next := taskMonitor{}
	n := strings.Count(frame, "\n")
	if columns > 0 && n > 0 && n < rows && strings.HasSuffix(frame, "\n") {
		next = taskMonitor{columns, rows, n}
		for _, line := range strings.Split(frame, "\n") {
			if cliTextWidth(line) >= columns {
				next = taskMonitor{}
				break
			}
		}
	}
	if next.lines > 0 && m.lines > 0 && columns == m.columns && rows == m.rows {
		fmt.Fprintf(out, "\x1b[%dA\r\x1b[J", m.lines)
	}
	io.WriteString(out, frame)
	*m = next
}
