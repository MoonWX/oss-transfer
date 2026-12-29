package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// A successful ListObjects check does not grant GET/PUT. A failed check
// of an explicitly named bucket is not a failure of the first bucket listed.
func TestNamedBucketTestReportsTheFinalPermissionOutcome(t *testing.T) {
	for _, locale := range []string{"zh", "en", "ja"} {
		for _, op := range []string{"LIST", "GET", "PUT"} {
			t.Run(locale+"/"+op, func(t *testing.T) {
				handler := func(w http.ResponseWriter, r *http.Request) {
					if strings.HasSuffix(r.URL.Path, "/permissions") {
						adminTestJSON(t, w, map[string]interface{}{
							"success": true, "bucket": "target", "write": true,
							"results": []interface{}{map[string]interface{}{"operation": op, "status": "FAILED", "message": "AccessDenied"}},
						})
						return
					}
					reply := map[string]interface{}{"success": true, "buckets": []string{"first", "target"}, "pathStyle": true}
					if op == "LIST" {
						reply["bucketCheckFailed"], reply["warning"] = "target", "Wrong Endpoint"
					} else {
						reply["checkedBucket"] = "target"
					}
					adminTestJSON(t, w, reply)
				}
				args := []string{"--lang", locale, "storage", "test", "src", "--bucket", "target", "--write"}
				code, output, stderr := runMockCLI(t, append([]string{"--json"}, args...), handler)
				var result map[string]interface{}
				if code != 1 || json.Unmarshal([]byte(output), &result) != nil || result["success"] != false ||
					result["error"] == "" || result["message"] != result["error"] || result["permissions"] == nil {
					t.Fatalf("JSON outcome: %d %s %s", code, output, stderr)
				}
				code, output, stderr = runMockCLI(t, args, handler)
				if code != 1 || !strings.Contains(stderr, "target") || !strings.Contains(output, "AccessDenied") ||
					strings.Contains(output, "--bucket") || strings.Contains(output, getString(result, "error")) {
					t.Fatalf("terminal outcome: %d %s %s", code, output, stderr)
				}
			})
		}
	}
}

func TestStorageListShowsResolvedAddressingAndSignature(t *testing.T) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		adminTestJSON(t, w, map[string]interface{}{"success": true, "configs": []interface{}{
			map[string]interface{}{"alias": "minio", "endpoint": "http://10.0.0.5:9000", "credentialsConfigured": true, "useV2SignerType": nil, "pathStyleEnable": nil, "pathStyleEffective": true},
			map[string]interface{}{"alias": "jd", "endpoint": "https://s3.cn-north-1.jdcloud-oss.com", "credentialsConfigured": true, "useV2SignerType": nil, "pathStyleEnable": nil, "pathStyleEffective": false},
			map[string]interface{}{"alias": "fixed", "endpoint": "https://s3.example.com", "credentialsConfigured": true, "useV2SignerType": true, "pathStyleEnable": true},
			map[string]interface{}{"alias": "old-master", "endpoint": "https://s3.example.com", "credentialsConfigured": true},
		}})
	}
	for locale, wants := range map[string][]string{
		"zh": {"签名版本", "寻址方式", "自动（Path-style）", "自动（Virtual-hosted）", "默认（V4）", "V2", "Path-style", "自动\n"},
		"en": {"Signature", "Addressing", "Automatic (Path-style)", "Automatic (Virtual-hosted)", "Default (V4)", "Automatic\n"},
		"ja": {"署名バージョン", "アドレス指定", "自動（Path-style）", "既定（V4）", "自動\n"},
	} {
		code, out, stderr := runMockCLI(t, []string{"--lang", locale, "storage", "list"}, handler)
		for _, want := range wants {
			if code != 0 || !strings.Contains(out, want) {
				t.Fatalf("%s: missing %q: %d %s %s", locale, want, code, out, stderr)
			}
		}
		if strings.Contains(out, "继承") || strings.Contains(out, "Inherit") {
			t.Fatalf("%s: unexplained inherit label: %s", locale, out)
		}
	}
}

func TestStorageTestReportsTheBucketLevelCheck(t *testing.T) {
	t.Setenv("CLI_TEST_ACCESS", "access")
	t.Setenv("CLI_TEST_SECRET", "secret")
	var query string
	var permissionRequests []map[string]interface{}
	handler := func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/master/s3-config/scoped/permissions" {
			body := adminTestBody(t, r)
			permissionRequests = append(permissionRequests, body)
			adminTestJSON(t, w, map[string]interface{}{"success": true, "bucket": "only-bucket", "write": body["write"], "node": "worker-a", "results": []interface{}{
				map[string]interface{}{"operation": "LIST", "status": "PASSED"},
				map[string]interface{}{"operation": "HEAD", "status": "PASSED"},
				map[string]interface{}{"operation": "GET", "status": "PASSED"},
				map[string]interface{}{"operation": "PUT", "status": "SKIPPED", "reason": "NOT_REQUESTED"},
			}})
			return
		}
		query = r.URL.RawQuery
		if r.URL.Path != "/api/master/s3-config/scoped/buckets" {
			t.Fatalf("unexpected request %s", r.URL)
		}
		adminTestJSON(t, w, map[string]interface{}{"success": true, "buckets": []interface{}{"only-bucket"}, "pathStyle": true, "pathStyleAuto": true, "checkedBucket": "only-bucket"})
	}
	code, out, stderr := runMockCLI(t, []string{"storage", "test", "scoped", "--bucket", "only-bucket"}, handler)
	if code != 0 || query != "bucket=only-bucket" {
		t.Fatalf("%d %q %s %s", code, query, out, stderr)
	}
	for _, want := range []string{"存储桶（1 个）", "  only-bucket", "寻址方式: 自动（Path-style）", "存储桶级检查: 已列举存储桶 only-bucket 中的对象", "连接测试通过",
		"存储桶 only-bucket 的权限检查（由执行节点 worker-a 检查）：", "[通过] 读取对象内容（GetObject）", "[跳过] 写入对象（PutObject，条件写入）：未检查写入，加 --write 检查",
		"结论：存储桶 only-bucket 读取权限正常，可以作为迁移的源；作为目标时请加 --write 检查写入。"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q: %s", want, out)
		}
	}
	if len(permissionRequests) != 1 || permissionRequests[0]["bucket"] != "only-bucket" || permissionRequests[0]["write"] != false {
		t.Fatalf("permission requests %v", permissionRequests)
	}
	if code, _, stderr := runMockCLI(t, []string{"storage", "test", "scoped", "--write"}, handler); code != 2 || !strings.Contains(stderr, "--bucket") {
		t.Fatalf("--write without --bucket: %d %s", code, stderr)
	}
	code, out, stderr = runMockCLI(t, []string{"--lang", "en", "storage", "test", "scoped", "--json"}, handler)
	var result map[string]interface{}
	if code != 0 || json.Unmarshal([]byte(out), &result) != nil || result["checkedBucket"] != "only-bucket" || query != "" {
		t.Fatalf("json: %d %s %s", code, out, stderr)
	}
	// A bucket-scoped key: the listing is denied, which only warns.
	warned := func(w http.ResponseWriter, r *http.Request) {
		adminTestJSON(t, w, map[string]interface{}{"success": true, "buckets": []interface{}{}, "pathStyle": false, "pathStyleAuto": true,
			"warning": "该凭据无权列举存储桶（ListBuckets 被拒绝）", "warningDetail": "api error AccessDenied: raw"})
	}
	code, out, stderr = runMockCLI(t, []string{"storage", "test", "scoped"}, warned)
	if code != 0 || !strings.Contains(out, "警告: 该凭据无权列举存储桶") || !strings.Contains(out, "可用 --bucket 指定一个") || strings.Contains(out+stderr, "api error") {
		t.Fatalf("warning: %d %s %s", code, out, stderr)
	}
	// The first listed bucket failed its check: the list stays, the check
	// is reported as not passed, never as passed.
	firstFailed := func(w http.ResponseWriter, r *http.Request) {
		adminTestJSON(t, w, map[string]interface{}{"success": true, "buckets": []interface{}{"eu-bucket", "us-bucket"}, "pathStyle": false, "pathStyleAuto": false,
			"bucketCheckFailed": "eu-bucket", "warning": "连接可用，但对第一个列出的存储桶 eu-bucket 的检查失败：PermanentRedirect"})
	}
	code, out, stderr = runMockCLI(t, []string{"storage", "test", "scoped"}, firstFailed)
	if code != 0 || !strings.Contains(out, "  us-bucket") || !strings.Contains(out, "存储桶级检查: 存储桶 eu-bucket 未通过") || !strings.Contains(out, "警告: 连接可用") ||
		!strings.Contains(out, "第一个存储桶的存储桶级检查未通过") || strings.Contains(out, "连接测试通过") {
		t.Fatalf("first bucket failed: %d %s %s", code, out, stderr)
	}
	code, out, stderr = runMockCLI(t, []string{"--lang", "ja", "storage", "test", "scoped"}, firstFailed)
	if code != 0 || !strings.Contains(out, "バケット eu-bucket で失敗しました") {
		t.Fatalf("first bucket failed (ja): %d %s %s", code, out, stderr)
	}
	code, out, stderr = runMockCLI(t, []string{"--verbose", "storage", "test", "scoped"}, warned)
	if code != 0 || !strings.Contains(stderr, "详情: api error AccessDenied: raw") {
		t.Fatalf("verbose warning: %d %s %s", code, out, stderr)
	}
	// A Master before v4.2 lists buckets only, without the addressing fields.
	old := func(w http.ResponseWriter, r *http.Request) {
		adminTestJSON(t, w, map[string]interface{}{"success": true, "buckets": []interface{}{"photos", "logs"}})
	}
	for _, args := range [][]string{{"storage", "test", "scoped", "--bucket", "photos"}, {"storage", "test", "scoped"}} {
		code, out, stderr = runMockCLI(t, args, old)
		if code != 0 || !strings.Contains(out, "已读取存储桶列表；Master 版本较旧，未检查存储桶级访问") || strings.Contains(out, "没有可检查的存储桶") {
			t.Fatalf("%v old Master: %d %s %s", args, code, out, stderr)
		}
	}
	// A current Master that checked nothing although a bucket was given.
	unchecked := func(w http.ResponseWriter, r *http.Request) {
		adminTestJSON(t, w, map[string]interface{}{"success": true, "buckets": []interface{}{}, "pathStyle": false, "pathStyleAuto": true})
	}
	code, out, stderr = runMockCLI(t, []string{"storage", "test", "scoped", "--bucket", "photos"}, unchecked)
	if code != 0 || !strings.Contains(out, "已读取存储桶列表；未检查存储桶级访问") || strings.Contains(out, "可用 --bucket") {
		t.Fatalf("unchecked: %d %s %s", code, out, stderr)
	}
	for _, args := range [][]string{{"storage", "test", "scoped", "--bucket", "a/b"}, {"storage", "add", "x", "--endpoint", "https://s3.example.com", "--access-key-env", "CLI_TEST_ACCESS", "--secret-key-env", "CLI_TEST_SECRET", "--path-style", "maybe"}} {
		if code, out, stderr := runMockCLI(t, args, func(http.ResponseWriter, *http.Request) { t.Fatal("usage error made a request") }); code != 2 {
			t.Fatalf("%v: %d %s %s", args, code, out, stderr)
		}
	}
}

func TestStorageFailureShowsOneSummaryAndDetailOnRequest(t *testing.T) {
	t.Setenv("CLI_TEST_ACCESS", "access")
	t.Setenv("CLI_TEST_SECRET", "secret")
	var body map[string]interface{}
	handler := func(w http.ResponseWriter, r *http.Request) {
		body = adminTestBody(t, r)
		w.WriteHeader(400)
		adminTestJSON(t, w, map[string]interface{}{"success": false,
			"message":       "存储验证失败：无法解析存储桶域名 src.seaweed。自建 S3（MinIO、SeaweedFS、Ceph 等）需要 Path-style：请把寻址方式改为 Path-style。",
			"detail":        `operation error S3: ListObjectsV2, Get "http://src.seaweed/?list-type=2": dial tcp: lookup src.seaweed: no such host`,
			"reasonCode":    "STORAGE_DNS",
			"pathStyleHint": true})
	}
	args := []string{"storage", "add", "seaweed", "--endpoint", "https://seaweed.example.com", "--access-key-env", "CLI_TEST_ACCESS", "--secret-key-env", "CLI_TEST_SECRET", "--path-style", "auto"}
	code, out, stderr := runMockCLI(t, args, handler)
	if code != 1 || out != "" || strings.Count(stderr, "无法解析存储桶域名") != 1 || strings.Contains(stderr, "no such host") ||
		!strings.Contains(stderr, "提示: 运行 oss-transfer-cli storage update seaweed --path-style true") || !strings.Contains(stderr, "--verbose") {
		t.Fatalf("summary: %d stdout=%q stderr=%q", code, out, stderr)
	}
	// The error comes first; where to find the raw detail follows it.
	if strings.Index(stderr, "错误:") > strings.Index(stderr, "--verbose") {
		t.Fatalf("hint before the error: %q", stderr)
	}
	if _, set := body["pathStyleEnable"]; !set || body["pathStyleEnable"] != nil {
		t.Fatalf("--path-style auto must clear the explicit choice: %#v", body)
	}
	code, _, stderr = runMockCLI(t, append([]string{"--verbose"}, args...), handler)
	if code != 1 || !strings.Contains(stderr, "详情: operation error S3: ListObjectsV2") {
		t.Fatalf("verbose: %d %q", code, stderr)
	}
	code, out, _ = runMockCLI(t, append(args, "--json"), handler)
	var result map[string]interface{}
	if code != 1 || json.Unmarshal([]byte(out), &result) != nil || result["reasonCode"] != "STORAGE_DNS" || !strings.Contains(result["detail"].(string), "no such host") {
		t.Fatalf("json: %d %s", code, out)
	}
}

func TestTaskShowExplainsStorageFailureReasons(t *testing.T) {
	for _, test := range []struct{ raw, want string }{
		{`operation error S3: ListObjectsV2, exceeded maximum number of attempts, 3, https response error StatusCode: 0, RequestID: , HostID: , request send failed, Get "http://src-data.host.docker.internal:38333/?list-type=2": dial tcp: lookup src-data.host.docker.internal on 127.0.0.11:53: no such host`,
			"无法解析主机名 src-data.host.docker.internal。"},
		{`operation error S3: ListObjectsV2, exceeded maximum number of attempts, 3, request send failed, Get "http://src-bucket.ot-eval-native-s3:8333/?list-type=2": EOF`,
			"src-bucket.ot-eval-native-s3:8333 关闭了连接（EOF）"},
		{`operation error S3: ListBuckets, https response error StatusCode: 403, api error SignatureDoesNotMatch: signature`, "签名不匹配"},
		{`dial tcp 10.0.0.5:9000: connect: connection refused`, "10.0.0.5:9000 拒绝了连接"},
		// The SDK reports NoSuchBucket, an error it models, without "api error".
		{`operation error S3: ListObjectsV2, https response error StatusCode: 404, RequestID: 18E67EBE0619C75DC8DA4BE2, HostID: , NoSuchBucket: The specified bucket does not exist [storage response: http=404, content-type=application/xml, request-id=18E67EBE0619C75DC8DA4BE2, protocol=HTTP/1.1, connection=reused, idle-ms=11455, request-length=0, body=xml]`,
			"存储桶不存在"},
	} {
		var out strings.Builder
		renderTaskDetail(&out, map[string]interface{}{"taskIndex": 1, "status": "FAILED", "errorMessage": test.raw})
		if !strings.Contains(out.String(), "原因说明") || !strings.Contains(out.String(), test.want) || !strings.Contains(out.String(), test.raw) {
			t.Fatalf("%s\n%s", test.raw, out.String())
		}
	}
	for _, raw := range []string{"unexpected EOF", "AccessDenied: listing source bucket", "context deadline exceeded"} {
		var out strings.Builder
		renderTaskDetail(&out, map[string]interface{}{"taskIndex": 1, "status": "FAILED", "errorMessage": raw})
		if strings.Contains(out.String(), "原因说明") {
			t.Fatalf("%q was classified without storage context:\n%s", raw, out.String())
		}
	}
}

// A denied write fails the command; an older Master without the check is named.
func TestStorageTestPermissionFailuresAndOlderMasters(t *testing.T) {
	handler := func(older bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/master/s3-config/src/permissions" {
				if older {
					w.WriteHeader(http.StatusNotFound)
					adminTestJSON(t, w, map[string]interface{}{"success": false, "message": "not found"})
					return
				}
				adminTestJSON(t, w, map[string]interface{}{"success": true, "bucket": "data", "write": true, "results": []interface{}{
					map[string]interface{}{"operation": "LIST", "status": "PASSED"},
					map[string]interface{}{"operation": "PUT", "status": "FAILED", "message": "访问被拒绝：凭据有效，但没有执行此请求的权限。"},
				}})
				return
			}
			adminTestJSON(t, w, map[string]interface{}{"success": true, "buckets": []interface{}{"data"}, "pathStyle": false, "checkedBucket": "data"})
		}
	}
	code, out, stderr := runMockCLI(t, []string{"storage", "test", "src", "--bucket", "data", "--write"}, handler(false))
	if code != 1 || !strings.Contains(out, "[未通过] 写入对象（PutObject，条件写入）") || !strings.Contains(out, "访问被拒绝") ||
		!strings.Contains(out, "结论：存储桶 data 读取正常，但在存储桶根目录写入失败：可以作为迁移的源。如果密钥只能写入某个前缀，请加 --prefix 重新检查。") || !strings.Contains(stderr, "存储桶 data：1 项权限检查未通过") {
		t.Fatalf("denied write: %d %s %s", code, out, stderr)
	}
	code, out, stderr = runMockCLI(t, []string{"storage", "test", "src", "--bucket", "data"}, handler(true))
	if code != 0 || !strings.Contains(out, "Master 版本较旧，未逐项检查存储桶权限") {
		t.Fatalf("older Master: %d %s %s", code, out, stderr)
	}
}

// Keys limited to one bucket: ListBuckets is denied. The test says that the
// listing was refused and that the named bucket was reached directly; it
// does not claim that buckets were listed, or that there are none.
func TestStorageTestOfABucketScopedKeyDoesNotClaimAListing(t *testing.T) {
	scoped := func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/master/s3-config/scoped/permissions" {
			adminTestJSON(t, w, map[string]interface{}{"success": true, "bucket": "only-bucket", "write": false, "results": []interface{}{map[string]interface{}{"operation": "LIST", "status": "PASSED"}}})
			return
		}
		reply := map[string]interface{}{"success": true, "buckets": []interface{}{}, "pathStyle": false, "pathStyleAuto": true, "listBucketsDenied": true}
		if r.URL.Query().Get("bucket") != "" {
			reply["checkedBucket"] = "only-bucket"
		} else {
			reply["warning"] = "该凭据无权列举存储桶（ListBuckets 被拒绝）"
		}
		adminTestJSON(t, w, reply)
	}
	code, out, stderr := runMockCLI(t, []string{"storage", "test", "scoped", "--bucket", "only-bucket"}, scoped)
	if code != 0 || !strings.Contains(out, "连接测试通过：ListBuckets 被拒绝，已用当前寻址方式直接访问存储桶 only-bucket") ||
		strings.Contains(out, "已列举存储桶，并") || strings.Contains(out, "存储桶（0 个）") || !strings.Contains(out, "存储桶：无权列举（ListBuckets 被拒绝）") {
		t.Fatalf("bucket named: %d %s %s", code, out, stderr)
	}
	code, out, stderr = runMockCLI(t, []string{"storage", "test", "scoped"}, scoped)
	if code != 0 || !strings.Contains(out, "ListBuckets 被拒绝，未获取存储桶列表；可用 --bucket 指定要检查的存储桶") || strings.Contains(out, "已读取存储桶列表") {
		t.Fatalf("no bucket named: %d %s %s", code, out, stderr)
	}
	code, out, _ = runMockCLI(t, []string{"--lang", "en", "storage", "test", "scoped", "--bucket", "only-bucket"}, scoped)
	if code != 0 || !strings.Contains(out, "ListBuckets was denied; bucket only-bucket was reached directly") {
		t.Fatalf("en: %d %s", code, out)
	}
}

// A node without room for more child tasks is a wait, explained in every
// language beside the Master's own line.
func TestTaskShowExplainsANodeWithoutRoom(t *testing.T) {
	raw := "Agent storage (10.0.0.2) has no room for more unfinished child tasks for now (stopped tasks count until deleted); more work is sent as room frees"
	for locale, want := range map[cliLocale]string{
		localeZH: "执行节点 storage (10.0.0.2) 暂时没有空位接收更多未完成的子任务（已停止任务的子任务在删除前也计入），有空位后继续下发",
		localeEN: "Agent storage (10.0.0.2) has no room for more unfinished child tasks for now (stopped tasks count until deleted); more work is sent as room frees",
		localeJA: "Agent storage (10.0.0.2) には、未完了のサブタスクを受け入れる空きが今はありません（停止したタスクのサブタスクも削除するまで数えます）。空きができると続きを配布します",
	} {
		var out strings.Builder
		renderTaskDetail(&cliLocaleWriter{Writer: &out, locale: locale}, map[string]interface{}{"taskIndex": 1, "status": "RUNNING", "errorMessage": raw})
		if !strings.Contains(out.String(), cliText(&cliLocaleWriter{locale: locale}, "原因说明")) || !strings.Contains(out.String(), want) || !strings.Contains(out.String(), raw) {
			t.Fatalf("%s:\n%s", locale, out.String())
		}
	}
}
