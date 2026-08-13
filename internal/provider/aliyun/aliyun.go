// Package aliyun implements the provider.Provider interface on top of
// Alibaba Cloud OSS (阿里云对象存储).
package aliyun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aliyun/aliyun-oss-go-sdk/oss"

	"fileservice/internal/provider"
)

// Name is the provider type name used in configuration files.
const Name = "aliyun"

// Options configures an Aliyun OSS provider instance.
type Options struct {
	AccessKey string
	SecretKey string
	// RegionID is the region endpoint prefix, e.g. "oss-cn-hangzhou".
	// When it contains ".", it is treated as the full region endpoint
	// (e.g. "oss-cn-hangzhou-internal.aliyuncs.com").
	RegionID string
	UseHTTPS bool
	// Endpoint is the region endpoint suffix. Defaults to "aliyuncs.com".
	Endpoint string
	// CustomDomain, when set, switches the provider to CNAME mode: all
	// bucket requests go through this domain instead of
	// <bucket>.<region>.<suffix>.
	CustomDomain string
	// Internal uses the aliyun intranet endpoint
	// (<region>-internal.aliyuncs.com) so gateways deployed inside
	// Alibaba Cloud talk to OSS over the private network.
	Internal bool
	// DownloadTimeout bounds a single streaming download made by Open.
	DownloadTimeout time.Duration
}

// Provider talks to one Aliyun OSS account. It is safe for concurrent use.
type Provider struct {
	accessKey    string
	secretKey    string
	regionID     string // e.g. "oss-cn-hangzhou"
	useHTTPS     bool
	endpoint     string // region endpoint suffix, e.g. "aliyuncs.com"
	customDomain string
	internal     bool
	transport    *http.Transport

	mu      sync.RWMutex
	clients map[string]*oss.Client // key: endpoint (per region / CNAME)
	buckets map[string]*oss.Bucket // key: bucket name
	domains map[string]string
}

var _ provider.Provider = (*Provider)(nil)
var _ provider.BucketDomainer = (*Provider)(nil)
var _ provider.BucketLister = (*Provider)(nil)

// New validates the options and builds a ready-to-use provider.
func New(opts Options) (*Provider, error) {
	if opts.AccessKey == "" || opts.SecretKey == "" {
		return nil, errors.New("aliyun: access_key and secret_key are required")
	}
	if opts.Endpoint == "" {
		opts.Endpoint = "aliyuncs.com"
	}
	if opts.DownloadTimeout <= 0 {
		opts.DownloadTimeout = 30 * time.Second
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = 64
	transport.IdleConnTimeout = 90 * time.Second

	return &Provider{
		accessKey:    opts.AccessKey,
		secretKey:    opts.SecretKey,
		regionID:     opts.RegionID,
		useHTTPS:     opts.UseHTTPS,
		endpoint:     opts.Endpoint,
		customDomain: opts.CustomDomain,
		internal:     opts.Internal,
		transport:    transport,
		clients:      make(map[string]*oss.Client),
		buckets:      make(map[string]*oss.Bucket),
		domains:      make(map[string]string),
	}, nil
}

// Name implements provider.Provider.
func (p *Provider) Name() string { return Name }

// ListBuckets implements provider.BucketLister. OSS lists buckets via
// the region endpoint (CNAME mode cannot list), so a plain endpoint
// client is used even when a custom download domain is configured.
func (p *Provider) ListBuckets(ctx context.Context) ([]provider.BucketInfo, error) {
	ep := p.listEndpoint()
	if ep == "" {
		return nil, errors.New("aliyun: region_id is required to list buckets")
	}
	client, err := p.plainClient(ep)
	if err != nil {
		return nil, err
	}
	res, err := client.ListBuckets()
	if err != nil {
		return nil, fmt.Errorf("aliyun: list buckets: %w", err)
	}
	out := make([]provider.BucketInfo, 0, len(res.Buckets))
	for _, b := range res.Buckets {
		out = append(out, provider.BucketInfo{Name: b.Name, Region: b.Region})
	}
	return out, nil
}

// Put implements provider.Provider. The body is streamed to OSS, never
// buffered in memory.
func (p *Provider) Put(ctx context.Context, bucket, key string, r io.Reader, size int64, opts provider.PutOptions) (*provider.ObjectInfo, error) {
	b, err := p.bucket(bucket)
	if err != nil {
		return nil, err
	}
	o := make([]oss.Option, 0, 4)
	if opts.MimeType != "" {
		o = append(o, oss.ContentType(opts.MimeType))
	}
	if sc := aliyunStorageClass(opts.StorageType); sc != "" {
		o = append(o, oss.StorageClass(sc))
	}
	for k, v := range opts.Metadata {
		o = append(o, oss.Meta(k, v))
	}
	if err := b.PutObject(key, r, o...); err != nil {
		return nil, mapError(err, bucket, key)
	}
	return p.Stat(ctx, bucket, key)
}

// Open implements provider.Provider. It streams the object body from OSS.
func (p *Provider) Open(ctx context.Context, bucket, key string) (io.ReadCloser, *provider.ObjectInfo, error) {
	info, err := p.Stat(ctx, bucket, key)
	if err != nil {
		return nil, nil, err
	}
	b, err := p.bucket(bucket)
	if err != nil {
		return nil, nil, err
	}
	body, err := b.GetObject(key)
	if err != nil {
		return nil, nil, mapError(err, bucket, key)
	}
	return body, info, nil
}

// Delete implements provider.Provider. OSS deletes are idempotent, so the
// object is stat'ed first to honor the ErrNotFound contract.
func (p *Provider) Delete(ctx context.Context, bucket, key string) error {
	if _, err := p.Stat(ctx, bucket, key); err != nil {
		return err
	}
	b, err := p.bucket(bucket)
	if err != nil {
		return err
	}
	if err := b.DeleteObject(key); err != nil {
		return mapError(err, bucket, key)
	}
	return nil
}

// Copy implements provider.Provider. The destination is refused when it
// already exists so the gateway can surface a clear error instead of
// silently overwriting. Both buckets belong to the same account and
// region (one provider instance).
func (p *Provider) Copy(ctx context.Context, srcBucket, srcKey, dstBucket, dstKey string) (*provider.ObjectInfo, error) {
	if err := p.checkDstFree(ctx, dstBucket, dstKey); err != nil {
		return nil, err
	}
	dst, err := p.bucket(dstBucket)
	if err != nil {
		return nil, err
	}
	if _, err := dst.CopyObjectFrom(srcBucket, srcKey, dstKey); err != nil {
		return nil, mapError(err, srcBucket, srcKey)
	}
	return p.Stat(ctx, dstBucket, dstKey)
}

// Move implements provider.Provider: server-side copy followed by a
// delete of the source.
func (p *Provider) Move(ctx context.Context, srcBucket, srcKey, dstBucket, dstKey string) (*provider.ObjectInfo, error) {
	info, err := p.Copy(ctx, srcBucket, srcKey, dstBucket, dstKey)
	if err != nil {
		return nil, err
	}
	if err := p.Delete(ctx, srcBucket, srcKey); err != nil {
		return nil, err
	}
	return info, nil
}

// Stat implements provider.Provider.
func (p *Provider) Stat(ctx context.Context, bucket, key string) (*provider.ObjectInfo, error) {
	b, err := p.bucket(bucket)
	if err != nil {
		return nil, err
	}
	h, err := b.GetObjectMeta(key)
	if err != nil {
		return nil, mapError(err, bucket, key)
	}
	info := &provider.ObjectInfo{Key: key}
	applyHeader(info, h)
	return info, nil
}

// List implements provider.Provider using ListObjectsV2. Limit is capped
// to [1, 1000] and defaults to 100.
func (p *Provider) List(ctx context.Context, bucket string, opts provider.ListOptions) (*provider.ListResult, error) {
	limit := provider.ClampLimit(opts.Limit)
	b, err := p.bucket(bucket)
	if err != nil {
		return nil, err
	}
	o := []oss.Option{oss.Prefix(opts.Prefix), oss.MaxKeys(limit)}
	if opts.Marker != "" {
		o = append(o, oss.ContinuationToken(opts.Marker))
	}
	if opts.Delimiter != "" {
		o = append(o, oss.Delimiter(opts.Delimiter))
	}
	ret, err := b.ListObjectsV2(o...)
	if err != nil {
		return nil, mapError(err, bucket, "")
	}
	result := &provider.ListResult{Items: make([]provider.ObjectInfo, 0, len(ret.Objects)+len(ret.CommonPrefixes))}
	if ret.IsTruncated {
		result.Marker = ret.NextContinuationToken
	}
	for i := range ret.CommonPrefixes {
		result.Items = append(result.Items, provider.ObjectInfo{
			Key:      ret.CommonPrefixes[i],
			MimeType: "application/x-directory",
		})
	}
	for i := range ret.Objects {
		item := &ret.Objects[i]
		obj := provider.ObjectInfo{
			Key:  item.Key,
			Size: item.Size,
		}
		if item.ETag != "" {
			obj.ETag = strings.Trim(item.ETag, `"`)
		}
		if !item.LastModified.IsZero() {
			obj.LastModified = item.LastModified
		}
		result.Items = append(result.Items, obj)
	}
	return result, nil
}

// SignedDownloadURL implements provider.Provider. OSS URLs are always
// signed (even for public buckets) so every issued link expires.
func (p *Provider) SignedDownloadURL(ctx context.Context, bucket, key string, expiresAt time.Time, opts provider.SignedURLOptions) (string, error) {
	b, err := p.bucket(bucket)
	if err != nil {
		return "", err
	}
	secs := int64(time.Until(expiresAt).Seconds())
	if secs < 1 {
		secs = 1
	}
	o := make([]oss.Option, 0, 4)
	if len(opts.Query) > 0 {
		for k, vs := range opts.Query {
			for _, v := range vs {
				o = append(o, oss.AddParam(k, v))
			}
		}
	}
	// Prefer the configured download domain; fall back to the bucket
	// endpoint so private buckets work without an extra CNAME.
	domain := p.bucketDomain(bucket)
	if domain == "" {
		domain = p.bucketEndpoint(bucket)
	}
	if domain == "" {
		return "", fmt.Errorf("aliyun: bucket %q has no download domain", bucket)
	}
	return p.signURLOn(domain, b, key, secs, o...)
}

// UploadToken implements provider.Provider. It returns a presigned PUT
// URL so clients can upload directly to OSS without relaying bytes
// through the gateway.
func (p *Provider) UploadToken(ctx context.Context, bucket, key string, expiresAt time.Time, storageType string) (string, error) {
	b, err := p.bucket(bucket)
	if err != nil {
		return "", err
	}
	secs := int64(time.Until(expiresAt).Seconds())
	if secs < 1 {
		return "", errors.New("aliyun: upload token expiry must be in the future")
	}
	o := make([]oss.Option, 0, 1)
	if sc := aliyunStorageClass(storageType); sc != "" {
		o = append(o, oss.StorageClass(sc))
	}
	return b.SignURL(key, oss.HTTPPut, secs, o...)
}

// aliyunStorageClass maps the shared storage class to OSS's. Empty
// returns "" so the provider default (Standard) is used.
func aliyunStorageClass(storageType string) oss.StorageClassType {
	switch storageType {
	case provider.StorageInfrequent:
		return oss.StorageIA
	case provider.StorageArchive:
		return oss.StorageArchive
	case provider.StorageDeepArchive:
		return oss.StorageColdArchive
	default:
		return ""
	}
}

// SetBucketDomain implements provider.BucketDomainer.
func (p *Provider) SetBucketDomain(bucket, domain string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.domains[bucket] = domain
}

func (p *Provider) bucketDomain(bucket string) string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.domains[bucket]
}

// checkDstFree returns ErrExists when the destination object is already
// present so copy/move never silently overwrite data.
func (p *Provider) checkDstFree(ctx context.Context, bucket, key string) error {
	_, err := p.Stat(ctx, bucket, key)
	switch {
	case err == nil:
		return provider.ErrExists
	case errors.Is(err, provider.ErrNotFound):
		return nil
	default:
		return err
	}
}

// bucket returns a cached OSS bucket handle, creating the underlying
// client on first use. Bucket handles are stateless, so this is cheap.
func (p *Provider) bucket(name string) (*oss.Bucket, error) {
	p.mu.RLock()
	if b, ok := p.buckets[name]; ok {
		p.mu.RUnlock()
		return b, nil
	}
	p.mu.RUnlock()

	ep := p.bucketEndpoint(name)
	if ep == "" {
		return nil, fmt.Errorf("aliyun: bucket %q: region_id is required (e.g. oss-cn-hangzhou)", name)
	}
	client, err := p.client(ep)
	if err != nil {
		return nil, err
	}
	b, err := client.Bucket(name)
	if err != nil {
		return nil, fmt.Errorf("aliyun: get bucket %q: %w", name, err)
	}

	p.mu.Lock()
	if existing, ok := p.buckets[name]; ok {
		p.mu.Unlock()
		return existing, nil
	}
	p.buckets[name] = b
	p.mu.Unlock()
	return b, nil
}

// client returns a cached oss.Client for the given endpoint.
func (p *Provider) client(endpoint string) (*oss.Client, error) {
	p.mu.RLock()
	if c, ok := p.clients[endpoint]; ok {
		p.mu.RUnlock()
		return c, nil
	}
	p.mu.RUnlock()

	scheme := "http://"
	if p.useHTTPS {
		scheme = "https://"
	}
	cname := p.customDomain != ""
	client, err := oss.New(scheme+endpoint, p.accessKey, p.secretKey, oss.UseCname(cname), oss.HTTPClient(&http.Client{Transport: p.transport}))
	if err != nil {
		return nil, fmt.Errorf("aliyun: create client for %s: %w", endpoint, err)
	}

	p.mu.Lock()
	if existing, ok := p.clients[endpoint]; ok {
		p.mu.Unlock()
		return existing, nil
	}
	p.clients[endpoint] = client
	p.mu.Unlock()
	return client, nil
}

// plainClient returns a cached OSS client for account-level operations
// (ListBuckets) that must not run in CNAME mode. The cache key carries
// a "plain:" prefix so it never collides with a CNAME client.
func (p *Provider) plainClient(endpoint string) (*oss.Client, error) {
	key := "plain:" + endpoint
	p.mu.RLock()
	if c, ok := p.clients[key]; ok {
		p.mu.RUnlock()
		return c, nil
	}
	p.mu.RUnlock()

	scheme := "http://"
	if p.useHTTPS {
		scheme = "https://"
	}
	client, err := oss.New(scheme+endpoint, p.accessKey, p.secretKey, oss.HTTPClient(&http.Client{Transport: p.transport}))
	if err != nil {
		return nil, fmt.Errorf("aliyun: create client for %s: %w", endpoint, err)
	}

	p.mu.Lock()
	if existing, ok := p.clients[key]; ok {
		p.mu.Unlock()
		return existing, nil
	}
	p.clients[key] = client
	p.mu.Unlock()
	return client, nil
}

// bucketEndpoint resolves the endpoint that serves the given bucket.
func (p *Provider) bucketEndpoint(bucket string) string {
	if p.customDomain != "" {
		return p.customDomain
	}
	region := p.region()
	if region == "" {
		return ""
	}
	if strings.Contains(region, ".") {
		return region
	}
	return bucket + "." + region + "." + p.endpoint
}

// region returns the region prefix with "-internal" appended when the
// internal flag is set. A fully-qualified region (contains ".") is
// returned unchanged.
func (p *Provider) region() string {
	region := strings.TrimSpace(p.regionID)
	if region == "" {
		return ""
	}
	if strings.Contains(region, ".") {
		return region
	}
	if p.internal && !strings.HasSuffix(region, "-internal") {
		region += "-internal"
	}
	return region
}

// listEndpoint returns the endpoint used for account-level ListBuckets.
func (p *Provider) listEndpoint() string {
	region := p.region()
	if region == "" {
		return ""
	}
	if strings.Contains(region, ".") {
		return region
	}
	return region + "." + p.endpoint
}

// signURLOn signs key on an arbitrary host (domain or bucket endpoint).
func (p *Provider) signURLOn(domain string, b *oss.Bucket, key string, secs int64, o ...oss.Option) (string, error) {
	if strings.Contains(domain, "://") {
		domain = domain[strings.Index(domain, "://")+3:]
	}
	// Build a signed URL against the bucket endpoint, then rewrite the
	// host to the download domain: OSS signatures are host-independent
	// for GetObject on the same bucket.
	urlStr, err := b.SignURL(key, oss.HTTPGet, secs, o...)
	if err != nil {
		return "", fmt.Errorf("aliyun: sign %q: %w", key, err)
	}
	if strings.Contains(urlStr, "://") {
		_, after, _ := strings.Cut(urlStr, "://")
		host := strings.SplitN(after, "/", 2)[0]
		return strings.Replace(urlStr, host, domain, 1), nil
	}
	return urlStr, nil
}

func applyHeader(obj *provider.ObjectInfo, h http.Header) {
	if v := h.Get("Content-Length"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			obj.Size = n
		}
	}
	if v := h.Get("Content-Type"); v != "" {
		obj.MimeType = v
	}
	if v := h.Get("ETag"); v != "" {
		obj.ETag = strings.Trim(v, `"`)
	}
	if v := h.Get("Last-Modified"); v != "" {
		if t, ok := parseTime(v); ok {
			obj.LastModified = t
		}
	}
}

// parseTime accepts the RFC1123 / RFC1123Z / ISO8601 layouts returned by
// OSS metadata.
func parseTime(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC1123, time.RFC1123Z, time.RFC3339, "2006-01-02T15:04:05.000Z"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// mapError converts SDK errors into the provider package's sentinel
// errors where possible.
func mapError(err error, bucket, key string) error {
	if err == nil {
		return nil
	}
	var se oss.ServiceError
	if errors.As(err, &se) {
		switch {
		case se.StatusCode == http.StatusNotFound:
			if key != "" {
				return provider.ErrNotFound
			}
			return provider.ErrBucketNotFound
		case se.StatusCode == http.StatusForbidden:
			return fmt.Errorf("aliyun: %s:%s: forbidden (check bucket ACL / credentials): %w", bucket, key, err)
		}
	}
	return fmt.Errorf("aliyun: %s:%s: %w", bucket, key, err)
}
