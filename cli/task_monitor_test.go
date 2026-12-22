package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

const monitorReply = `{"success":true,"data":{"tasks":[{"taskIndex":42,"status":"RUNNING","sourceBucket":"photos","destBucket":"archive","failedObjectCount":0,"progressPercent":27.8,"scanComplete":true,"currentSpeedBytesPerSecond":1572864,"liveProgress":"LIVE","estimatedRemainingSeconds":125}],"nextBeforeId":42}}`

func TestCompactTaskListIsPresentationOnly(t *testing.T) {
	attempts := 0
	handler := func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if r.Method != http.MethodGet || r.URL.Path != "/api/master/status" || r.URL.Query().Encode() != "includeSubtasks=false&limit=16&status=RUNNING" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		io.WriteString(w, monitorReply)
	}
	for _, language := range []struct{ code, speed, remaining, label string }{
		{"zh", "速度", "剩余", "2 分 5 秒"}, {"en", "Speed", "ETA", "2 min 5 s"}, {"ja", "速度", "残り", "2 分 5 秒"},
	} {
		args := []string{"--lang", language.code, "task", "list", "--limit", "16", "--status", "running"}
		code, normal, stderr := runMockCLI(t, args, handler)
		if code != 0 || !strings.Contains(normal, "photos") {
			t.Fatalf("normal: %d %s %s", code, normal, stderr)
		}
		code, compact, stderr := runMockCLI(t, append(args, "--compact"), handler)
		if code != 0 || stderr != "" || strings.Contains(compact, "photos") || strings.Contains(compact, "\x1b") {
			t.Fatalf("compact: %d %s %s", code, compact, stderr)
		}
		for _, want := range []string{"#42", "27%", "1.5 MiB/s", language.speed, language.remaining, language.label, "--before-id 42"} {
			if !strings.Contains(compact, want) {
				t.Errorf("missing %q from %q", want, compact)
			}
		}
		for _, line := range strings.Split(compact, "\n")[:2] {
			if cliTextWidth(line) > 80 {
				t.Errorf("wide row: %q", line)
			}
		}
		args = append(args, "--json")
		_, plain, _ := runMockCLI(t, args, handler)
		code, machine, _ := runMockCLI(t, append(args, "--compact"), handler)
		if code != 0 || !json.Valid([]byte(machine)) || plain != machine {
			t.Errorf("JSON changed: %q vs %q", plain, machine)
		}
	}
	if attempts != 12 {
		t.Errorf("expected one request per invocation, got %d", attempts)
	}
}

func TestCompactWatchDoesNotEraseRedirectedOutputOrDropRetries(t *testing.T) {
	polls, _ := watchScript(t, func(poll int) (int, string) {
		if poll == 2 {
			return 0, ""
		}
		return http.StatusOK, monitorReply
	}, 3, time.Minute)
	code, out, errOut := runWatch("--lang", "en", "task", "list", "--compact", "--watch", "2")
	if code != 130 || *polls != 3 || strings.Count(out, "1.5 MiB/s") != 2 || strings.Contains(out, "\x1b") || errOut == "" {
		t.Fatalf("code=%d polls=%d stdout=%q stderr=%q", code, *polls, out, errOut)
	}
}

func TestCompactTaskListRetainsPartialResultAndCleanupDetails(t *testing.T) {
	code, out, errs := runMockCLI(t, []string{"--lang", "en", "task", "list", "--compact"}, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"success":true,"data":{"partial":true,"unavailableWorkers":["node-missing"],"tasks":[{"taskIndex":5,"status":"COMPLETED","cleanup":{"status":"QUEUED","error":"cleanup paused"},"failedObjectCount":15},{"taskIndex":8,"status":"RUNNING","progressPercent":null,"scanActivity":{"state":"UNSUPPORTED"},"currentSpeedBytesPerSecond":0}]}}`)
	})
	if code != 3 || !strings.Contains(out, "cleanup paused") || !strings.Contains(out, "Scanning") || !strings.Contains(out, "0 B/s") || !strings.Contains(out, "15") || !strings.Contains(errs, "node-missing") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, out, errs)
	}
}

func TestCompactTaskRatesNeverEstimateMissingProgress(t *testing.T) {
	for _, c := range []struct {
		field              string
		value              any
		wantSpeed, wantETA string
	}{
		{"liveProgress", "PARTIAL", "—", "—"}, {"liveProgress", "STALE", "—", "—"},
		{"currentSpeedBytesPerSecond", nil, "—", "—"},
		{"currentSpeedBytesPerSecond", 0, "0 B/s", "—"},
		{"currentSpeedBytesPerSecond", 0.75, "<1 B/s", "2 分 5 秒"},
		{"estimatedRemainingSeconds", 1e20, "1.5 MiB/s", "—"},
		{"estimatedRemainingSeconds", nil, "1.5 MiB/s", "—"},
		{"status", "COMPLETED", "—", "—"},
		{"scanComplete", false, "1.5 MiB/s", "—"},
		{"failedObjectCount", 1, "1.5 MiB/s", "—"},
		{"syncState", map[string]interface{}{"ready": true}, "1.5 MiB/s", "—"},
		{"cleanup", map[string]interface{}{"status": "QUEUED"}, "—", "—"},
	} {
		task := map[string]interface{}{"status": "RUNNING", "scanComplete": true, "liveProgress": "LIVE", "currentSpeedBytesPerSecond": 1572864, "estimatedRemainingSeconds": 125}
		task[c.field] = c.value
		if speed, eta := compactTaskRates(io.Discard, task); speed != c.wantSpeed || eta != c.wantETA {
			t.Errorf("%s=%v: got %q, %q", c.field, c.value, speed, eta)
		}
	}
}

func TestTaskMonitorOnlyReplacesItsOwnVisibleFrame(t *testing.T) {
	var m taskMonitor
	var out strings.Builder
	frame := "12:00:00\nID   状态\n#42  执行中\n"
	write := func(width, height int, redraw bool) {
		t.Helper()
		out.Reset()
		m.write(&out, frame, width, height)
		want := frame
		if redraw {
			want = "\x1b[3A\r\x1b[J" + want
		}
		if out.String() != want {
			t.Errorf("got %q, want %q", out.String(), want)
		}
	}
	write(80, 24, false)
	write(80, 24, true)
	write(81, 24, false) // resized
	write(81, 3, false)  // the last newline would scroll off the top
	write(10, 24, false)
	write(10, 24, false) // full-width characters cause a wrap
	write(0, 0, false)   // redirected
	write(0, 0, false)
	write(80, 24, false)
	write(80, 24, true)
}

func TestCompactTaskListShowsRecoveryAndIdleSubscription(t *testing.T) {
	for _, check := range []struct {
		state, label, pct, failed string
		written                   int
	}{
		{"RECOVERED", "已补传", "100%", "0", 13418},
		{"RECOVERING", "补传中", "50%", "6709", 6709},
		{"RECOVERY_REVIEW", "待核对", "99%", "1", 13417},
		{"RECOVERY_INCOMPLETE", "补传未完成", "0%", "13418", 0},
	} {
		task := map[string]any{"taskIndex": 2, "status": "PARTIAL_FAILED", "failedObjectCount": 13418, "listObjectCount": 13418,
			"recoverySummary": map[string]any{"status": check.state, "total": 13418, "written": check.written}}
		status, progress, failed := compactOutcome(io.Discard, task)
		if status != check.label || progress != check.pct || failed != check.failed || task["failedObjectCount"] != 13418 {
			t.Errorf("%s: %q %q %q", check.state, status, progress, failed)
		}
	}
	var out strings.Builder
	renderCompactTasks(&out, []map[string]any{
		{"taskIndex": 8, "status": "RUNNING", "syncState": map[string]any{"phase": "LISTENING", "ready": true}, "currentSpeedBytesPerSecond": 0},
		{"taskIndex": 9, "status": "RUNNING", "liveProgress": "STALE"},
		{"taskIndex": 10, "status": "COMPLETED", "sharedCheckSkipped": true},
		{"taskIndex": 11, "status": "RUNNING", "currentSpeedBytesPerSecond": 1024, "transferBasis": "MIXED"},
	})
	body := out.String()
	for _, s := range []string{"等待变更", "#10 跳过了共享目录校验", "1 KiB/s*", "源端读取速度"} {
		if !strings.Contains(body, s) {
			t.Errorf("missing %s in %s", s, body)
		}
	}
	if strings.Contains(body, "0 B/s") || strings.Contains(body, "未上报") {
		t.Errorf("misleading idle or pending sample: %s", body)
	}
}

func TestCompactListPreservesFiltersWhenLaterPageFails(t *testing.T) {
	for _, invalid := range []bool{false, true} {
		for _, format := range []string{"--compact", "--json"} {
			requests := 0
			code, out, stderr := runMockCLI(t, []string{"--lang", "zh", "task", "list", "--all", format, "--direction", "oss-to-local", "--search", "photos"}, func(w http.ResponseWriter, r *http.Request) {
				requests++
				if requests == 1 {
					io.WriteString(w, `{"success":true,"data":{"hasMore":true,"nextBeforeId":6,"tasks":[{"taskIndex":9,"direction":"LOCAL_TO_OSS","destBucket":"photos"},{"taskIndex":8,"direction":"OSS_TO_LOCAL","sourceBucket":"photos"},{"taskIndex":7,"direction":"OSS_TO_LOCAL","sourceBucket":"archive"}]}}`)
				} else if invalid {
					io.WriteString(w, `{"success":true,"data":{"tasks":null}}`)
				} else {
					w.WriteHeader(http.StatusInternalServerError)
					io.WriteString(w, `{"success":false,"message":"second page unavailable"}`)
				}
			})
			if code != 3 || requests != 2 || stderr == "" {
				t.Fatalf("partial exit=%d requests=%d out=%q err=%q", code, requests, out, stderr)
			}
			if format == "--compact" {
				if strings.Contains(out, "#9") || strings.Contains(out, "#7") || !strings.Contains(out, "#8") || !strings.Contains(out, "预计剩余") {
					t.Fatal(out)
				}
			} else {
				var raw map[string]any
				if err := json.Unmarshal([]byte(out), &raw); err != nil {
					t.Fatal(err)
				}
				d := responseData(raw)
				tasks := objectList(d["tasks"])
				if len(tasks) != 1 || getInt(tasks[0], "taskIndex") != 8 || d["partial"] != true || getString(d, "pageError") == "" {
					t.Fatal(out)
				}
			}
		}
	}
}
