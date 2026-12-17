package objectevent

import (
	"bytes"
	"strings"
	"testing"
)

func TestJDCloudHintsRedactAndScope(t *testing.T) {
	const original = `{"eventSource":"oss","eventName":"s3:ObjectCreated:Copy","userIdentity":"private","s3":{"configurationId":"watch","bucket":{"name":"photos"},"object":{"key":"in/中文 +%2F.bin","eTag":"private","url":"https://example.org/private"}}}`
	body := func(more string) []byte {
		return []byte(`{"Records":[` + original + "," + more + `],"signature":"private"}`)
	}
	remove := strings.Replace(original, "ObjectCreated:Copy", "ObjectRemoved:Delete", 1)
	outside := strings.Replace(original, "in/中文", "incoming/other", 1)
	raw := body(remove + "," + outside)
	got, err := JDCloudHints(raw, "watch", "photos", "in/")
	if err != nil || bytes.Contains(got, []byte("private")) || !bytes.Contains(got, []byte("s3:ObjectCreated:Copy")) {
		t.Fatal(err, string(got))
	}
	id, events, err := DecodeJDCloud(got)
	if err != nil || id != "watch" || len(events) != 1 || events[0].Key != "in/中文 +%2F.bin" {
		t.Fatal(id, events, err)
	}
	for _, input := range [][]byte{
		body(strings.Replace(original, "photos", "other", 1)),
		body(strings.Replace(original, "watch", "other", 1)),
		body(strings.Replace(original, `"key":`, `"key":"in/extra","key":`, 1)),
		[]byte(`{"Records":[]}`),
	} {
		if data, err := JDCloudHints(input, "watch", "photos", "in/"); err == nil || data != nil {
			t.Fatal("a malformed batch was partially admitted")
		}
	}
	if data, err := JDCloudHints(raw, "watch", "photos", "no-match/"); err != nil || len(data) != 0 {
		t.Fatal("unrelated prefix published")
	}
	for _, pair := range [][2]string{{"wrong", "photos"}, {"watch", "other"}} {
		if data, err := JDCloudHints(raw, pair[0], pair[1], ""); err == nil || data != nil {
			t.Fatal("wrong destination")
		}
	}
}
