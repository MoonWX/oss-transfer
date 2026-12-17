package objectevent

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestProviderEnvelopes(t *testing.T) {
	const (
		ref     = `{"bucket":{"name":"photos"},"object":{"key":"a +%2F中文"}}`
		encoded = `{"bucket":{"name":"photos"},"object":{"key":"a+%2B%252F%E4%B8%AD%E6%96%87"}}`
		key     = "a +%2F中文"
		s3      = `{"Records":[{"eventName":"ObjectCreated:Put","eventSource":"aws:s3","s3":` + encoded + `}]}`
		ali     = `{"events":[{"eventSource":"acs:oss","eventName":"ObjectCreated:PutObject","oss":` + ref + `}]}`
		vol     = `{"events":[{"eventSource":"tos","eventName":"tos:ObjectCreated:Copy","tos":` + ref + `}]}`
		obs     = `{"Records":[{"eventName":"ObjectCreated:Put","eventSource":"OBS","obs":` + encoded + `}]}`
	)
	quote := func(s string) string { v, _ := json.Marshal(s); return string(v) }
	b64 := base64.StdEncoding.EncodeToString([]byte(ali))
	for _, c := range []struct{ p, raw string }{
		{AWS, s3}, {AWS, `{"Type":"Notification","Message":` + quote(s3) + `}`},
		{AWS, `{"source":"aws.s3","detail-type":"Object Created","detail":` + ref + `}`},
		{Aliyun, ali}, {Aliyun, b64}, {Aliyun, `{"Message":"` + b64 + `"}`}, {Aliyun, `{"source":"acs.oss","type":"oss:ObjectCreated:AppendObject","data":{"eventSource":"acs:oss","eventName":"ObjectCreated:AppendObject","oss":` + ref + `}}`},
		{Volcengine, vol}, {Volcengine, `{"type":"faas.tos.event","data":` + vol + `}`},
		{Tencent, `{"Records":[{"event":{"eventSource":"qcs::cos","eventName":"cos:ObjectCreated:Post"},"cos":{"cosBucket":{"name":"photos","appid":123},"cosObject":{"key":"/123/photos/a+%2B%252F中文"}}}]}`},
		{Huawei, obs}, {Huawei, `{"type":"Notification","message":` + quote(obs) + `}`},
		{Baidu, `{"events":[{"eventOrigin":"bos:realtime","eventType":"PutObject","content":{"bucket":"photos","object":"a +%2F中文"}}]}`},
		{Ksyun, `{"source":"kcs:ks3","type":"ks3:ObjectCreated:PutObject","data":{"ks3":` + ref + `}}`},
		{Qiniu, `{"Message":` + quote(`{"event":"mkfile","bucket":"photos","key":"a +%2F中文"}`) + `}`},
		{Qiniu, `{"event":"copy","bucket":"src","key":"original","dest_bucket":"photos","dest_key":"a +%2F中文"}`},
		{MinIO, strings.NewReplacer("aws:s3", "minio:s3", "ObjectCreated:Put", "s3:ObjectCreated:Put").Replace(s3)},
		{SeaweedFS, `{"event_type":"create","key":"/buckets/photos/a +%2F中文","message":{"new_entry":{"name":"a +%2F中文"}}}`},
		{Ceph, `{"Records":[{"eventSource":"ceph:s3","eventName":"ObjectCreated:CompleteMultipartUpload","s3":` + ref + `}]}`},
		{S3, s3}, {S3, strings.Replace(s3, "aws:s3", "custom:s3", 1)},
		{GCS, `{"message":{"attributes":{"eventType":"OBJECT_FINALIZE","bucketId":"photos","objectId":"a +%2F中文"}}}`},
		{GCS, `{"type":"google.cloud.storage.object.v1.finalized","data":{"bucket":"photos","name":"a +%2F中文"}}`},
		{Azure, `[{"eventType":"Microsoft.Storage.BlobCreated","data":{"url":"https://example.invalid/photos/a%20+%252F中文"}}]`},
		{Cloudflare, `{"action":"CopyObject","bucket":"photos","object":{"key":"a +%2F中文"}}`},
		{Backblaze, `{"events":[{"eventType":"b2:ObjectCreated:Upload","bucketName":"photos","objectName":"a +%2F中文"}]}`},
		{Oracle, `{"eventType":"com.oraclecloud.objectstorage.createobject","source":"objectstorage","data":{"additionalDetails":{"bucketName":"photos"},"resourceName":"a +%2F中文"}}`},
		{Webhook, `{"bucket":"photos","keys":["a +%2F中文"]}`},
	} {
		t.Run(c.p, func(t *testing.T) {
			bucket := "photos"
			if c.p == Tencent {
				bucket += "-123"
			}
			out, err := Decode(c.p, []byte(c.raw))
			if Auth(c.p) == "" || err != nil || len(out) != 1 || out[0] != (Event{Bucket: bucket, Key: key}) {
				t.Fatal(out, err)
			}
		})
	}
}
func TestCallbackMixedAndAmbiguousInput(t *testing.T) {
	for _, c := range []struct{ p, raw string }{
		{Webhook, `{"bucket":"a","bucket":"b","keys":["k"]}`},
		{Webhook, `{"bucket":"a","keys":["k",null]}`},
		{Webhook, `{"bucket":"a","keys":["ok"]}{}`},
		{Webhook, `{"bucket":"a","keys":["ok"],"events":[]}`},
		{Webhook, `[{"bucket":"a","keys":["k"]},{"bucket":"b","keys":["k"]}]`},
		{Webhook, `{"bucket":"a","keys":[` + strings.Repeat(`"q",`, 1000) + `"q"]}`},
		{Webhook, strings.Repeat("[", 90) + strings.Repeat("]", 90)},
		{Webhook, `{"bucket":"a","keys":["` + string([]byte{0xfe}) + `"]}`},
		{JDCloud, `{"bucket":"a","keys":["k"]}`},
		{AWS, `{"Type":"SubscriptionConfirmation","SubscribeURL":"https://example.invalid"}`},
		{AWS, `{"Records":[{"eventSource":"minio:s3","eventName":"s3:ObjectCreated:Put","s3":{"bucket":{"name":"a"},"object":{"key":"x"}}}]}`},
		{MinIO, `{"Records":[{"eventSource":"minio:s3","eventName":"s3:ObjectCreated:Put","s3":{"bucket":{"name":"a"},"object":{"key":"%xy"}}}]}`},
		{Aliyun, `{"events":[{"eventName":"tos:ObjectCreated:Copy","eventSource":"tos","tos":{"bucket":{"name":"a"},"object":{"key":"x"}}}]}`},
		{Azure, `[{"eventType":"Microsoft.Storage.BlobCreated","data":{"url":"https://example.invalid/a/b?signature=invalid"}}]`},
		{Tencent, `{"Records":[{"event":{"eventSource":"qcs::cos","eventName":"cos:ObjectCreated:Put"},"cos":{"cosBucket":{"name":"photos","appid":"123"},"cosObject":{"key":"/456/photos/k"}}}]}`},
		{"x", `{"bucket":"a","keys":["k"]}`},
	} {
		if result, err := Decode(c.p, []byte(c.raw)); err == nil || result != nil {
			t.Fatal(c.p, result, err)
		}
	}
	e, err := Decode(AWS, []byte(`{"Service":"Amazon S3","Event":"s3:TestEvent","Bucket":"b"}`))
	if err != nil || len(e) != 1 || !e[0].Test || e[0].Bucket != "b" {
		t.Fatal(e, err)
	}
	e, err = Decode(Volcengine, []byte(`{"events":[{"eventSource":"tos","eventName":"tos:ObjectRemoved:Delete","tos":{"bucket":{"name":"photos"},"object":{"key":"old"}}}]}`))
	if err != nil || len(e) != 1 || !e[0].Removed {
		t.Fatal(e, err)
	}
	valid := `[{"eventType":"Microsoft.EventGrid.SubscriptionValidationEvent","data":{"validationCode":"secret","validationUrl":"https://example.invalid"}}]`
	if code, err := AzureValidation([]byte(valid)); err != nil || code != "secret" {
		t.Fatal(err)
	}
	if _, err := AzureValidation([]byte(strings.Replace(valid, "SubscriptionValidationEvent", "Other", 1))); err == nil {
		t.Fatal("wrong challenge type")
	}
}

func TestIncompleteMultipartIsIgnoredUntilPublished(t *testing.T) {
	for _, name := range []string{"InitiateMultipartUpload", "CreateMultipartUpload", "UploadPart", "UploadPartCopy", "CompleteMultipartUpload"} {
		data := []byte(`{"events":[{"eventSource":"acs:oss","eventName":"ObjectCreated:` + name + `","oss":{"bucket":{"name":"photos"},"object":{"key":"ready"}}}]}`)
		for _, decode := range []func([]byte) ([]Event, error){DecodeBridge, func(raw []byte) ([]Event, error) { return Decode(Aliyun, raw) }} {
			got, err := decode(data)
			if err != nil || len(got) != 1 || got[0].SkipProbe != (name != "CompleteMultipartUpload") {
				t.Fatal(name, got, err)
			}
		}
	}
}

func TestObjectKeyUnicodeMustBeUnambiguous(t *testing.T) {
	for _, key := range []string{`abc\ud800`, `\udc01`, `\ud800\r`, `\ud800\u0000`, `\ud800\ud801`, `\ud800\\udc00`} {
		data := []byte(`{"bucket":"photos","keys":["` + key + `"]}`)
		if _, err := DecodeBridge(data); err == nil {
			t.Fatal("accepted malformed surrogate", key)
		}
	}
	data := []byte(`{"bucket":"photos","keys":["\ud83d\udcf7","a\\ud800","\ufffd"]}`)
	events, err := Decode(Webhook, data)
	if err != nil || len(events) != 3 || events[0].Key != "📷" || events[1].Key != `a\ud800` || events[2].Key != "�" {
		t.Fatal(events, err)
	}
}

func TestProviderBridgeDistinguishesLiteralAndFormKeys(t *testing.T) {
	raw := []byte(`{"Records":[{"eventSource":"OBS","eventName":"ObjectCreated:Put","obs":{"bucket":{"name":"test"},"object":{"key":"TEST%2F%E4%B8%AD+%E6%96%87%2B%252F.jpg"}}}]}`)
	events, err := Decode(Huawei, raw)
	if err != nil || len(events) != 1 || events[0].Key != "TEST/中 文+%2F.jpg" {
		t.Fatal(events, err)
	}
	for _, bad := range []string{
		`{"Service":"Amazon S3","Event":"s3:TestEvent","Bucket":"bucket","keys":["bad"]}`,
		`{"events":[{"eventSource":"acs:oss","eventName":"ObjectCreated:PutObject","oss":{"bucket":{"name":"photos"},"object":{"key":"key"}},"s3":{}}]}`,
		`{"events":[{"eventSource":"tos","eventName":"tos:ObjectCreated:Put","tos":{"bucket":{"name":"photos"},"object":{"key":"key"}}}],"bucket":"wrong"}`,
	} {
		if _, err := DecodeBridge([]byte(bad)); err == nil {
			t.Fatal(bad)
		}
	}
}
