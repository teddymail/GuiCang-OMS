// Package qiniu implements the provider.Provider interface on top of
// Qiniu Kodo (七牛云对象存储). It is the first cloud backend plugged
// into the gateway and also serves as the reference implementation for
// adding other OSS providers (S3, OSS, COS, ...).
package qiniu

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/qiniu/go-sdk/v7/auth"
	"github.com/qiniu/go-sdk/v7/storage"

	"fileservice/internal/provider"
)

// Name is the provider type name used in configuration files.
const Name = "qiniu"

// Options configures a Qiniu provider instance.
type Options struct {
	AccessKey string
	SecretKey string
	// RegionID is optional; when empty the SDK auto-detects the region.
	// Known IDs: z0 (华东), cn-east-2 (华东浙江2), z1 (华北), z2 (华南),
	// na0 (北美), as0 (新加坡).
	RegionID string
	UseHTTPS bool
	// Internal is accepted for symmetry with the other providers. Kodo
	// has no separate intranet endpoint: the SDK already uploads to the
	// region's closest edge node, so this flag does not change the
	// request path.
	Internal bool
	// DownloadTimeout bounds a single streaming download request made by
	// Open. Defaults to 30s when zero.
	DownloadTimeout time.Duration
}

// Provider talks to one Qiniu account and serves any number of buckets
// of that account. It is safe for concurrent use.
type Provider struct {
	mac      *auth.Credentials
	cfg      *storage.Config
	manager  *storage.BucketManager
	upload   *storage.UploadManager
	form     *storage.FormUploader
	client   *http.Client
	regionID string

	mu      sync.RWMutex
	domains map[string]string
}

var _ provider.Provider = (*Provider)(nil)
var _ provider.BucketDomainer = (*Provider)(nil)
var _ provider.BucketLister = (*Provider)(nil)

// New validates the options and builds a ready-to-use provider.
func New(opts Options) (*Provider, error) {
	if opts.AccessKey == "" || opts.SecretKey == "" {
		return nil, errors.New("qiniu: access_key and secret_key are required")
	}
	if opts.DownloadTimeout <= 0 {
		opts.DownloadTimeout = 30 * time.Second
	}

	mac := auth.New(opts.AccessKey, opts.SecretKey)
	cfg := storage.NewConfig()
	cfg.UseHTTPS = opts.UseHTTPS
	if opts.RegionID != "" {
		region, ok := resolveRegion(opts.RegionID)
		if !ok {
			return nil, fmt.Errorf("qiniu: unknown region_id %q (known: z0, cn-east-2, z1, z2, na0, as0)", opts.RegionID)
		}
		cfg.Region = region
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = 64
	transport.IdleConnTimeout = 90 * time.Second

	return &Provider{
		mac:      mac,
		cfg:      cfg,
		manager:  storage.NewBucketManager(mac, cfg),
		upload:   storage.NewUploadManager(&storage.UploadConfig{UseHTTPS: opts.UseHTTPS}),
		form:     storage.NewFormUploader(cfg),
		client:   &http.Client{Transport: transport, Timeout: opts.DownloadTimeout},
		regionID: opts.RegionID,
	}, nil
}

// Name implements provider.Provider.
func (p *Provider) Name() string { return Name }

// ListBuckets implements provider.BucketLister. It returns every bucket
// of the account (shared buckets excluded) together with a usable
// download domain hint. Real domains bound to the bucket are fetched
// from Kodo; when that lookup fails the well-known test domain pattern
// "<bucket>.s3.<region>.qiniucs.com" is derived from the configured
// region instead, so the admin console can offer a sensible default.
func (p *Provider) ListBuckets(ctx context.Context) ([]provider.BucketInfo, error) {
	buckets, err := p.manager.Buckets(false)
	if err != nil {
		return nil, fmt.Errorf("qiniu: list buckets: %w", err)
	}
	out := make([]provider.BucketInfo, 0, len(buckets))
	for _, name := range buckets {
		out = append(out, provider.BucketInfo{
			Name:   name,
			Region: p.regionID,
			Domain: p.discoverBucketDomain(ctx, name),
		})
	}
	return out, nil
}

// discoverBucketDomain returns a download domain for a bucket: the first domain
// bound to it on the account, or the derived S3-style test domain.
func (p *Provider) discoverBucketDomain(ctx context.Context, bucket string) string {
	if domains, err := p.manager.ListBucketDomains(bucket); err == nil {
		for _, d := range domains {
			if d.Domain == "" {
				continue
			}
			return withScheme(d.Domain, p.cfg.UseHTTPS)
		}
	}
	if suffix, ok := s3RegionSuffix(p.regionID); ok {
		return withScheme(bucket+".s3."+suffix+".qiniucs.com", p.cfg.UseHTTPS)
	}
	return ""
}

// regionInfo binds a Kodo region id to its SDK region plus the suffix
// used in the S3-style test download domain
// ("<bucket>.s3.<suffix>.qiniucs.com").
type regionInfo struct {
	id     storage.RegionID
	suffix string
}

var regionTable = map[string]regionInfo{
	"z0":        {storage.RIDHuadong, "cn-east-1"},
	"cn-east-2": {storage.RIDHuadongZheJiang2, "cn-east-2"},
	"z1":        {storage.RIDHuabei, "cn-north-1"},
	"z2":        {storage.RIDHuanan, "cn-south-1"},
	"na0":       {storage.RIDNorthAmerica, "na-north-1"},
	"as0":       {storage.RIDSingapore, "ap-southeast-1"},
	"huadong":   {storage.RIDHuadong, "cn-east-1"},
	"huabei":    {storage.RIDHuabei, "cn-north-1"},
	"huanan":    {storage.RIDHuanan, "cn-south-1"},
	"beimei":    {storage.RIDNorthAmerica, "na-north-1"},
	"xinjiapo":  {storage.RIDSingapore, "ap-southeast-1"},
}

// s3RegionSuffix maps Kodo region ids to the region part of the S3-style
// test download domain ("<bucket>.s3.<region>.qiniucs.com").
func s3RegionSuffix(regionID string) (string, bool) {
	info, ok := regionTable[strings.ToLower(strings.TrimSpace(regionID))]
	return info.suffix, ok
}

func withScheme(host string, https bool) string {
	if strings.Contains(host, "://") {
		return host
	}
	if https {
		return "https://" + host
	}
	return "http://" + host
}

// Put implements provider.Provider. When the size is known the SDK picks
// the resumable v2 uploader above 4 MiB automatically; unknown-size
// streams fall back to the form uploader.
func (p *Provider) Put(ctx context.Context, bucket, key string, r io.Reader, size int64, opts provider.PutOptions) (*provider.ObjectInfo, error) {
	extra := &storage.UploadExtra{
		MimeType: opts.MimeType,
		Params:   uploadParams(opts.Metadata),
	}
	token := p.uploadToken(bucket, key, time.Now().Add(2*time.Hour), opts.StorageType)

	var ret storage.PutRet
	var err error
	// Size 0 (empty files, directory markers) and unknown sizes go
	// through the form uploader; the resumable v2 path does not handle
	// zero-length sources.
	if size > 0 {
		var src storage.UploadSource
		if src, err = storage.NewUploadSourceReader(r, size); err != nil {
			return nil, fmt.Errorf("qiniu: build upload source: %w", err)
		}
		err = p.upload.Put(ctx, &ret, token, &key, src, extra)
	} else {
		putExtra := &storage.PutExtra{Params: uploadParams(opts.Metadata)}
		err = p.form.Put(ctx, &ret, token, key, r, size, putExtra)
	}
	if err != nil {
		return nil, fmt.Errorf("qiniu: put %s:%s: %w", bucket, key, err)
	}

	info := &provider.ObjectInfo{Key: key}
	if ret.Hash != "" {
		info.ETag = ret.Hash
	}
	if st, statErr := p.manager.Stat(bucket, key); statErr == nil {
		applyFileInfo(info, st)
	}
	return info, nil
}

// Open implements provider.Provider. It streams the object body directly
// from the Kodo download domain, signing the URL when the bucket is
// private. The returned reader must be closed. The gateway normally
// serves downloads as redirects; this exists for relay mode.
func (p *Provider) Open(ctx context.Context, bucket, key string) (io.ReadCloser, *provider.ObjectInfo, error) {
	info, err := p.Stat(ctx, bucket, key)
	if err != nil {
		return nil, nil, err
	}
	domain := p.bucketDomain(bucket)
	if domain == "" {
		return nil, nil, fmt.Errorf("qiniu: bucket %q has no download domain", bucket)
	}
	u, err := p.SignedDownloadURL(ctx, bucket, key, time.Now().Add(15*time.Minute), provider.SignedURLOptions{
		Domain:  domain,
		Private: true, // signed tokens are accepted by public buckets too
	})
	if err != nil {
		return nil, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("qiniu: build download request: %w", err)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("qiniu: download %s:%s: %w", bucket, key, err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return nil, nil, provider.ErrNotFound
		}
		return nil, nil, fmt.Errorf("qiniu: download %s:%s: unexpected status %d", bucket, key, resp.StatusCode)
	}
	return resp.Body, info, nil
}

// Delete implements provider.Provider.
func (p *Provider) Delete(ctx context.Context, bucket, key string) error {
	err := p.manager.Delete(bucket, key)
	if err != nil {
		return mapError(err, bucket, key)
	}
	return nil
}

// Copy implements provider.Provider. It refuses to overwrite an
// existing destination key (force=false) so the gateway can surface a
// clear "already exists" error instead of silently losing data.
func (p *Provider) Copy(ctx context.Context, srcBucket, srcKey, dstBucket, dstKey string) (*provider.ObjectInfo, error) {
	if err := p.manager.Copy(srcBucket, srcKey, dstBucket, dstKey, false); err != nil {
		return nil, mapError(err, srcBucket, srcKey)
	}
	return p.Stat(ctx, dstBucket, dstKey)
}

// Move implements provider.Provider. Like Copy it refuses to overwrite
// an existing destination.
func (p *Provider) Move(ctx context.Context, srcBucket, srcKey, dstBucket, dstKey string) (*provider.ObjectInfo, error) {
	if err := p.manager.Move(srcBucket, srcKey, dstBucket, dstKey, false); err != nil {
		return nil, mapError(err, srcBucket, srcKey)
	}
	return p.Stat(ctx, dstBucket, dstKey)
}

// Stat implements provider.Provider.
func (p *Provider) Stat(ctx context.Context, bucket, key string) (*provider.ObjectInfo, error) {
	info, err := p.manager.Stat(bucket, key)
	if err != nil {
		return nil, mapError(err, bucket, key)
	}
	obj := &provider.ObjectInfo{Key: key, Region: p.regionID}
	applyFileInfo(obj, info)
	return obj, nil
}

// List implements provider.Provider using the Kodo list API. Limit is
// capped to [1, 1000] and defaults to 100. When opts.Delimiter is set
// the SDK returns common prefixes natively, which are mapped to
// synthetic directory objects (keys ending with the delimiter).
func (p *Provider) List(ctx context.Context, bucket string, opts provider.ListOptions) (*provider.ListResult, error) {
	limit := provider.ClampLimit(opts.Limit)
	ret, hasNext, err := p.manager.ListFilesWithContext(ctx, bucket,
		storage.ListInputOptionsPrefix(opts.Prefix),
		storage.ListInputOptionsMarker(opts.Marker),
		storage.ListInputOptionsLimit(limit),
		storage.ListInputOptionsDelimiter(opts.Delimiter),
	)
	if err != nil {
		return nil, mapError(err, bucket, "")
	}
	result := &provider.ListResult{Items: make([]provider.ObjectInfo, 0, limit)}
	for _, prefix := range ret.CommonPrefixes {
		result.Items = append(result.Items, provider.ObjectInfo{
			Key:      prefix,
			MimeType: "application/x-directory",
		})
	}
	for i := range ret.Items {
		item := &ret.Items[i]
		obj := provider.ObjectInfo{
			Key:      item.Key,
			Size:     item.Fsize,
			MimeType: item.MimeType,
			Region:   p.regionID,
		}
		if item.Hash != "" {
			obj.ETag = item.Hash
		}
		if item.PutTime > 0 {
			obj.LastModified = time.Unix(item.PutTime/1e7, (item.PutTime%1e7)*100)
		}
		if cls := storageClassName(item.Type); cls != "" {
			obj.StorageClass = cls
		}
		if item.EndUser != "" {
			obj.EndUser = item.EndUser
		}
		result.Items = append(result.Items, obj)
	}
	if hasNext {
		result.Marker = ret.Marker
	}
	return result, nil
}

// SignedDownloadURL implements provider.Provider. opts.Domain is the
// bucket download domain; opts.Private controls whether the URL carries
// a Qiniu download token valid until expiresAt.
func (p *Provider) SignedDownloadURL(ctx context.Context, bucket, key string, expiresAt time.Time, opts provider.SignedURLOptions) (string, error) {
	if opts.Domain == "" {
		return "", fmt.Errorf("qiniu: bucket %q has no download domain", bucket)
	}
	if opts.Private {
		return storage.MakePrivateURLv2WithQuery(p.mac, opts.Domain, key, opts.Query, expiresAt.Unix()), nil
	}
	return storage.MakePublicURLv2WithQuery(opts.Domain, key, opts.Query), nil
}

// UploadToken implements provider.Provider. It returns a scoped upload
// token that only permits writing the given key in the given bucket.
func (p *Provider) UploadToken(ctx context.Context, bucket, key string, expiresAt time.Time, storageType string) (string, error) {
	ttl := time.Until(expiresAt)
	if ttl <= 0 {
		return "", errors.New("qiniu: upload token expiry must be in the future")
	}
	return p.uploadToken(bucket, key, expiresAt, storageType), nil
}

func (p *Provider) uploadToken(bucket, key string, expiresAt time.Time, storageType string) string {
	policy := &storage.PutPolicy{
		Scope:    bucket + ":" + key,
		Expires:  uint64(time.Until(expiresAt).Seconds()),
		FileType: qiniuFileType(storageType),
	}
	return policy.UploadToken(p.mac)
}

// qiniuFileType maps the shared storage class to Qiniu's fileType:
// 0 标准, 1 低频, 2 归档, 3 深度归档, 4 归档直读.
func qiniuFileType(storageType string) int {
	switch storageType {
	case provider.StorageInfrequent:
		return 1
	case provider.StorageArchive:
		return 2
	case provider.StorageDeepArchive:
		return 3
	default:
		return 0
	}
}

// SetBucketDomain implements provider.BucketDomainer. It tells the
// provider which download domain serves a bucket so Open can build URLs.
func (p *Provider) SetBucketDomain(bucket, domain string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.domains == nil {
		p.domains = make(map[string]string)
	}
	p.domains[bucket] = domain
}

func (p *Provider) bucketDomain(bucket string) string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.domains[bucket]
}

func uploadParams(metadata map[string]string) map[string]string {
	if len(metadata) == 0 {
		return nil
	}
	params := make(map[string]string, len(metadata))
	for k, v := range metadata {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		if !strings.HasPrefix(key, "x:") && !strings.HasPrefix(key, "x-qn-meta-") {
			key = "x-qn-meta-" + key
		}
		params[key] = v
	}
	return params
}

// storageClassName maps Kodo fileType (0-4) to the shared storage class
// identifiers used across providers. 4 means archive-with-direct-read,
// which is reported as archive for management purposes.
func storageClassName(t int) string {
	switch t {
	case 0:
		return provider.StorageStandard
	case 1:
		return provider.StorageInfrequent
	case 2:
		return provider.StorageArchive
	case 3:
		return provider.StorageDeepArchive
	case 4:
		return provider.StorageArchive
	default:
		return ""
	}
}

func applyFileInfo(obj *provider.ObjectInfo, info storage.FileInfo) {
	obj.Size = info.Fsize
	if info.Hash != "" {
		obj.ETag = info.Hash
	}
	if info.MimeType != "" {
		obj.MimeType = info.MimeType
	}
	if info.PutTime > 0 {
		// PutTime is in 100ns units since the Unix epoch.
		obj.LastModified = time.Unix(info.PutTime/1e7, (info.PutTime%1e7)*100)
	}
	if cls := storageClassName(info.Type); cls != "" {
		obj.StorageClass = cls
	}
	if info.Md5 != "" {
		obj.Md5 = info.Md5
	}
	if info.RestoreStatus > 0 {
		obj.RestoreStatus = info.RestoreStatus
	}
	if info.Status > 0 {
		obj.Status = info.Status
	}
	if info.EndUser != "" {
		obj.EndUser = info.EndUser
	}
	if info.Expiration > 0 {
		obj.Expiration = info.Expiration
	}
	if len(info.MetaData) > 0 {
		obj.MetaData = info.MetaData
	}
}

func resolveRegion(id string) (*storage.Region, bool) {
	info, ok := regionTable[strings.ToLower(strings.TrimSpace(id))]
	if !ok {
		return nil, false
	}
	region, ok := storage.GetRegionByID(info.id)
	return &region, ok
}

// mapError converts SDK errors into the provider package's sentinel
// errors where possible.
func mapError(err error, bucket, key string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, storage.ErrNoSuchFile) {
		return provider.ErrNotFound
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "no such bucket") {
		return provider.ErrBucketNotFound
	}
	if strings.Contains(lower, "no such file") {
		return provider.ErrNotFound
	}
	if strings.Contains(lower, "file exists") || strings.Contains(lower, "already exists") {
		return provider.ErrExists
	}
	return fmt.Errorf("qiniu: %s:%s: %w", bucket, key, err)
}
