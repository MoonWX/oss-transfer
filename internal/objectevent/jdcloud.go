package objectevent

import "strings"

// DecodeJDCloud preserves literal names and the common signed rule ID.
// Keep this format separate from Decode: a generic S3 receiver must not
// apply form decoding to JD keys or accept a JD event without a rule.
func DecodeJDCloud(raw []byte) (string, []Event, error) {
	v, err := decodeJSON(raw)
	m, _ := v.(object)
	rows, _ := m["Records"].([]any)
	if err != nil || len(rows) == 0 || m.has("keys") || m.has("events") {
		return "", nil, ErrFormat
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
			return "", nil, ErrFormat
		}
		kind := strings.TrimPrefix(row.str("eventName"), "s3:")
		switch kind {
		case "ObjectCreated:Put", "ObjectCreated:Post", "ObjectCreated:Copy", "ObjectCreated:CompleteMultipartUpload",
			"ObjectRemoved:Delete", "ObjectRemoved:DeleteMarkerCreated":
		default:
			return "", nil, ErrFormat
		}
		e := objectChange(kind, ref)
		if !e.valid() || i > 0 && events[0].Bucket != e.Bucket {
			return "", nil, ErrFormat
		}
		events = append(events, e)
	}
	return rule, events, nil
}
