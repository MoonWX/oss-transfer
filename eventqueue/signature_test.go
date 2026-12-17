package main

import (
	"context"
	"crypto"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
)

func TestJDCloudChecksSignatureBeforeQueueing(t *testing.T) {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "test.crt")
	if err = os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	const record = `{"Records":[{"eventName":"s3:ObjectCreated:Put","eventSource":"oss","s3":{"configurationId":"watch","bucket":{"name":"photos"},"object":{"key":"目录/a +%2F&b","versionId":"old"}}}]}`
	t.Setenv("TEST_SIGNED_INPUT", ingressSecret)
	var queued []string
	s := testService(func(ctx context.Context, b []byte) error { queued = append(queued, string(b)); return nil })
	s.cfg.Ingress = &ingressConfig{Listen: "127.0.0.1:9090", TokenEnv: "TEST_SIGNED_INPUT", Provider: "jdcloud", RuleID: "watch", SigningCertificate: p}
	if err := s.cfg.Ingress.validate(); err != nil {
		t.Fatal(err)
	}
	post := func(kind, body string, at time.Time, tamper bool) *httptest.ResponseRecorder {
		path := "/events/" + ingressSecret
		md := md5.Sum([]byte(body))
		digest := hex.EncodeToString(md[:])
		date := at.Format(http.TimeFormat)
		canonical := strings.Join([]string{"POST", digest, "text/plain", date, "x-jdcloud-message-type:" + kind, "x-jdcloud-signing-cert-url:unused", path}, "\n")
		sig := sha1.Sum([]byte(canonical))
		auth, err := rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA1, sig[:])
		if err != nil {
			t.Fatal(err)
		}
		if tamper {
			body += " "
		}
		return s.request(path, body, "Content-MD5", digest, "Content-Type", "text/plain", "Date", date, "X-Jdcloud-Message-Type", kind, "X-Jdcloud-Signing-Cert-Url", "unused", "Authorization", base64.StdEncoding.EncodeToString(auth))
	}
	if r := post("SubscriptionConfirmation", "challenge", now, false); r.Code != 200 || r.Body.String() != base64.StdEncoding.EncodeToString([]byte("challenge")) {
		t.Fatal(r.Code)
	}
	for _, c := range []struct {
		data   string
		at     time.Time
		tamper bool
		code   int
	}{
		{record, now.Add(-10 * time.Minute), false, 403},
		{record, now, true, 403},
		{strings.Replace(record, "watch", "bad-rule", 1), now, false, 400},
		{record, now, false, 200},
	} {
		if got := post("Notification", c.data, c.at, c.tamper).Code; got != c.code {
			t.Fatalf("HTTP %d, want %d", got, c.code)
		}
	}
	if len(queued) != 1 || queued[0] != hint {
		t.Fatal(queued)
	}
	// The durable value can be replayed after the original signed HTTP
	// request expires. It carries no reusable cloud or task credentials.
	if raw, err := normalize("webhook", "", "photos", []byte(queued[0])); err != nil || string(raw) != hint {
		t.Fatal(err)
	}
	// Managed mode still validates the signature, then applies the
	// task-specific rule rather than a shared static rule.
	s.console = testConsole(t)
	s.console.report.Provider = "jdcloud"
	s.console.report.Prefix = ""
	snap := snapshotFor(s.console, now)
	a := &snap.Grants[0]
	a.Rule = "watch"
	a.ObjectKey = ""
	if !s.console.acceptable(snap, now) || s.console.update(snap) != nil {
		t.Fatal("invalid managed setup")
	}
	s.cfg.Ingress.RuleID = ""
	if post("SubscriptionConfirmation", "test", now, true).Code != 403 || s.console.verified[a.ID] {
		t.Fatal("unverified challenge")
	}
	if post("SubscriptionConfirmation", "test", now, false).Code != 200 || !s.console.verified[a.ID] {
		t.Fatal("missing signed confirmation")
	}
	if post("Notification", strings.Replace(record, "watch", "other", 1), now, false).Code != 400 {
		t.Fatal("wrong rule")
	}
	if post("Notification", record, now, false).Code != 200 || len(queued) != 2 {
		t.Fatal("managed delivery")
	}
	var envelope q.Envelope
	if json.Unmarshal([]byte(queued[1]), &envelope) != nil || envelope.RouteID != a.Route || envelope.CallbackID != a.ID || len(envelope.Keys) != 1 || envelope.Keys[0] != "目录/a +%2F&b" || strings.Contains(queued[1], ingressSecret) {
		t.Fatal("unexpected managed payload")
	}
}
