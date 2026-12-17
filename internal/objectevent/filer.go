package objectevent

import "strings"

// A SeaweedFS Filer webhook uses the original absolute path even on a
// rename. Only translate paths in the default S3 bucket namespace. Do
// not clean, URL-decode, or open any path supplied in a notification.
func decodeFiler(m object) Event {
	key := m.str("key")
	raw, ok := strings.CutPrefix(key, "/buckets/")
	if !ok || strings.ContainsRune(raw, 0) {
		return Event{}
	}
	bucket, k, ok := strings.Cut(raw, "/")
	if !ok || bucket == "" || k == "" {
		return Event{}
	}
	oldName := k[strings.LastIndexByte(k, '/')+1:]
	msg := m.obj("message")
	before, after := msg.obj("old_entry"), msg.obj("new_entry")
	e := Event{Bucket: bucket, Key: k}
	switch m.str("event_type") {
	case "create", "update":
		if after.str("name") != oldName {
			return Event{}
		}
	case "delete":
		if before.str("name") != oldName || after != nil {
			return Event{}
		}
		e.Removed = true
		return e
	case "rename":
		next := after.str("name")
		if before.str("name") != oldName || next == "" || strings.Contains(next, "/") {
			return Event{}
		}
		parent := msg.str("new_parent_path")
		if parent == "" {
			parent = key[:strings.LastIndexByte(key, '/')]
		}
		parent = strings.TrimSuffix(parent, "/") + "/"
		relative, inBucket := strings.CutPrefix(parent, "/buckets/"+bucket+"/")
		if !inBucket {
			// A move out of the bucket is only a removal on this stream.
			e.Removed = true
			return e
		}
		e.Key = relative + next
	default:
		return Event{}
	}
	if value, exists := after["is_directory"]; exists {
		folder, ok := value.(bool)
		if !ok {
			return Event{}
		}
		e.SkipProbe = folder
	}
	return e
}
