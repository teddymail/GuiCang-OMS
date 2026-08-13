// Package provider defines the storage abstraction that all cloud OSS
// providers must implement. The gateway routes requests to the right
// provider instance based on the bucket name.
package provider

import (
	"context"
	"errors"
	"io"
	"net/url"
	"time"
)

// Common errors returned by providers.
var (
	ErrNotFound       = errors.New("object not found")
	ErrBucketNotFound = errors.New("bucket not configured")
	ErrExists         = errors.New("object already exists")
	ErrNotImplemented = errors.New("operation not supported by provider")
)

// ObjectInfo describes a stored object.
type ObjectInfo struct {
	Key           string            `json:"key"`
	Size          int64             `json:"size"`
	ETag          string            `json:"etag,omitempty"`
	MimeType      string            `json:"mime_type,omitempty"`
	LastModified  time.Time         `json:"last_modified,omitempty"`
	StorageClass  string            `json:"storage_class,omitempty"`
	Md5           string            `json:"md5,omitempty"`
	Region        string            `json:"region,omitempty"`
	Status        int               `json:"status,omitempty"`
	RestoreStatus int               `json:"restore_status,omitempty"`
	EndUser       string            `json:"end_user,omitempty"`
	Expiration    int64             `json:"expiration,omitempty"`
	MetaData      map[string]string `json:"metadata,omitempty"`
}

// PutOptions carries optional upload metadata.
type PutOptions struct {
	MimeType     string
	CacheControl string
	Metadata     map[string]string
	// StorageType selects the object storage class. Empty means the
	// provider default (standard). See the Storage* constants.
	StorageType string
}

// Storage class identifiers shared by the providers. Each provider maps
// them to its own storage class (Qiniu fileType, OSS/COS headers).
const (
	StorageStandard    = "standard"
	StorageInfrequent  = "infrequent"
	StorageArchive     = "archive"
	StorageDeepArchive = "deep_archive"
)

// ListOptions carries pagination and filtering for List.
type ListOptions struct {
	Prefix string
	Marker string
	Limit  int
	// Delimiter, when set (e.g. "/"), limits the listing to one level:
	// files directly under Prefix plus synthetic directory entries whose
	// keys end with the delimiter.
	Delimiter string
}

// ClampLimit normalizes a List limit to the shared page bounds: values
// <= 0 become the 100 default and the result is capped at 1000.
func ClampLimit(limit int) int {
	if limit <= 0 {
		return 100
	}
	if limit > 1000 {
		return 1000
	}
	return limit
}

// ListResult is one page of a List call. Marker is the continuation
// token for the next page; empty when there are no more items.
type ListResult struct {
	Items  []ObjectInfo
	Marker string
}

// BucketInfo describes a bucket discovered on a provider account.
type BucketInfo struct {
	Name   string `json:"name"`
	Region string `json:"region,omitempty"`
	// Domain is a usable download domain discovered on the account
	// (e.g. "<bucket>.s3.cn-north-1.qiniucs.com"). It is a hint for the
	// admin console and can be overridden per bucket.
	Domain string `json:"domain,omitempty"`
}

// SignedURLOptions carries options for private download URL generation.
type SignedURLOptions struct {
	// Domain is the download domain configured for the bucket (e.g.
	// "https://cdn.example.com"). Required for signing.
	Domain string
	// Private marks the bucket as private so the returned URL carries a
	// provider download token with a deadline.
	Private bool
	// Query is appended to the upstream URL before signing (e.g. image
	// processing styles such as imageView2/0/w/100).
	Query url.Values
}

// Provider is the pluggable storage backend interface. Every cloud OSS
// provider (Qiniu first, then AWS S3, Aliyun OSS, Tencent COS, ...) is
// expected to implement it.
type Provider interface {
	// Name returns the provider type name, e.g. "qiniu".
	Name() string

	// Put uploads an object from r. When size < 0 the total size is
	// unknown and the provider must read until EOF.
	Put(ctx context.Context, bucket, key string, r io.Reader, size int64, opts PutOptions) (*ObjectInfo, error)

	// Open returns a streaming reader for an object.
	Open(ctx context.Context, bucket, key string) (io.ReadCloser, *ObjectInfo, error)

	// Delete removes an object. ErrNotFound is returned when missing.
	Delete(ctx context.Context, bucket, key string) error

	// Copy duplicates an object to a new key, optionally in another
	// bucket of the same provider account. ErrNotFound is returned when
	// the source is missing and ErrExists when the destination exists.
	Copy(ctx context.Context, srcBucket, srcKey, dstBucket, dstKey string) (*ObjectInfo, error)

	// Move relocates an object to a new key, optionally in another
	// bucket of the same provider account. It behaves like Copy but the
	// source object is removed afterwards. ErrNotFound is returned when
	// the source is missing and ErrExists when the destination exists.
	Move(ctx context.Context, srcBucket, srcKey, dstBucket, dstKey string) (*ObjectInfo, error)

	// Stat returns object metadata without transferring the body.
	Stat(ctx context.Context, bucket, key string) (*ObjectInfo, error)

	// SignedDownloadURL issues a private, time-limited download URL that
	// points directly at the provider. It is used to redirect clients so
	// the gateway never relays large file bytes.
	SignedDownloadURL(ctx context.Context, bucket, key string, expiresAt time.Time, opts SignedURLOptions) (string, error)

	// UploadToken issues a client-side upload credential (e.g. a Qiniu
	// upload token) so mobile/web clients can upload directly.
	// storageType is one of the Storage* constants; empty is standard.
	UploadToken(ctx context.Context, bucket, key string, expiresAt time.Time, storageType string) (string, error)

	// List returns a page of objects under prefix. When marker is empty
	// the first page is returned; the next page is fetched by passing the
	// returned ListResult.Marker back in. Limit <= 0 uses a provider
	// default and is capped by the provider.
	List(ctx context.Context, bucket string, opts ListOptions) (*ListResult, error)
}

// BucketDomainer is an optional interface implemented by providers that
// need to know each bucket's download domain to build URLs for streaming
// operations such as Open.
type BucketDomainer interface {
	SetBucketDomain(bucket, domain string)
}

// BucketLister is an optional interface implemented by providers that
// can enumerate the buckets on the account (Qiniu, OSS, COS). The
// admin console uses it to offer the account's real bucket names
// instead of asking the operator to type them.
type BucketLister interface {
	ListBuckets(ctx context.Context) ([]BucketInfo, error)
}
