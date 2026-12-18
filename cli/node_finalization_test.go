package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestFinalizationConcurrencyCommand(t *testing.T) {
	for _, test := range []struct {
		command, lang, value, want string
		sent                       float64
	}{
		{"node", "zh", "12", "节点确认并发：12", 12},
		{"agent", "en", "auto", "Concurrent finalizations: Automatic", 0},
		{"node", "ja", "128", "ノードの確定並列数：128", 128},
	} {
		var body map[string]interface{}
		code, out, stderr := runMockCLI(t, []string{"--lang", test.lang, test.command, "update", "10.0.0.2", "--finalize-concurrency=" + test.value}, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPut {
				body = adminTestBody(t, r)
			}
			io.WriteString(w, scanNodesReply)
		})
		if code != 0 || !strings.Contains(out, test.want) || len(body) != 1 || body["maxConcurrentFinalizations"] != test.sent {
			t.Fatalf("got %d %q %q, body %v", code, out, stderr, body)
		}
	}
	client := adminTestClient(t, func(http.ResponseWriter, *http.Request) { t.Fatal("sent an invalid node setting") })
	for _, args := range [][]string{{"0"}, {"-1"}, {"129"}, {"2.5"}, {"auto", "--finalize-concurrency", "12"}, {"automatic"}} {
		_, err := runNodeAdmin(client, "update", append([]string{"storage-node", "--finalize-concurrency"}, args...))
		if err == nil || !strings.Contains(err.Error(), "--finalize-concurrency") {
			t.Fatalf("accepted %v: %v", args, err)
		}
	}
}
