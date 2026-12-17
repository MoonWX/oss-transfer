package objectevent

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

var ErrFormat = errors.New("invalid object notification")

const MaxRecords = 1000

// Use exact JSON field names. Providers legitimately use different casing
// (e.g. Records vs events). A duplicate field must never select a different
// source bucket from the one that was checked.
type object map[string]any

// encoding/json silently replaces an unpaired UTF-16 surrogate with U+FFFD.
// That is a valid, different object name. Reject the malformed input instead.
func validUnicodeEscapes(raw []byte) bool {
	for i := bytes.IndexByte(raw, '\\'); i >= 0; i = bytes.IndexByte(raw, '\\') {
		raw = raw[i+1:]
		if len(raw) < 1 {
			return false
		}
		if raw[0] != 'u' {
			raw = raw[1:]
			continue
		}
		if len(raw) < 5 {
			return false
		}
		code, err := strconv.ParseUint(string(raw[1:5]), 16, 16)
		if err != nil {
			return false
		}
		raw = raw[5:]
		if code < 0xd800 || code > 0xdfff {
			continue
		}
		if code > 0xdbff || len(raw) < 6 || raw[0] != '\\' || raw[1] != 'u' {
			return false
		}
		next, err := strconv.ParseUint(string(raw[2:6]), 16, 16)
		if err != nil || next < 0xdc00 || next > 0xdfff {
			return false
		}
		raw = raw[6:]
	}
	return true
}

func decodeJSON(raw []byte) (any, error) {
	if len(raw) > 2<<20 || !utf8.Valid(raw) || !validUnicodeEscapes(raw) {
		return nil, ErrFormat
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	remaining := 160000
	var value func(int) (any, error)
	value = func(depth int) (any, error) {
		remaining--
		if depth > 24 || remaining < 0 {
			return nil, ErrFormat
		}
		t, err := d.Token()
		if err != nil {
			return nil, ErrFormat
		}
		switch t {
		case json.Delim('{'):
			obj := object{}
			for d.More() {
				key, e := d.Token()
				name, ok := key.(string)
				if e != nil || !ok {
					return nil, ErrFormat
				}
				if _, seen := obj[name]; seen {
					return nil, ErrFormat
				}
				v, e := value(depth + 1)
				if e != nil {
					return nil, e
				}
				obj[name] = v
			}
			if last, e := d.Token(); e != nil || last != json.Delim('}') {
				return nil, ErrFormat
			}
			return obj, nil
		case json.Delim('['):
			var list []any
			for d.More() {
				if len(list) >= MaxRecords {
					return nil, ErrFormat
				}
				item, e := value(depth + 1)
				if e != nil {
					return nil, e
				}
				list = append(list, item)
			}
			if last, e := d.Token(); e != nil || last != json.Delim(']') {
				return nil, ErrFormat
			}
			return list, nil
		default:
			return t, nil
		}
	}
	v, err := value(0)
	if err != nil {
		return nil, err
	}
	if _, err = d.Token(); err != io.EOF {
		return nil, ErrFormat
	}
	return v, nil
}

func (e Event) valid() bool {
	if e.Bucket == "" || len(e.Bucket) > 255 || strings.ContainsRune(e.Bucket, 0) {
		return false
	}
	return e.Test || (e.Key != "" && len(e.Key) <= 1024 && !strings.ContainsRune(e.Key, 0) && utf8.ValidString(e.Key))
}

func (m object) obj(name string) object { v, _ := m[name].(object); return v }
func (m object) str(name string) string { v, _ := m[name].(string); return v }
func (m object) has(name string) bool   { _, ok := m[name]; return ok }

func unpack(raw []byte) (any, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || len(raw) > 2<<20 {
		return nil, ErrFormat
	}
	if raw[0] != '{' && raw[0] != '[' {
		b, err := base64.StdEncoding.DecodeString(string(raw))
		if err != nil {
			return nil, ErrFormat
		}
		raw = b
	}
	return decodeJSON(raw)
}

// Decode consumes provider payloads from authenticated receivers. Unwrap only
// known delivery envelopes and never issue network calls (including to URLs
// included in subscription messages).
func Decode(provider string, raw []byte) ([]Event, error) {
	var v any
	var err error
	if provider == Aliyun {
		v, err = unpack(raw)
	} else {
		v, err = decodeJSON(raw)
	}
	if err != nil {
		return nil, ErrFormat
	}
	root, _ := v.(object)
	return decodeEnvelope(provider, root, v)
}

// DecodeBridge preserves the four original authenticated CLI payloads. A
// public endpoint never infers a provider from request data.
func DecodeBridge(raw []byte) ([]Event, error) {
	value, err := decodeJSON(raw)
	m, ok := value.(object)
	if err != nil || !ok {
		return nil, ErrFormat
	}
	provider := ""
	switch {
	case m.has("Service") || m.has("Event"):
		if m.has("keys") || m.has("events") || m.has("Records") || m.str("Service") != "Amazon S3" || m.str("Event") != "s3:TestEvent" {
			return nil, ErrFormat
		}
		provider = AWS
	case m.has("keys"):
		provider = Webhook
	case m.has("bucket") || m.has("Bucket") || m.has("Message") || m.has("Type"):
		return nil, ErrFormat
	case m.has("Records"):
		provider = AWS
	case m.has("events"):
		rows, _ := m["events"].([]any)
		if len(rows) == 0 {
			return nil, ErrFormat
		}
		first, _ := rows[0].(object)
		switch first.str("eventSource") {
		case "acs:oss":
			provider = Aliyun
		case "tos":
			provider = Volcengine
		default:
			return nil, ErrFormat
		}
	default:
		return nil, ErrFormat
	}
	return decodeEnvelope(provider, m, value)
}

func decodeEnvelope(provider string, root object, v any) ([]Event, error) {
	var err error
	if root != nil {
		if root.has("keys") && provider != Webhook || root.has("Records") && root.has("events") {
			return nil, ErrFormat
		}
		switch {
		case provider == Aliyun && root.has("Message"), provider == Qiniu && root.has("Message"), provider == AWS && root.str("Type") == "Notification":
			if root.has("Records") || root.has("events") {
				return nil, ErrFormat
			}
			v, err = unpack([]byte(root.str("Message")))
		case provider == Huawei && root.has("message"):
			if root.has("Records") {
				return nil, ErrFormat
			}
			v, err = decodeJSON([]byte(root.str("message")))
		case provider == Volcengine && root.str("type") == "faas.tos.event":
			v = root.obj("data")
			if rawData := root.str("data"); rawData != "" {
				v, err = unpack([]byte(rawData))
			}
		}
		if err != nil {
			return nil, ErrFormat
		}
	}
	var out []Event
	appendEvent := func(e Event) bool {
		if len(out) >= MaxRecords || !e.valid() || (len(out) > 0 && out[0].Bucket != e.Bucket) {
			return false
		}
		out = append(out, e)
		return true
	}
	list, ok := v.([]any)
	if !ok {
		list = []any{v}
	}
	for _, item := range list {
		m, ok := item.(object)
		if !ok {
			return nil, ErrFormat
		}
		if m.has("Records") && m.has("events") || m.has("keys") && provider != Webhook {
			return nil, ErrFormat
		}
		if provider == Webhook {
			keys, _ := m["keys"].([]any)
			if len(keys) == 0 || m.has("Records") || m.has("events") {
				return nil, ErrFormat
			}
			for _, v := range keys {
				k, _ := v.(string)
				if !appendEvent(Event{Bucket: m.str("bucket"), Key: k}) {
					return nil, ErrFormat
				}
			}
			continue
		}
		if m.has("Records") || m.has("events") {
			name := "Records"
			if m.has("events") {
				name = "events"
			}
			if (name == "Records" && provider != AWS && provider != S3 && provider != MinIO && provider != Ceph && provider != Tencent && provider != Huawei) ||
				(name == "events" && provider != Aliyun && provider != Volcengine && provider != Backblaze && provider != Baidu) {
				return nil, ErrFormat
			}
			rows, _ := m[name].([]any)
			if len(rows) == 0 {
				return nil, ErrFormat
			}
			for _, v := range rows {
				r, _ := v.(object)
				if !appendEvent(decodeRecord(provider, r)) {
					return nil, ErrFormat
				}
			}
		} else if !appendEvent(decodeRecord(provider, m)) {
			return nil, ErrFormat
		}
	}
	if len(out) == 0 {
		return nil, ErrFormat
	}
	return out, nil
}

func objectChange(kind string, ref object) Event {
	e := Event{Bucket: ref.obj("bucket").str("name"), Key: ref.obj("object").str("key")}
	switch {
	case kind == "ObjectCreated:InitiateMultipartUpload" || kind == "ObjectCreated:UploadPart" || kind == "ObjectCreated:UploadPartCopy" || kind == "ObjectCreated:CreateMultipartUpload":
		e.SkipProbe = true
	case strings.HasPrefix(kind, "ObjectCreated:") && len(kind) > len("ObjectCreated:"):
	case strings.HasPrefix(kind, "ObjectRemoved:"), strings.HasPrefix(kind, "ObjectDelete:"), strings.HasPrefix(kind, "ObjectDeleted:"), kind == "ObjectRemoved", strings.HasPrefix(kind, "ObjectRemove:"):
		e.Removed = true
	default:
		return Event{}
	}
	return e
}

// S3 Records and OBS encode names as application/x-www-form-urlencoded.
// Decode exactly once. Literal providers such as JD Cloud and TOS must
// preserve both '+' and percent sequences verbatim.
func decodedFormKey(e Event) Event {
	k, err := url.QueryUnescape(e.Key)
	if err != nil {
		return Event{}
	}
	e.Key = k
	return e
}

func decodeRecord(provider string, m object) Event {
	name, src := m.str("eventName"), m.str("eventSource")
	// Reject ambiguous records instead of choosing one of two payloads.
	format := ""
	for _, field := range []string{"s3", "oss", "tos", "obs", "cos"} {
		if m.has(field) {
			if format != "" {
				return Event{}
			}
			format = field
		}
	}
	switch provider {
	case AWS, S3, MinIO, Ceph:
		if provider == AWS && m.str("source") == "aws.s3" {
			d := m.obj("detail")
			switch m.str("detail-type") {
			case "Object Created":
				return objectChange("ObjectCreated:EventBridge", d)
			case "Object Deleted":
				return objectChange("ObjectRemoved:EventBridge", d)
			}
			return Event{}
		}
		if (provider == AWS || provider == S3) && m.str("Service") == "Amazon S3" && m.str("Event") == "s3:TestEvent" {
			return Event{Bucket: m.str("Bucket"), Test: true}
		}
		if (provider == AWS && src != "aws:s3") || (provider == MinIO && src != "minio:s3" && src != "aws:s3") ||
			(provider == Ceph && src != "ceph:s3" && src != "aws:s3") || (provider == S3 && !strings.HasSuffix(src, ":s3")) {
			return Event{}
		}
		e := objectChange(strings.TrimPrefix(name, "s3:"), m.obj("s3"))
		if provider == Ceph {
			return e
		}
		return decodedFormKey(e)
	case Aliyun:
		if m.str("source") == "acs.oss" && strings.HasPrefix(m.str("type"), "oss:") {
			d := m.obj("data")
			kind := strings.TrimPrefix(m.str("type"), "oss:")
			if d.str("eventSource") != "" && d.str("eventSource") != "acs:oss" || d.str("eventName") != "" && d.str("eventName") != kind {
				return Event{}
			}
			return objectChange(kind, d.obj("oss"))
		}
		if src == "acs:oss" {
			return objectChange(strings.TrimPrefix(name, "oss:"), m.obj("oss"))
		}
	case Volcengine:
		if src == "tos" || src == "volc:tos" {
			return objectChange(strings.TrimPrefix(name, "tos:"), m.obj("tos"))
		}
	case Huawei:
		if src == "OBS" || src == "obs" || src == "huaweicloud:obs" {
			return decodedFormKey(objectChange(strings.TrimPrefix(name, "obs:"), m.obj("obs")))
		}
	case Tencent:
		return decodeCOS(m)
	case SeaweedFS:
		return decodeFiler(m)
	case Ksyun:
		if m.str("source") == "kcs:ks3" && strings.HasPrefix(m.str("type"), "ks3:") {
			return objectChange(strings.TrimPrefix(m.str("type"), "ks3:"), m.obj("data").obj("ks3"))
		}
	case Baidu:
		ref := m.obj("content")
		if o := m.str("eventOrigin"); o != "" && o != "bos:realtime" {
			return Event{}
		}
		switch m.str("eventType") {
		case "PutObject", "PostObject", "CopyObject", "AppendObject", "CompleteMultipartUpload":
			return Event{Bucket: ref.str("bucket"), Key: ref.str("object")}
		case "DeleteObject", "DeleteMultipleObjects":
			return Event{Bucket: ref.str("bucket"), Key: ref.str("object"), Removed: true}
		}
	case Qiniu:
		switch m.str("event") {
		case "put", "mkfile", "fetch":
			return Event{Bucket: m.str("bucket"), Key: m.str("key")}
		case "copy", "move":
			return Event{Bucket: m.str("dest_bucket"), Key: m.str("dest_key")}
		case "delete":
			return Event{Bucket: m.str("bucket"), Key: m.str("key"), Removed: true}
		}
	case Cloudflare:
		switch m.str("action") {
		case "PutObject", "CopyObject", "CompleteMultipartUpload":
			return Event{Bucket: m.str("bucket"), Key: m.obj("object").str("key")}
		case "DeleteObject", "LifecycleDeletion":
			return Event{Bucket: m.str("bucket"), Key: m.obj("object").str("key"), Removed: true}
		}
	case Backblaze:
		kind := m.str("eventType")
		deleted := strings.HasPrefix(kind, "b2:ObjectDeleted:") || strings.HasPrefix(kind, "b2:ObjectRemoved:")
		if deleted || strings.HasPrefix(kind, "b2:ObjectCreated:") {
			return Event{Bucket: m.str("bucketName"), Key: m.str("objectName"), Removed: deleted}
		}
	case Oracle:
		if m.str("source") != "objectstorage" {
			return Event{}
		}
		kind := m.str("eventType")
		switch kind {
		case "com.oraclecloud.objectstorage.createobject", "com.oraclecloud.objectstorage.updateobject", "com.oraclecloud.objectstorage.deleteobject":
			d := m.obj("data")
			return Event{Bucket: d.obj("additionalDetails").str("bucketName"), Key: d.str("resourceName"), Removed: strings.HasSuffix(kind, ".deleteobject")}
		}
	case GCS:
		a := m.obj("message").obj("attributes")
		kind := a.str("eventType")
		switch kind {
		case "OBJECT_FINALIZE", "OBJECT_DELETE", "OBJECT_ARCHIVE":
			return Event{Bucket: a.str("bucketId"), Key: a.str("objectId"), Removed: kind != "OBJECT_FINALIZE"}
		}
		kind = m.str("type")
		switch kind {
		case "google.cloud.storage.object.v1.finalized", "google.cloud.storage.object.v1.deleted", "google.cloud.storage.object.v1.archived":
			d := m.obj("data")
			return Event{Bucket: d.str("bucket"), Key: d.str("name"), Removed: !strings.HasSuffix(kind, ".finalized")}
		}
	case Azure:
		return decodeAzure(m)
	}
	return Event{}
}
func decodeCOS(m object) Event {
	obj, ev := m.obj("cos"), m.obj("event")
	if ev.str("eventSource") != "qcs::cos" {
		return Event{}
	}
	b := obj.obj("cosBucket")
	app := b.str("appid")
	if n, ok := b["appid"].(json.Number); ok {
		app = n.String()
	}
	if app == "" || strings.Trim(app, "0123456789") != "" || b.str("name") == "" {
		return Event{}
	}
	base := strings.TrimSuffix(b.str("name"), "-"+app)
	prefix := "/" + app + "/" + base + "/"
	key, ok := strings.CutPrefix(obj.obj("cosObject").str("key"), prefix)
	if !ok {
		return Event{}
	}
	key, err := url.QueryUnescape(key)
	if err != nil {
		return Event{}
	}
	e := Event{Bucket: base + "-" + app, Key: key}
	switch kind := ev.str("eventName"); {
	case kind == "cos:ObjectCreated:UploadPart" || kind == "cos:ObjectCreated:InitiateMultipartUpload":
		e.SkipProbe = true
		return e
	case strings.HasPrefix(kind, "cos:ObjectCreated:"):
		return e
	case strings.HasPrefix(kind, "cos:ObjectRemove:"), strings.HasPrefix(kind, "cos:ObjectRemoved:"):
		e.Removed = true
		return e
	}
	return Event{}
}
func decodeAzure(m object) Event {
	kind := m.str("eventType")
	if kind == "" {
		kind = m.str("type")
	}
	if kind != "Microsoft.Storage.BlobCreated" && kind != "Microsoft.Storage.BlobDeleted" {
		return Event{}
	}
	// Only parse the container and blob. Never request the supplied URL.
	u, err := url.Parse(m.obj("data").str("url"))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return Event{}
	}
	container, k, ok := strings.Cut(strings.TrimPrefix(u.Path, "/"), "/")
	if !ok {
		return Event{}
	}
	return Event{Bucket: container, Key: k, Removed: kind == "Microsoft.Storage.BlobDeleted"}
}

// AzureValidation accepts only the Event Grid validation envelope, without
// following the optional URL in its data object.
func AzureValidation(raw []byte) (string, error) {
	v, err := decodeJSON(raw)
	if err != nil {
		return "", ErrFormat
	}
	list, _ := v.([]any)
	if len(list) != 1 {
		return "", ErrFormat
	}
	item, _ := list[0].(object)
	code := item.obj("data").str("validationCode")
	if item.str("eventType") != "Microsoft.EventGrid.SubscriptionValidationEvent" || code == "" || len(code) > 256 {
		return "", ErrFormat
	}
	return code, nil
}
