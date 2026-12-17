// Package objectevent describes notification formats. A notification is only
// a hint to probe the current object. It never supplies a storage URL, a
// destination, a credential or an authoritative object version.
package objectevent

const (
	JDCloud    = "jdcloud"
	AWS        = "aws"
	Aliyun     = "aliyun"
	Volcengine = "volcengine"
	Tencent    = "tencent"
	Huawei     = "huawei"
	Baidu      = "baidu"
	Ksyun      = "ksyun"
	Qiniu      = "qiniu"
	MinIO      = "minio"
	Ceph       = "ceph"
	SeaweedFS  = "seaweedfs"
	S3         = "s3"
	GCS        = "gcs"
	Azure      = "azure"
	Cloudflare = "cloudflare"
	Backblaze  = "backblaze"
	Oracle     = "oracle"
	Webhook    = "webhook"
)

// Authentication describes what the receiver actually checks. Link credentials
// are used for push services with no configurable header. Neither a provider
// name nor a JSON envelope is proof of identity.
type Authentication string

const (
	Signed      Authentication = "jdcloud-signature"
	Link        Authentication = "url"
	Header      Authentication = "header"
	TokenHeader                = "X-Oss-Transfer-Token"
)

func Auth(provider string) Authentication {
	switch provider {
	case JDCloud:
		return Signed
	case Aliyun, Baidu, Ksyun, Qiniu, Ceph, Azure, GCS:
		return Link
	case AWS, Volcengine, Tencent, Huawei, MinIO, SeaweedFS, S3, Cloudflare, Backblaze, Oracle, Webhook:
		return Header
	}
	return ""
}

type Event struct {
	Bucket, Key string
	Removed     bool
	Test        bool
	SkipProbe   bool
}
