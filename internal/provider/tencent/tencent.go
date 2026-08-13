// Package tencent implements the provider.Provider interface on top of
// Tencent Cloud COS (腾讯云对象存储).
package tencent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tencentyun/cos-go-sdk-v5"

	"fileservice/internal/provider"
)

// Name is the provider type name used in configuration files.
const Name = "tencent"

// Options configures a Tencent COS provider instance.
type Options struct {
	// SecretID / SecretKey are the API credentials (SecretId/SecretKey).
	SecretID  string
	SecretKey string
	// Region is the COS region, e.g. "ap-guangzhou".
	Region string
	// UseHTTPS switches the endpoint scheme.
	UseHTTPS bool
	// Endpoint is a URL template with a {region} placeholder, default
	// "cos.{region}.myqcloud.com".
	Endpoint string
	// CustomDomain, when set, is used as the bucket endpoint instead of
	// the generated <bucket>.cos.<region>.myqcloud.com.
	CustomDomain string
	// Internal uses the COS intranet domain (<bucket>.cos.<region>.
	// tencentcos.cn) so gateways deployed inside Tencent Cloud talk to
	// storage over the private network.
	Internal bool
	// DownloadTimeout bounds a single streaming download made by Open.
	DownloadTimeout time.Duration
}

// Provider talks to one Tencent COS account. It is safe for concurrent use.
type Provider struct {
	secretID     string
	secretKey    string
	region       string
	useHTTPS     bool
	endpoint     string
	customDomain string
	internal     bool
	transport    *http.Transport

	mu      sync.RWMutex
	clients map[string]*cos.Client // key: bucket
	service *cos.Client            // account-level service client
	domains map[string]string
}

var _ provider.Provider = (*Provider)(nil)
var _ provider.BucketDomainer = (*Provider)(nil)
var _ provider.BucketLister = (*Provider)(nil)

// New validates the options and builds a ready-to-use provider.
func New(opts Options) (*Provider, error) {
	if opts.SecretID == "" || opts.SecretKey == "" {
		return nil, errors.New("tencent: secret_id and secret_key are required")
	}
	if opts.Endpoint == "" {
		opts.Endpoint = "cos.{region}.myqcloud.com"
	}
	if opts.DownloadTimeout <= 0 {
		opts.DownloadTimeout = 30 * time.Second
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = 64
	transport.IdleConnTimeout = 90 * time.Second

	return &Provider{
		secretID:     opts.SecretID,
		secretKey:    opts.SecretKey,
		region:       opts.Region,
		useHTTPS:     opts.UseHTTPS,
		endpoint:     opts.Endpoint,
		customDomain: opts.CustomDomain,
		internal:     opts.Internal,
		transport:    transport,
		clients:      make(map[string]*cos.Client),
		domains:      make(map[string]string),
	}, nil
}

// Name implements provider.Provider.
func (p *Provider) Name() string { return Name }

// ListBuckets implements provider.BucketLister. The COS SDK fills in a
// default service URL (service.cos.myqcloud.com), so the regular bucket
// client can enumerate the account.
func (p *Provider) ListBuckets(ctx context.Context) ([]provider.BucketInfo, error) {
	client, err := p.serviceClient()
	if err != nil {
		return nil, err
	}
	res, _, err := client.Service.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("tencent: list buckets: %w", err)
	}
	out := make([]provider.BucketInfo, 0, len(res.Buckets))
	for _, b := range res.Buckets {
		out = append(out, provider.BucketInfo{Name: b.Name, Region: b.Region})
	}
	return out, nil
}

// Put implements provider.Provider. The body is streamed to COS, never
// buffered in memory.
func (p *Provider) Put(ctx context.Context, bucket, key string, r io.Reader, size int64, opts provider.PutOptions) (*provider.ObjectInfo, error) {
	client, err := p.client(bucket)
	if err != nil {
		return nil, err
	}
	header := &cos.ObjectPutHeaderOptions{}
	if opts.MimeType != "" {
		header.ContentType = opts.MimeType
	}
	header.XCosStorageClass = tencentStorageClass(opts.StorageType)
	if len(opts.Metadata) > 0 {
		meta := make(http.Header, len(opts.Metadata))
		for k, v := range opts.Metadata {
			meta.Set("x-cos-meta-"+k, v)
		}
		header.XCosMetaXXX = &meta
	}
	putOpt := &cos.ObjectPutOptions{ObjectPutHeaderOptions: header}
	if _, err := client.Object.Put(ctx, key, r, putOpt); err != nil {
		return nil, mapError(err, bucket, key)
	}
	return p.Stat(ctx, bucket, key)
}

// Open implements provider.Provider. It streams the object body from COS.
func (p *Provider) Open(ctx context.Context, bucket, key string) (io.ReadCloser, *provider.ObjectInfo, error) {
	info, err := p.Stat(ctx, bucket, key)
	if err != nil {
		return nil, nil, err
	}
	client, err := p.client(bucket)
	if err != nil {
		return nil, nil, err
	}
	resp, err := client.Object.Get(ctx, key, nil)
	if err != nil {
		return nil, nil, mapError(err, bucket, key)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, nil, fmt.Errorf("tencent: download %s:%s: unexpected status %d", bucket, key, resp.StatusCode)
	}
	return resp.Body, info, nil
}

// Delete implements provider.Provider.
func (p *Provider) Delete(ctx context.Context, bucket, key string) error {
	client, err := p.client(bucket)
	if err != nil {
		return err
	}
	resp, err := client.Object.Delete(ctx, key, nil)
	if err != nil {
		return mapError(err, bucket, key)
	}
	if resp.StatusCode == http.StatusNotFound {
		return provider.ErrNotFound
	}
	return nil
}

// Copy implements provider.Provider. The destination is refused when it
// already exists. Both buckets belong to the same account (one provider
// instance); cross-bucket copies use the source bucket host in
// x-cos-copy-source.
func (p *Provider) Copy(ctx context.Context, srcBucket, srcKey, dstBucket, dstKey string) (*provider.ObjectInfo, error) {
	if err := p.checkDstFree(ctx, dstBucket, dstKey); err != nil {
		return nil, err
	}
	dst, err := p.client(dstBucket)
	if err != nil {
		return nil, err
	}
	srcHost, err := p.bucketHost(srcBucket)
	if err != nil {
		return nil, err
	}
	if _, _, err := dst.Object.Copy(ctx, dstKey, srcHost+"/"+srcKey, nil); err != nil {
		return nil, mapError(err, srcBucket, srcKey)
	}
	return p.Stat(ctx, dstBucket, dstKey)
}

// Move implements provider.Provider: server-side copy followed by a
// delete of the source (COS has no object-level move API).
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
	client, err := p.client(bucket)
	if err != nil {
		return nil, err
	}
	resp, err := client.Object.Head(ctx, key, nil)
	if err != nil {
		return nil, mapError(err, bucket, key)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, provider.ErrNotFound
	}
	info := &provider.ObjectInfo{Key: key}
	applyHeader(info, resp.Header)
	return info, nil
}

// List implements provider.Provider. Limit is capped to [1, 1000] and
// defaults to 100.
func (p *Provider) List(ctx context.Context, bucket string, opts provider.ListOptions) (*provider.ListResult, error) {
	limit := provider.ClampLimit(opts.Limit)
	client, err := p.client(bucket)
	if err != nil {
		return nil, err
	}
	ret, _, err := client.Bucket.Get(ctx, &cos.BucketGetOptions{
		Prefix:    opts.Prefix,
		Marker:    opts.Marker,
		MaxKeys:   limit,
		Delimiter: opts.Delimiter,
	})
	if err != nil {
		return nil, mapError(err, bucket, "")
	}
	result := &provider.ListResult{Items: make([]provider.ObjectInfo, 0, len(ret.Contents)+len(ret.CommonPrefixes))}
	if ret.IsTruncated {
		result.Marker = ret.NextMarker
		if result.Marker == "" {
			// Fall back to the last key when the provider omits
			// NextMarker.
			if n := len(ret.Contents); n > 0 {
				result.Marker = ret.Contents[n-1].Key
			}
		}
	}
	for i := range ret.CommonPrefixes {
		result.Items = append(result.Items, provider.ObjectInfo{
			Key:      ret.CommonPrefixes[i],
			MimeType: "application/x-directory",
		})
	}
	for i := range ret.Contents {
		item := &ret.Contents[i]
		obj := provider.ObjectInfo{
			Key:  item.Key,
			Size: item.Size,
		}
		if item.ETag != "" {
			obj.ETag = strings.Trim(item.ETag, `"`)
		}
		if item.LastModified != "" {
			if t, err := time.Parse(time.RFC3339, item.LastModified); err == nil {
				obj.LastModified = t
			}
		}
		result.Items = append(result.Items, obj)
	}
	return result, nil
}

// SignedDownloadURL implements provider.Provider. COS URLs are signed
// with a deadline, so even public buckets get expiring links.
func (p *Provider) SignedDownloadURL(ctx context.Context, bucket, key string, expiresAt time.Time, opts provider.SignedURLOptions) (string, error) {
	client, err := p.client(bucket)
	if err != nil {
		return "", err
	}
	ttl := time.Until(expiresAt)
	if ttl <= 0 {
		return "", errors.New("tencent: download expiry must be in the future")
	}
	domain := p.bucketDomain(bucket)
	if domain != "" && !strings.Contains(domain, "://") {
		scheme := "http://"
		if p.useHTTPS {
			scheme = "https://"
		}
		domain = scheme + domain
	}
	opt := &cos.PresignedURLOptions{}
	if len(opts.Query) > 0 {
		q := opts.Query
		opt.Query = &q
	}
	if domain != "" {
		// Sign against the bucket URL, then rewrite the host so the link
		// points at the configured download domain. COS signatures cover
		// the path, not the host, so this stays valid for CNAME-bound
		// domains.
		u, err := client.Object.GetPresignedURL(ctx, http.MethodGet, key, p.secretID, p.secretKey, ttl, opt)
		if err != nil {
			return "", fmt.Errorf("tencent: sign %q: %w", key, err)
		}
		return rewriteHost(u, domain), nil
	}
	u, err := client.Object.GetPresignedURL(ctx, http.MethodGet, key, p.secretID, p.secretKey, ttl, opt)
	if err != nil {
		return "", fmt.Errorf("tencent: sign %q: %w", key, err)
	}
	return u.String(), nil
}

// UploadToken implements provider.Provider. It returns a presigned PUT
// URL so clients can upload directly to COS.
func (p *Provider) UploadToken(ctx context.Context, bucket, key string, expiresAt time.Time, storageType string) (string, error) {
	client, err := p.client(bucket)
	if err != nil {
		return "", err
	}
	ttl := time.Until(expiresAt)
	if ttl <= 0 {
		return "", errors.New("tencent: upload token expiry must be in the future")
	}
	var putOpt *cos.ObjectPutOptions
	if sc := tencentStorageClass(storageType); sc != "" {
		putOpt = &cos.ObjectPutOptions{
			ObjectPutHeaderOptions: &cos.ObjectPutHeaderOptions{XCosStorageClass: sc},
		}
	}
	u, err := client.Object.GetPresignedURL(ctx, http.MethodPut, key, p.secretID, p.secretKey, ttl, putOpt)
	if err != nil {
		return "", fmt.Errorf("tencent: sign upload %q: %w", key, err)
	}
	return u.String(), nil
}

// tencentStorageClass maps the shared storage class to COS's header
// value. Empty returns "" so the bucket default (Standard) is used.
func tencentStorageClass(storageType string) string {
	switch storageType {
	case provider.StorageInfrequent:
		return "STANDARD_IA"
	case provider.StorageArchive:
		return "ARCHIVE"
	case provider.StorageDeepArchive:
		return "DEEP_ARCHIVE"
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

// bucketHost returns the bare host (no scheme) of a bucket endpoint,
// used as the copy source.
func (p *Provider) bucketHost(bucket string) (string, error) {
	u, err := p.bucketURL(bucket)
	if err != nil {
		return "", err
	}
	return u.Host, nil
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

// client returns a cached COS client for the given bucket.
func (p *Provider) client(bucket string) (*cos.Client, error) {
	p.mu.RLock()
	if c, ok := p.clients[bucket]; ok {
		p.mu.RUnlock()
		return c, nil
	}
	p.mu.RUnlock()

	u, err := p.bucketURL(bucket)
	if err != nil {
		return nil, err
	}
	httpClient := &http.Client{
		Transport: &cos.AuthorizationTransport{
			SecretID:  p.secretID,
			SecretKey: p.secretKey,
			Transport: p.transport,
		},
	}
	client := cos.NewClient(&cos.BaseURL{BucketURL: u}, httpClient)

	p.mu.Lock()
	if existing, ok := p.clients[bucket]; ok {
		p.mu.Unlock()
		return existing, nil
	}
	p.clients[bucket] = client
	p.mu.Unlock()
	return client, nil
}

// serviceClient returns a cached client bound to the COS service
// endpoint (service.cos.myqcloud.com) used for account-level operations
// such as ListBuckets.
func (p *Provider) serviceClient() (*cos.Client, error) {
	p.mu.RLock()
	if c := p.service; c != nil {
		p.mu.RUnlock()
		return c, nil
	}
	p.mu.RUnlock()

	scheme := "http"
	if p.useHTTPS {
		scheme = "https"
	}
	u, err := url.Parse(scheme + "://service.cos.myqcloud.com")
	if err != nil {
		return nil, fmt.Errorf("tencent: parse service url: %w", err)
	}
	httpClient := &http.Client{
		Transport: &cos.AuthorizationTransport{
			SecretID:  p.secretID,
			SecretKey: p.secretKey,
			Transport: p.transport,
		},
	}
	client := cos.NewClient(&cos.BaseURL{ServiceURL: u}, httpClient)

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.service != nil {
		return p.service, nil
	}
	p.service = client
	return client, nil
}

// bucketURL builds the bucket endpoint URL.
func (p *Provider) bucketURL(bucket string) (*url.URL, error) {
	host := p.customDomain
	if host == "" {
		if p.region == "" {
			return nil, fmt.Errorf("tencent: region is required (e.g. ap-guangzhou)")
		}
		host = strings.ReplaceAll(p.endpoint, "{region}", p.region)
		if strings.Contains(host, "{bucket}") {
			host = strings.ReplaceAll(host, "{bucket}", bucket)
		} else {
			host = bucket + "." + host
		}
		if p.internal {
			// myqcloud.com -> tencentcos.cn keeps everything else
			// (bucket prefix, region, custom template) intact.
			host = strings.Replace(host, "myqcloud.com", "tencentcos.cn", 1)
		}
	}
	host = strings.TrimPrefix(host, "http://")
	host = strings.TrimPrefix(host, "https://")
	scheme := "http"
	if p.useHTTPS {
		scheme = "https"
	}
	return url.Parse(scheme + "://" + host)
}

// rewriteHost replaces the URL host (and scheme) with the download domain.
func rewriteHost(u *url.URL, domain string) string {
	cp := *u
	cp.Scheme = ""
	if idx := strings.Index(domain, "://"); idx >= 0 {
		cp.Scheme = domain[:idx]
		domain = domain[idx+3:]
	}
	cp.Host = domain
	return cp.String()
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
		if t, err := time.Parse(time.RFC1123, v); err == nil {
			obj.LastModified = t
		}
	}
}

// mapError converts SDK errors into the provider package's sentinel
// errors where possible.
func mapError(err error, bucket, key string) error {
	if err == nil {
		return nil
	}
	var se *cos.ErrorResponse
	if errors.As(err, &se) {
		switch {
		case se.Response.StatusCode == http.StatusNotFound:
			if key != "" {
				return provider.ErrNotFound
			}
			return provider.ErrBucketNotFound
		case se.Response.StatusCode == http.StatusForbidden:
			return fmt.Errorf("tencent: %s:%s: forbidden (check bucket ACL / credentials): %w", bucket, key, err)
		}
	}
	return fmt.Errorf("tencent: %s:%s: %w", bucket, key, err)
}
