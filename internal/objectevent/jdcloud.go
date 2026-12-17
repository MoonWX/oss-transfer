package objectevent

import (
	"encoding/json"
	"strings"
)

// DecodeJDCloud preserves literal names and the common signed rule ID.
// Keep this format separate from Decode: a generic S3 receiver must not
// apply form decoding to JD keys or accept a JD event without a rule.
func DecodeJDCloud(raw []byte) (string, []Event, error) {
	rule, events, _, err := jdRecords(raw)
	return rule, events, err
}

// JDCloudHints emits only the validated fields needed by a direct JD Cloud
// consumer. Never forward the signed body, request identity, URLs or metadata.
// Names are literal, including plus signs and percent sequences.
func JDCloudHints(raw []byte, rule, bucket, prefix string) ([]byte, error) {
	id, events, rows, err := jdRecords(raw)
	if err != nil || id != rule || events[0].Bucket != bucket {
		return nil, ErrFormat
	}
	var hints []object
	for n, e := range events {
		if e.Removed || !strings.HasPrefix(e.Key, prefix) {
			continue
		}
		hints = append(hints, object{
			"eventSource": "oss", "eventName": rows[n].(object).str("eventName"),
			"s3": object{
				"configurationId": id,
				"bucket":          object{"name": bucket},
				"object":          object{"key": e.Key},
			},
		})
	}
	if len(hints) == 0 {
		return nil, nil
	}
	return json.Marshal(object{"Records": hints})
}

func jdRecords(raw []byte) (string, []Event, []any, error) {
	v, err := decodeJSON(raw)
	m, _ := v.(object)
	rows, _ := m["Records"].([]any)
	if err != nil || len(rows) == 0 || m.has("keys") || m.has("events") {
		return "", nil, nil, ErrFormat
	}
	var rule string
	events := make([]Event, 0, len(rows))
	for i, value := range rows {
		row, _ := value.(object)
		ref := row.obj("s3")
		id := ref.str("configurationId")
		if i == 0 {
			rule = id
		}
		if rule == "" || rule != id || row.str("eventSource") != "oss" || row.has("oss") || row.has("tos") {
			return "", nil, nil, ErrFormat
		}
		kind := strings.TrimPrefix(row.str("eventName"), "s3:")
		switch kind {
		case "ObjectCreated:Put", "ObjectCreated:Post", "ObjectCreated:Copy", "ObjectCreated:CompleteMultipartUpload",
			"ObjectRemoved:Delete", "ObjectRemoved:DeleteMarkerCreated":
		default:
			return "", nil, nil, ErrFormat
		}
		e := objectChange(kind, ref)
		if !e.valid() || i > 0 && events[0].Bucket != e.Bucket {
			return "", nil, nil, ErrFormat
		}
		events = append(events, e)
	}
	return rule, events, rows, nil
}
