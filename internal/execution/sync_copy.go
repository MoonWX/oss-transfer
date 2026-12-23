package execution

import (
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"strings"

	"github.com/MoonWX/oss-transfer/internal/transferstore"
)

// SyncCopy describes a successful write for which source and destination
// tags cannot be compared directly. A multipart ETag can depend on the
// uploader's part size. Compare a tag only with the previous tag on its
// own side. No source metadata or credentials are added to the target.
type SyncCopy struct {
	Source string `json:"source"`
	Target string `json:"target"`
}

func objectTag(o transferstore.Object, version string) string {
	tag := strings.TrimSpace(o.ETag)
	if len(tag) >= 2 && tag[0] == '"' && tag[len(tag)-1] == '"' {
		tag = tag[1 : len(tag)-1]
	}
	if tag == "" || o.Key == "" || o.Size < 0 {
		return ""
	}
	if digest, ok := simpleMD5ETag(tag); ok {
		tag = digest
	}
	// Source LIST omits VersionID. A destination HEAD, like the write
	// receipt, can also identify the exact version that we published.
	if version == "null" {
		version = ""
	}
	sum := sha256.Sum256([]byte(strconv.Quote(o.Key) + ":" + strconv.FormatInt(o.Size, 10) + ":" + strconv.Quote(tag) + ":" + strconv.Quote(version)))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// CopyTags is only needed for otherwise ambiguous pairs. Ordinary MD5
// pairs continue to use the normal metadata comparison without an index.
func CopyTags(source, target transferstore.Object) (SyncCopy, bool) {
	if source.Size != target.Size {
		return SyncCopy{}, false
	}
	if _, left := simpleMD5ETag(source.ETag); left {
		if _, right := simpleMD5ETag(target.ETag); right {
			return SyncCopy{}, false
		}
	}
	return PublishedCopy(source, target)
}

// PublishedCopy identifies both sides of a confirmed write. Even a simple
// ETag may be needed later if the source switches to a multipart upload.
func PublishedCopy(source, target transferstore.Object) (SyncCopy, bool) {
	if source.Size != target.Size {
		return SyncCopy{}, false
	}
	c := SyncCopy{Source: objectTag(source, ""), Target: objectTag(target, target.VersionID)}
	return c, c.Source != "" && c.Target != ""
}

func ValidCopyTag(tag string) bool {
	if len(tag) != base64.RawURLEncoding.EncodedLen(sha256.Size) {
		return false
	}
	_, err := base64.RawURLEncoding.Strict().DecodeString(tag)
	return err == nil
}

// ChangedSinceCopy never grants an overwrite for an unrelated destination.
func (previous SyncCopy) ChangedSinceCopy(source transferstore.Object, targetTag string) bool {
	current := objectTag(source, "")
	return current != "" && previous.Source != "" && current != previous.Source && previous.Target != "" && targetTag == previous.Target
}

// SameSimpleETag is the direct equality case of the metadata policy.
// Opaque tags, even when textually identical, aren't cross-store proofs.
func SameSimpleETag(source, target transferstore.Object) bool {
	left, ok := simpleMD5ETag(source.ETag)
	if !ok || source.Size != target.Size {
		return false
	}
	right, ok := simpleMD5ETag(target.ETag)
	return ok && left == right
}

func (item Item) destinationOutdated(target transferstore.Object) bool {
	if item.PreviousCopy == nil {
		return DestinationOutdated(item.Source, target)
	}
	// A receipt-based dispatch authorizes replacing only the recorded
	// destination. Do not broaden this decision if another writer raced us.
	current, ok := CopyTags(item.Source, target)
	return ok && current.Target == item.PreviousCopy.Target && current.Source != item.PreviousCopy.Source
}
