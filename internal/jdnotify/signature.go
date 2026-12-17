// Package jdnotify verifies JD Cloud OSS callbacks. No certificate URL or
// other data received over HTTP is ever used to open a network connection.
package jdnotify

import (
	"bytes"
	"crypto"
	"crypto/md5" // JD Cloud NS signs the Content-MD5 header.
	"crypto/rsa"
	"crypto/sha1" // Required by the provider's SHA1withRSA protocol.
	"crypto/x509"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Public certificate from https://nstest.oss.cn-north-1.jcloudcs.com/x509_public_certificate.pem
// SPKI SHA-256 98647bc30bddd8918c7e1f83923d324ee2b11469b0b0c5217aa1d129c9d2fa68.
// Pin the key locally. Other OSS users can also own buckets on this domain.
//
//go:embed jdcloud.crt
var certificate []byte

type Verifier struct {
	public      *rsa.PublicKey
	from, until time.Time
}

// NewVerifier takes a trusted PEM file chosen locally, never from a callback.
// A nil argument uses the bundled JD Cloud NS certificate.
func NewVerifier(data []byte) (*Verifier, error) {
	if data == nil {
		data = certificate
	}
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("invalid JD Cloud signing certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, err
	}
	public, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok || public.N.BitLen() < 2048 {
		return nil, errors.New("invalid JD Cloud signing public key")
	}
	return &Verifier{public: public, from: cert.NotBefore, until: cert.NotAfter}, nil
}

// https://docs.jdcloud.com/cn/object-storage-service/setting-signature-authentication-for-callback-server
// Reject ambiguous headers. The subscriber's secret path is part of the
// signature, so a captured notification cannot be moved to another task.
func canonical(r *http.Request) (string, bool) {
	var headers []string
	for name, values := range r.Header {
		k := strings.ToLower(name)
		if strings.HasPrefix(k, "x-jdcloud-") {
			if len(values) != 1 {
				return "", false
			}
			headers = append(headers, k+":"+values[0])
		}
	}
	sort.Strings(headers)
	for _, name := range []string{"Authorization", "Date", "Content-Type", "Content-MD5", "X-Jdcloud-Message-Type", "X-Jdcloud-Signing-Cert-Url"} {
		if len(r.Header.Values(name)) != 1 || r.Header.Get(name) == "" {
			return "", false
		}
	}
	if r.Method != http.MethodPost || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.EscapedPath() != r.URL.Path || r.Header.Get("Content-Encoding") != "" {
		return "", false
	}
	return strings.Join([]string{r.Method, r.Header.Get("Content-MD5"), strings.ToLower(r.Header.Get("Content-Type")), r.Header.Get("Date"), strings.Join(headers, "\n"), r.URL.Path}, "\n"), true
}

// ValidAt lets an independent receiver withdraw from a load balancer when
// its pinned signing certificate expires, even without incoming traffic.
func (v *Verifier) ValidAt(now time.Time) bool {
	return v != nil && !now.Before(v.from) && !now.After(v.until)
}

func (v *Verifier) Verify(r *http.Request, body []byte, now time.Time) bool {
	if !v.ValidAt(now) || len(body) == 0 {
		return false
	}
	text, ok := canonical(r)
	if !ok {
		return false
	}
	date, err := time.Parse(http.TimeFormat, r.Header.Get("Date"))
	const tolerance = 5 * time.Minute
	if err != nil || now.Sub(date) > tolerance || date.Sub(now) > tolerance {
		return false
	}
	sig, err := base64.StdEncoding.DecodeString(r.Header.Get("Authorization"))
	if err != nil || len(sig) != v.public.Size() {
		return false
	}
	sum := sha1.Sum([]byte(text))
	if rsa.VerifyPKCS1v15(v.public, crypto.SHA1, sum[:], sig) != nil {
		return false
	}
	// Real OSS notifications carry the hex digest. The NS documentation
	// also uses Base64 of the hex string. Always bind the exact body bytes.
	hash := md5.Sum(body)
	want := hex.EncodeToString(hash[:])
	got := r.Header.Get("Content-MD5")
	if strings.EqualFold(got, want) {
		return true
	}
	decoded, err := base64.StdEncoding.DecodeString(got)
	return err == nil && (bytes.Equal(decoded, hash[:]) || strings.EqualFold(string(decoded), want))
}
