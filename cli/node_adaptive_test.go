package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestAdaptiveNodeCommand(t *testing.T) {
	for _, test := range []struct{ cmd, lang, mode, summary string }{
		{"node", "zh", "adaptive", "传输并发：自适应"},
		{"agent", "en", "manual", "Transfer concurrency: Manual"},
		{"node", "ja", "adaptive", "転送並列数：自動調整"},
	} {
		var body map[string]any
		code, out, stderr := runMockCLI(t, []string{"--lang", test.lang, test.cmd, "update", "10.0.0.2", "--concurrency-mode=" + test.mode}, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPut {
				body = adminTestBody(t, r)
			}
			io.WriteString(w, scanNodesReply)
		})
		if code != 0 || !strings.Contains(out, test.summary) || len(body) != 1 || body["adaptiveConcurrency"] != (test.mode == "adaptive") {
			t.Fatalf("%d %q %q %v", code, out, stderr, body)
		}
	}
	client := adminTestClient(t, func(http.ResponseWriter, *http.Request) { t.Fatal("sent an invalid update") })
	for _, args := range [][]string{{"auto"}, {"true"}, {"manual", "--concurrency-mode", "adaptive"}, {"0"}} {
		if _, err := runNodeAdmin(client, "update", append([]string{"target", "--concurrency-mode"}, args...)); err == nil || !strings.Contains(err.Error(), "--concurrency-mode") {
			t.Fatal(args, err)
		}
	}
}
