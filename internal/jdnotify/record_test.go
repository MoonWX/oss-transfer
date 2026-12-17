package jdnotify

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
)

func TestDefaultJDCloudPin(t *testing.T) {
	v, err := NewVerifier(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(v.public)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(der)
	if hex.EncodeToString(hash[:]) != "98647bc30bddd8918c7e1f83923d324ee2b11469b0b0c5217aa1d129c9d2fa68" {
		t.Fatal("unexpected pinned signer")
	}
	if _, err = NewVerifier([]byte("bad certificate")); err == nil {
		t.Fatal("invalid override accepted")
	}
}
func TestJDCloudLiteralKeys(t *testing.T) {
	rec := func(source, event, rule string) string {
		return fmt.Sprintf(`{"eventSource":%q,"eventName":%q,"s3":{"configurationId":%q,"bucket":{"name":"source"},"object":{"key":"prefix/probe +中文%%2F.bin","size":999,"versionId":"old"}}}`, source, event, rule)
	}
	for _, kind := range []string{"Put", "Post", "Copy", "CompleteMultipartUpload"} {
		rule, events, err := Decode([]byte(`{"Records":[` + rec("oss", "s3:ObjectCreated:"+kind, "rule") + "," + rec("oss", "s3:ObjectRemoved:Delete", "rule") + "]}"))
		if err != nil || rule != "rule" || len(events) != 2 || !events[1].Removed || events[0].Key != "prefix/probe +中文%2F.bin" || events[0].Removed || events[0].Bucket != "source" {
			t.Fatal(rule, events, err)
		}
	}
	good := rec("oss", "s3:ObjectCreated:Put", "rule")
	for _, bad := range []string{
		`{}`, `{"keys":["x"],"bucket":"source"}`, `{"Records":[]}`,
		`{"Records":[` + strings.Replace(good, `"key":`, `"key":"other","key":`, 1) + `]}`,
		`{"Records":[` + strings.Replace(good, "prefix/", `prefix/\ud800`, 1) + `]}`,
		`{"Records":[` + good + `],"keys":[]}`,
		`{"Records":[` + good + "," + strings.Replace(good, "source", "other", 1) + "]}",
		`{"Records":[` + good + "," + rec("oss", "s3:ObjectCreated:Put", "rule2") + "]}",
		`{"Records":[` + rec("aws:s3", "s3:ObjectCreated:Put", "rule") + "]}",
		`{"Records":[` + rec("oss", "s3:ObjectCreated:MadeUp", "rule") + "]}",
		`{"Records":[` + rec("oss", "s3:ObjectAccessed:Get", "rule") + "]}",
		`{"Records":[` + rec("oss", "s3:ObjectCreated:Put", "") + "]}",
	} {
		if _, events, err := Decode([]byte(bad)); err == nil || len(events) != 0 {
			t.Fatal(bad, events, err)
		}
	}
}
