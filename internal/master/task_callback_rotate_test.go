package master

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/MoonWX/oss-transfer/internal/objectevent"
)

func TestCallbackDraftRotateHTTP(t *testing.T) {
	f := newAgentHTTPFixture(t)
	createComparisonStorage(t, f)
	signer := installTestJDSigner(t, f)
	for _, provider := range []string{"jdcloud", "webhook", "aliyun"} {
		t.Run(provider, func(t *testing.T) {
			first := issueTestDraft(t, f, provider, "source")
			info := first["callback"].(map[string]any)
			id := info["id"].(string)
			endpoint := f.http.URL + draftsURL + "/" + id
			post := func(data map[string]any, want int) {
				t.Helper()
				path := data["path"].(string)
				switch provider {
				case "jdcloud":
					if code, _ := signer.post(t, f, path, "Notification", jdEnvelope("source", info["ruleId"].(string), "objects/001"), nil); code != want {
						t.Fatal(code)
					}
				case "webhook":
					header := http.Header{}
					header.Set(objectevent.TokenHeader, data["headerValue"].(string))
					postTestHook(t, f, path, `{"bucket":"source","keys":["objects/001"]}`, header, want)
				case "aliyun":
					postTestHook(t, f, path, `{"events":[{"eventSource":"acs:oss","eventName":"ObjectCreated:PutObject","oss":{"bucket":{"name":"source"},"object":{"key":"objects/001"}}}]}`, nil, want)
				}
			}
			post(first, 200)
			if code, _ := request(t, f.http.Client(), "POST", endpoint+"/rotate", "", struct{}{}); code != 401 {
				t.Fatal(code)
			}
			if code, _ := request(t, f.http.Client(), "POST", endpoint+"/rotate", f.admin, map[string]string{"sourceBucket": "other"}); code != 400 {
				t.Fatal(code)
			}
			code, resp := request(t, f.http.Client(), "POST", endpoint+"/rotate", f.admin, struct{}{})
			if code != 200 {
				t.Fatal(code)
			}
			second := resp["data"].(map[string]any)
			next := second["callback"].(map[string]any)
			if next["id"] == id || next["ruleId"] != info["ruleId"] || second["provider"] != provider || second["pending"] != float64(1) || second["path"] == first["path"] || second["sourceBucket"] != "source" || second["prefix"] != "objects/" || next["accepted"] != float64(0) || next["confirmedAt"] != nil {
				t.Fatal("wrong replacement attributes")
			}
			post(first, 404)
			if code, _ := request(t, f.http.Client(), "GET", endpoint, f.admin, nil); code != 404 {
				t.Fatal(code)
			}
			if code, _ := request(t, f.http.Client(), "POST", endpoint+"/rotate", f.admin, struct{}{}); code != 404 {
				t.Fatal(code)
			}
			if code, _ := request(t, f.http.Client(), "GET", endpoint+"?recover=1", "", nil); code != 401 {
				t.Fatal(code)
			}
			code, resp = request(t, f.http.Client(), "GET", endpoint+"?recover=1", f.admin, nil)
			if code != 200 {
				t.Fatal(code)
			}
			recovered := resp["data"].(map[string]any)
			raw, _ := json.Marshal(recovered)
			if recovered["replaces"] != id || recovered["callback"].(map[string]any)["id"] != next["id"] || recovered["headerValue"] != nil || recovered["path"] != nil {
				t.Fatal("invalid rotation status")
			}
			for _, data := range []map[string]any{first, second} {
				secret, _ := data["headerValue"].(string)
				if secret == "" {
					path := data["path"].(string)
					secret = path[strings.LastIndex(path, "/")+1:]
				}
				if bytes.Contains(raw, []byte(secret)) {
					t.Fatal("credential in recovery status")
				}
			}
			post(second, 200)
			if code, _ := request(t, f.http.Client(), "DELETE", endpoint, f.admin, nil); code != 200 {
				t.Fatal(code)
			}
			post(second, 200)
			if code, _ := request(t, f.http.Client(), "DELETE", f.http.URL+draftsURL+"/"+next["id"].(string), f.admin, nil); code != 200 {
				t.Fatal(code)
			}
			post(second, 404)
		})
	}
}
