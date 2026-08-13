// Package memory provides an in-process provider used for tests and
// local development without cloud credentials. It is also a compact
// reference for implementing new OSS backends.
package memory

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"fileservice/internal/provider"
)

// Name is the provider type name used in configuration files.
const Name = "memory"

type object struct {
	data []byte
	info provider.ObjectInfo
}

// Provider stores objects in RAM. Not for production use.
type Provider struct {
	mu      sync.RWMutex
	objects map[string]*object // key: bucket + "\x00" + object key
}

var _ provider.Provider = (*Provider)(nil)

// New returns an empty in-memory provider.
func New() *Provider {
	return &Provider{
		objects: make(map[string]*object),
	}
}

// Name implements provider.Provider.
func (p *Provider) Name() string { return Name }

// Put implements provider.Provider.
func (p *Provider) Put(ctx context.Context, bucket, key string, r io.Reader, size int64, opts provider.PutOptions) (*provider.ObjectInfo, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("memory: read body: %w", err)
	}
	if size >= 0 && int64(len(data)) != size {
		return nil, fmt.Errorf("memory: body length %d does not match declared size %d", len(data), size)
	}
	info := provider.ObjectInfo{
		Key:          key,
		Size:         int64(len(data)),
		MimeType:     opts.MimeType,
		MetaData:     cloneMeta(opts.Metadata),
		LastModified: time.Now().UTC(),
	}
	p.mu.Lock()
	p.objects[objKey(bucket, key)] = &object{data: data, info: info}
	p.mu.Unlock()
	return &info, nil
}

// Open implements provider.Provider.
func (p *Provider) Open(ctx context.Context, bucket, key string) (io.ReadCloser, *provider.ObjectInfo, error) {
	obj, err := p.get(bucket, key)
	if err != nil {
		return nil, nil, err
	}
	info := obj.info
	return &seekableReadCloser{Reader: bytes.NewReader(obj.data)}, &info, nil
}

// seekableReadCloser keeps the *bytes.Reader seekable while exposing the
// io.ReadCloser the provider interface requires (used for Range/206
// relayed downloads).
type seekableReadCloser struct {
	*bytes.Reader
}

func (s *seekableReadCloser) Close() error { return nil }

// Delete implements provider.Provider.
func (p *Provider) Delete(ctx context.Context, bucket, key string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	k := objKey(bucket, key)
	if _, ok := p.objects[k]; !ok {
		return provider.ErrNotFound
	}
	delete(p.objects, k)
	return nil
}

// Copy implements provider.Provider. The bytes are duplicated so the
// source and destination are independent.
func (p *Provider) Copy(ctx context.Context, srcBucket, srcKey, dstBucket, dstKey string) (*provider.ObjectInfo, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	src, ok := p.objects[objKey(srcBucket, srcKey)]
	if !ok {
		return nil, provider.ErrNotFound
	}
	dst := objKey(dstBucket, dstKey)
	if _, exists := p.objects[dst]; exists {
		return nil, provider.ErrExists
	}
	info := cloneInfo(src.info, dstKey)
	p.objects[dst] = &object{data: append([]byte(nil), src.data...), info: info}
	return &info, nil
}

// Move implements provider.Provider. The source object is removed after
// the destination is written.
func (p *Provider) Move(ctx context.Context, srcBucket, srcKey, dstBucket, dstKey string) (*provider.ObjectInfo, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	srcK := objKey(srcBucket, srcKey)
	src, ok := p.objects[srcK]
	if !ok {
		return nil, provider.ErrNotFound
	}
	dst := objKey(dstBucket, dstKey)
	if _, exists := p.objects[dst]; exists {
		return nil, provider.ErrExists
	}
	info := cloneInfo(src.info, dstKey)
	// Object data is immutable after Put, so the source slice can be
	// shared instead of copied.
	p.objects[dst] = &object{data: src.data, info: info}
	delete(p.objects, srcK)
	return &info, nil
}

// Stat implements provider.Provider.
func (p *Provider) Stat(ctx context.Context, bucket, key string) (*provider.ObjectInfo, error) {
	obj, err := p.get(bucket, key)
	if err != nil {
		return nil, err
	}
	info := obj.info
	return &info, nil
}

// List implements provider.Provider. Keys are returned in lexicographic
// order; Limit defaults to 100 and is capped at 1000.
func (p *Provider) List(ctx context.Context, bucket string, opts provider.ListOptions) (*provider.ListResult, error) {
	limit := provider.ClampLimit(opts.Limit)
	prefix := bucket + "\x00" + opts.Prefix
	p.mu.RLock()
	keys := make([]string, 0, len(p.objects))
	for k := range p.objects {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	start := 0
	if opts.Marker != "" {
		start = sort.SearchStrings(keys, bucket+"\x00"+opts.Marker)
	}
	result := &provider.ListResult{Items: make([]provider.ObjectInfo, 0, limit)}
	var agg *provider.FolderAgg
	if opts.Delimiter != "" {
		agg = provider.NewFolderAgg()
	}
	i := start
	for ; i < len(keys) && len(result.Items) < limit; i++ {
		obj, ok := p.objects[keys[i]]
		var info provider.ObjectInfo
		if ok {
			info = obj.info
			info.Key = strings.TrimPrefix(keys[i], bucket+"\x00")
			info.MetaData = cloneMeta(info.MetaData)
		}
		if !ok {
			continue
		}
		if agg != nil {
			if agg.Fold(opts.Prefix, info, &result.Items) {
				continue
			}
		}
		result.Items = append(result.Items, info)
	}
	p.mu.RUnlock()
	// Marker is always the next raw key to scan; in folder mode this is
	// required so a resumed listing does not re-emit the folders that
	// were already returned.
	if i < len(keys) {
		result.Marker = strings.TrimPrefix(keys[i], bucket+"\x00")
	}
	return result, nil
}

// cloneMeta copies a metadata map so the returned ObjectInfo never
// aliases the live object state.
func cloneMeta(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// SignedDownloadURL implements provider.Provider. Private URLs carry a
// synthetic token so tests can assert the redirect shape.
func (p *Provider) SignedDownloadURL(ctx context.Context, bucket, key string, expiresAt time.Time, opts provider.SignedURLOptions) (string, error) {
	if opts.Domain == "" {
		return "", fmt.Errorf("memory: bucket %q has no download domain", bucket)
	}
	u := strings.TrimRight(opts.Domain, "/") + "/" + url.PathEscape(key)
	q := url.Values{}
	if len(opts.Query) > 0 {
		for k, vs := range opts.Query {
			for _, v := range vs {
				q.Add(k, v)
			}
		}
	}
	if opts.Private {
		q.Set("e", strconv.FormatInt(expiresAt.Unix(), 10))
		q.Set("token", "memory-test-token")
	}
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u, nil
}

// UploadToken implements provider.Provider with a deterministic token
// suitable for tests.
func (p *Provider) UploadToken(ctx context.Context, bucket, key string, expiresAt time.Time, storageType string) (string, error) {
	return "memory:" + bucket + ":" + key + ":" + strconv.FormatInt(expiresAt.Unix(), 10), nil
}

func (p *Provider) get(bucket, key string) (*object, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	obj, ok := p.objects[objKey(bucket, key)]
	if !ok {
		return nil, provider.ErrNotFound
	}
	return obj, nil
}

func objKey(bucket, key string) string { return bucket + "\x00" + key }

func cloneInfo(info provider.ObjectInfo, key string) provider.ObjectInfo {
	info.Key = key
	info.LastModified = time.Now().UTC()
	return info
}
