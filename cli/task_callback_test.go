package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestCallbackCLIUsesOneTimePathAndExpectedID(t *testing.T) {
	var calls int
	var rule, revision string
	client := adminTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/api/master/tasks/99/callback" {
			t.Errorf("wrong path %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		data := map[string]any{"provider": "jdcloud"}
		if r.Method == "POST" {
			var b map[string]string
			if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b["expectedId"] != revision {
				t.Error(err, b)
			}
			switch b["action"] {
			case "create", "rotate":
				if (b["action"] == "create") != (revision == "") {
					t.Error("unexpected action")
				}
				revision = fmt.Sprint(calls)
				rule = b["ruleId"]
				data["path"] = "/api/hooks/jdcloud/99/" + strings.Repeat("a", 43)
			case "disable":
				rule = ""
				revision = ""
			default:
				t.Error("unknown action")
			}
		}
		data["enabled"] = revision != ""
		if revision != "" {
			data["callback"] = map[string]any{"ruleId": rule, "id": revision, "accepted": 3, "ignored": 2}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": data})
	})
	for _, args := range []string{"callback create 99 --rule-id /", "callback rotate 99", "callback disable 99", "callback create 99 --master-url https://user:pw@example.com", "callback status 99 --yes", "callback create 99 --rule-id a --rule-id b", "callback start 99"} {
		if _, err := runTaskCommand(client, strings.Fields(args)); err == nil {
			t.Fatal(args)
		}
	}
	if calls != 0 {
		t.Fatal("unexpected mutation")
	}
	call := func(args string) map[string]any {
		t.Helper()
		v, err := runTaskCommand(client, strings.Fields("callback "+args))
		if err != nil {
			t.Fatal(err)
		}
		return responseData(v)
	}
	if call("status 99")["enabled"] != false {
		t.Fatal("initial status")
	}
	v := call("create 99 --master-url https://events.example.org/")
	if rule != "oss-transfer-99" || v["url"] != "https://events.example.org"+v["path"].(string) {
		t.Fatal("one-time URL")
	}
	if v = call("status 99"); v["path"] != nil || v["url"] != nil || !v["enabled"].(bool) {
		t.Fatal("status returned a secret")
	}
	old := revision
	call("rotate 99 --rule-id replacement --yes")
	if rule != "replacement" || revision == old {
		t.Fatal("rotation failed")
	}
	if v = call("disable 99 --yes"); v["enabled"] != false || v["path"] != nil {
		t.Fatal("disable")
	}
	if _, err := runTaskCommand(client, []string{"callback", "rotate", "99", "--yes"}); err == nil {
		t.Fatal("rotated inactive binding")
	}
}

func TestCallbackCLIMultipleProviders(t *testing.T) {
	for _, p := range []string{"aws", "volcengine", "minio", "aliyun", "webhook"} {
		t.Run(p, func(t *testing.T) {
			count := 0
			enabled := false
			var revision string
			secret := strings.Repeat("x", 43)
			client := adminTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				count++
				data := map[string]any{"provider": p}
				if r.Method == "POST" {
					var body map[string]string
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["provider"] != p || body["ruleId"] != "" || body["expectedId"] != revision {
						t.Error(err, body)
					}
					enabled = body["action"] != "disable"
					if enabled {
						revision = fmt.Sprint(count)
						path := "/api/hooks/" + p + "/100"
						if p == "aliyun" {
							path += "/" + secret
						} else {
							data["headerName"] = "X-Oss-Transfer-Token"
							data["headerValue"] = secret
						}
						data["path"] = path
					} else {
						data["provider"] = "jdcloud"
					}
				}
				if enabled {
					data["callback"] = map[string]any{"id": revision, "provider": p, "accepted": 3, "ignored": 1}
				}
				data["enabled"] = enabled
				_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": data})
			})
			for _, args := range []string{"create 100 --provider unknown", "create 100 --provider " + p + " --rule-id unused", "rotate 100 --provider " + p + " --yes"} {
				if _, err := runTaskCommand(client, strings.Fields("callback "+args)); err == nil {
					t.Fatal(args)
				}
			}
			if count != 0 {
				t.Fatal("unexpected mutation")
			}
			for _, args := range []string{"create 100 --provider " + p, "status 100", "rotate 100 --yes", "disable 100 --yes"} {
				result, err := runTaskCommand(client, strings.Fields("callback "+args))
				if err != nil {
					t.Fatal(args, err)
				}
				raw, _ := json.Marshal(result)
				issue := strings.HasPrefix(args, "create") || strings.HasPrefix(args, "rotate")
				if strings.Contains(string(raw), secret) != issue {
					t.Fatal("unexpected credential exposure", args)
				}
				if issue && strings.Contains(getString(responseData(result), "url"), secret) != (p == "aliyun") {
					t.Fatal("wrong delivery method", p)
				}
			}
		})
	}
}
