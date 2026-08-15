// Package fileservice 是 FileService 网关的 Go SDK（仅标准库，无第三方依赖）。
//
// 支持直传、分片断点续传、签名下载、云厂商直传凭证，以及完整的文件管理能力
// （列目录、统计、删除、重命名/移动、复制、建文件夹）。
//
// 快速开始：
//
//	c := fileservice.New("http://127.0.0.1:8080")
//	c.SetToken("sk_your-app-key") // 接入密钥，文件接口唯一鉴权方式
//	obj, err := c.UploadDirect(ctx, "qiniu-agent-resume", "a/b.png", "b.png", fileservice.UploadOptions{})
//
// 管理接口（配置/接入密钥管理）用 SetAdminToken 设置登录会话或 admin_token。
//
// bucket 参数是系统内全局唯一的名称（建议格式：服务商-真实桶名），
// 服务商在网关内部解析，上游不需要知道底层是七牛 / 阿里 / 腾讯。
package fileservice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// DefaultChunkSize 与网关默认一致：8 MiB。网关允许 1 MiB ~ 512 MiB。
const DefaultChunkSize = 8 << 20

// UserAgent 用于标识 SDK 调用。
const UserAgent = "fileservice-go-sdk/0.1.0"

// APIError 是网关返回的非 2xx 响应。
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("fileservice: HTTP %d: %s", e.Status, e.Message)
	}
	return fmt.Sprintf("fileservice: HTTP %d", e.Status)
}

// ---------- 数据模型（与网关 JSON 一一对应） ----------

// Object 描述一个已存储对象。
type Object struct {
	Key          string            `json:"key"`
	Size         int64             `json:"size"`
	ETag         string            `json:"etag,omitempty"`
	MimeType     string            `json:"mime_type,omitempty"`
	LastModified time.Time         `json:"last_modified,omitempty"`
	StorageClass string            `json:"storage_class,omitempty"`
	Md5          string            `json:"md5,omitempty"`
	Region       string            `json:"region,omitempty"`
	EndUser      string            `json:"end_user,omitempty"`
	Expiration   int64             `json:"expiration,omitempty"`
	MetaData     map[string]string `json:"metadata,omitempty"`
}

// Bucket 描述一个已配置（或云厂商账户下发现）的 bucket。
type Bucket struct {
	Name   string `json:"name"`
	Region string `json:"region,omitempty"`
	Domain string `json:"domain,omitempty"`
}

// ListFilesResponse 是一页列目录结果，Marker 非空表示还有下一页。
type ListFilesResponse struct {
	Items  []Object `json:"items"`
	Marker string   `json:"marker"`
}

// Ref 定位一个对象，对应网关 ops/copy、ops/move 的 src/dst。
// Bucket 是系统内全局唯一的名称，服务商在网关内部解析。
type Ref struct {
	Bucket string `json:"bucket"`
	Key    string `json:"key"`
}

// String 返回 "bucket/key" 形式，方便日志与示例。
func (r Ref) String() string { return r.Bucket + "/" + r.Key }

// ParseRef 解析 "bucket/key" 字符串为 Ref。
func ParseRef(s string) (Ref, error) {
	bucket, key, ok := strings.Cut(s, "/")
	if !ok || bucket == "" || key == "" {
		return Ref{}, fmt.Errorf("fileservice: ref must be 'bucket/key', got %q", s)
	}
	return Ref{Bucket: bucket, Key: key}, nil
}

// LoginResponse 是 POST /api/v1/admin/login 的返回。
// Token 是登录会话令牌（仅管理接口）；AppKey 是内置管理密钥（文件接口）。
type LoginResponse struct {
	Token     string    `json:"token"`
	AppKey    string    `json:"app_key"`
	ExpiresAt time.Time `json:"expires_at"`
}

// MintURLResponse 是签名下载链接的返回。
type MintURLResponse struct {
	URL       string    `json:"url"`
	Resource  string    `json:"resource"`
	ExpiresAt time.Time `json:"expires_at"`
}

// UploadTokenResponse 是云厂商直传凭证的返回。
type UploadTokenResponse struct {
	Provider  string    `json:"provider"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Part 描述分片会话中一个已上传的分片。
type Part struct {
	Index int    `json:"index"`
	Size  int64  `json:"size"`
	ETag  string `json:"etag,omitempty"`
}

// Session 描述一个分片上传会话。
type Session struct {
	ID          string            `json:"id"`
	Bucket      string            `json:"bucket"`
	Key         string            `json:"key"`
	TotalSize   int64             `json:"total_size"`
	ChunkSize   int64             `json:"chunk_size"`
	TotalChunks int               `json:"total_chunks"`
	MimeType    string            `json:"mime_type,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
	StorageType string            `json:"storage_type,omitempty"`
	CreatedAt   time.Time         `json:"created_at"`
	UpdatedAt   time.Time         `json:"updated_at"`
	Uploaded    []Part            `json:"uploaded"`
	Missing     []int             `json:"missing"`
}

// ---------- 请求选项 ----------

// UploadOptions 是直传的附加选项。
type UploadOptions struct {
	MimeType    string
	Metadata    map[string]string
	StorageType string
}

// ChunkedUploadOptions 是分片上传的附加选项。
type ChunkedUploadOptions struct {
	MimeType    string
	Metadata    map[string]string
	StorageType string
	// ChunkSize 分片大小，默认 DefaultChunkSize（8 MiB），范围 1 MiB ~ 512 MiB。
	ChunkSize int64
	// SessionID 传入上次会话 ID 即可断点续传：已传分片会被跳过。
	SessionID string
	// OnProgress 每上传完一个分片回调一次 (已完成数, 总分片数)，可为 nil。
	OnProgress func(done, totalChunks int)
}

// MintURLOptions 是生成签名下载链接的选项。
type MintURLOptions struct {
	// Expires 链接有效期；<=0 使用网关默认 TTL。
	Expires time.Duration
	// Download 为 true 时链接强制触发浏览器下载（attachment）。
	Download bool
}

// UploadTokenOptions 是生成云厂商直传凭证的选项。
type UploadTokenOptions struct {
	Expires     time.Duration
	StorageType string
}

// ListFilesOptions 是列目录的选项。
type ListFilesOptions struct {
	Prefix string
	// Folder 为 true 时是目录视图（当前层文件 + 文件夹），否则递归平铺。
	Folder bool
	Marker string
	Limit  int
}

// ---------- 客户端 ----------

// Client 是 FileService 网关的 HTTP 客户端。零值不可用，请用 New 创建。
// Token 保存接入密钥（sk_xxx），文件接口使用；AdminToken 保存登录会话
// 或 admin_token，仅管理接口使用。两者独立，互不通用。
type Client struct {
	BaseURL    string
	Token      string
	AdminToken string
	HTTP       *http.Client
	UserAgent  string
}

// New 创建一个客户端。baseURL 例如 "http://127.0.0.1:8080"。
func New(baseURL string) *Client {
	return &Client{
		BaseURL:   strings.TrimRight(baseURL, "/"),
		HTTP:      &http.Client{Timeout: 60 * time.Second},
		UserAgent: UserAgent,
	}
}

// SetToken 设置接入密钥（sk_xxx），文件接口（上传/下载/管理）使用。
func (c *Client) SetToken(token string) { c.Token = token }

// SetAdminToken 设置管理接口令牌（登录会话 Token 或 admin_token）。
func (c *Client) SetAdminToken(token string) { c.AdminToken = token }

// ---------- 底层请求 ----------

// isAdminPath 报告 apiPath 是否属于管理接口（需要 AdminToken）。
// /api/v1/buckets（列表）是管理接口，但 /api/v1/buckets/{bucket}/files
// 是文件接口，只认接入密钥。
func isAdminPath(apiPath string) bool {
	return strings.HasPrefix(apiPath, "/api/v1/admin/") ||
		strings.HasPrefix(apiPath, "/api/v1/providers/") ||
		apiPath == "/api/v1/buckets"
}

func (c *Client) do(ctx context.Context, method, apiPath string, body io.Reader, contentType string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+apiPath, body)
	if err != nil {
		return err
	}
	cred := c.Token
	if isAdminPath(apiPath) && c.AdminToken != "" {
		cred = c.AdminToken
	}
	if cred != "" {
		req.Header.Set("Authorization", "Bearer "+cred)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := ""
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &e) == nil {
			msg = e.Error
		}
		return &APIError{Status: resp.StatusCode, Message: msg}
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

// doJSON 发送 JSON 请求体并解析 JSON 响应。
func (c *Client) doJSON(ctx context.Context, method, apiPath string, in, out any) error {
	var body io.Reader
	if in != nil {
		buf, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(buf)
	}
	return c.do(ctx, method, apiPath, body, "application/json", out)
}

// escapePath 把 bucket/key 的每一段分别做 URL 转义并拼接。
// key 按 "/" 分段，保留目录层级（整体转义会把 "/" 变成 %2F，破坏网关路由）。
func escapePath(segs ...string) string {
	var b strings.Builder
	first := true
	for _, seg := range segs {
		for _, part := range strings.Split(seg, "/") {
			if !first {
				b.WriteByte('/')
			}
			first = false
			b.WriteString(url.PathEscape(part))
		}
	}
	return b.String()
}

func objectPath(bucket, key string) string {
	return "/api/v1/files/" + escapePath(bucket, key)
}

// ---------- 鉴权与配置 ----------

// Login 用用户名密码登录后台。登录返回两个凭证并分别写入：
// c.Token = app_key（文件接口），c.AdminToken = 会话 Token（管理接口）。
func (c *Client) Login(ctx context.Context, username, password string) (*LoginResponse, error) {
	var out LoginResponse
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/admin/login",
		map[string]string{"username": username, "password": password}, &out); err != nil {
		return nil, err
	}
	c.Token = out.AppKey
	c.AdminToken = out.Token
	return &out, nil
}

// ListBuckets 返回已配置的 bucket 列表（管理接口，需 AdminToken）。
func (c *Client) ListBuckets(ctx context.Context) ([]Bucket, error) {
	var out struct {
		Buckets []Bucket `json:"buckets"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/buckets", nil, "", &out); err != nil {
		return nil, err
	}
	return out.Buckets, nil
}

// BucketGrant 是接入密钥视角下可见的 bucket：只含被授权的 bucket，
// Perms 是该密钥在此 bucket 上的权限点（read/write/delete/manage）。
type BucketGrant struct {
	Name     string   `json:"name"`
	Provider string   `json:"provider"`
	Domain   string   `json:"domain,omitempty"`
	Private  bool     `json:"private"`
	Perms    []string `json:"perms,omitempty"`
}

// ListMyBuckets 返回当前接入密钥（sk_xxx）可访问的 bucket 列表及权限，
// 供接入系统启动时发现可选 bucket。管理密钥返回全部 bucket。
func (c *Client) ListMyBuckets(ctx context.Context) ([]BucketGrant, error) {
	var out struct {
		Buckets []BucketGrant `json:"buckets"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/my/buckets", nil, "", &out); err != nil {
		return nil, err
	}
	return out.Buckets, nil
}

// ListProviderBuckets 拉取云厂商账户下可发现的 bucket 列表。
func (c *Client) ListProviderBuckets(ctx context.Context, provider string) ([]Bucket, error) {
	var out struct {
		Buckets []Bucket `json:"buckets"`
	}
	apiPath := "/api/v1/providers/" + url.PathEscape(provider) + "/buckets"
	if err := c.do(ctx, http.MethodGet, apiPath, nil, "", &out); err != nil {
		return nil, err
	}
	return out.Buckets, nil
}

// GetConfig 读取系统配置（服务商 + bucket）。
func (c *Client) GetConfig(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	if err := c.do(ctx, http.MethodGet, "/api/v1/admin/config", nil, "", &out); err != nil {
		return nil, err
	}
	return out, nil
}

// PutConfig 写入系统配置。providers 与 buckets 的结构见 docs/API.md。
func (c *Client) PutConfig(ctx context.Context, providers any, buckets any) (map[string]any, error) {
	var out map[string]any
	if err := c.doJSON(ctx, http.MethodPut, "/api/v1/admin/config",
		map[string]any{"providers": providers, "buckets": buckets}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ---------- 文件管理 ----------

// ListFiles 列目录。folder=true 时为目录视图（该层文件 + 文件夹）。
func (c *Client) ListFiles(ctx context.Context, bucket string, opts ListFilesOptions) (*ListFilesResponse, error) {
	q := url.Values{}
	if opts.Prefix != "" {
		q.Set("prefix", opts.Prefix)
	}
	if opts.Folder {
		q.Set("folder", "1")
	}
	if opts.Marker != "" {
		q.Set("marker", opts.Marker)
	}
	if opts.Limit > 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	apiPath := "/api/v1/buckets/" + escapePath(bucket) + "/files"
	if s := q.Encode(); s != "" {
		apiPath += "?" + s
	}
	var out ListFilesResponse
	if err := c.do(ctx, http.MethodGet, apiPath, nil, "", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Stat 查询对象元信息。
func (c *Client) Stat(ctx context.Context, bucket, key string) (*Object, error) {
	var out struct {
		Object Object `json:"object"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/meta/"+escapePath(bucket, key), nil, "", &out); err != nil {
		return nil, err
	}
	return &out.Object, nil
}

// Delete 删除对象；key 以 "/" 结尾时递归删除整个文件夹。
func (c *Client) Delete(ctx context.Context, bucket, key string) error {
	return c.do(ctx, http.MethodDelete, objectPath(bucket, key), nil, "", nil)
}

// CreateFolder 创建空文件夹（key 会自动补 "/"）。
func (c *Client) CreateFolder(ctx context.Context, bucket, folder string) (*Object, error) {
	if !strings.HasSuffix(folder, "/") {
		folder += "/"
	}
	var out struct {
		Object Object `json:"object"`
	}
	if err := c.do(ctx, http.MethodPut, "/api/v1/folders/"+escapePath(bucket, folder), nil, "", &out); err != nil {
		return nil, err
	}
	return &out.Object, nil
}

// Copy 复制对象到新位置（可用于重命名目录）。
func (c *Client) Copy(ctx context.Context, src, dst Ref) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/ops/copy",
		map[string]any{"src": src, "dst": dst}, nil)
}

// Move 移动/重命名对象（src 是文件夹时递归移动）。
func (c *Client) Move(ctx context.Context, src, dst Ref) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/ops/move",
		map[string]any{"src": src, "dst": dst}, nil)
}

// ---------- 下载 ----------

// MintURL 生成网关签名下载链接。
func (c *Client) MintURL(ctx context.Context, bucket, key string, opts MintURLOptions) (*MintURLResponse, error) {
	q := url.Values{}
	if opts.Expires > 0 {
		q.Set("expires", strconv.FormatInt(int64(opts.Expires.Seconds()), 10))
	}
	if opts.Download {
		q.Set("download", "1")
	}
	apiPath := "/api/v1/url/" + escapePath(bucket, key)
	if s := q.Encode(); s != "" {
		apiPath += "?" + s
	}
	var out MintURLResponse
	if err := c.do(ctx, http.MethodGet, apiPath, nil, "", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Download 生成签名链接并下载到本地文件，返回 dest 路径。
func (c *Client) Download(ctx context.Context, bucket, key, dest string) error {
	u, err := c.MintURL(ctx, bucket, key, MintURLOptions{})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.URL, nil)
	if err != nil {
		return err
	}
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return &APIError{Status: resp.StatusCode, Message: strings.TrimSpace(string(data))}
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(f, resp.Body)
	return err
}

// ---------- 上传 ----------

// UploadDirect 直传本地文件（PUT 原始字节流），适合小文件（建议 < 100 MiB）。
// 大文件请用 Upload 分片上传。
func (c *Client) UploadDirect(ctx context.Context, bucket, key, filePath string, opts UploadOptions) (*Object, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	ct := opts.MimeType
	if ct == "" {
		ct = mime.TypeByExtension(filepath.Ext(key))
	}
	if ct == "" {
		ct = "application/octet-stream"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.BaseURL+objectPath(bucket, key), f)
	if err != nil {
		return nil, err
	}
	// http.NewRequest 不会自动从 *os.File 推断 Content-Length，
	// 显式设置让网关走快路径（避免按未知长度落盘 spool）。
	if st, serr := f.Stat(); serr == nil {
		req.ContentLength = st.Size()
	}
	req.Header.Set("Content-Type", ct)
	applyMetaHeaders(req, opts.Metadata)
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := ""
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &e) == nil {
			msg = e.Error
		}
		return nil, &APIError{Status: resp.StatusCode, Message: msg}
	}
	var out struct {
		Object Object `json:"object"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return &out.Object, nil
}

// Upload 分片上传 + 断点续传。传 ChunkedUploadOptions.SessionID 可续传上次的会话。
// 返回完成后网关返回的对象信息。
func (c *Client) Upload(ctx context.Context, bucket, key, filePath string, opts ChunkedUploadOptions) (*Object, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	total := st.Size()
	chunkSize := opts.ChunkSize
	if chunkSize <= 0 {
		chunkSize = DefaultChunkSize
	}
	ct := opts.MimeType
	if ct == "" {
		ct = mime.TypeByExtension(filepath.Ext(key))
	}
	if ct == "" {
		ct = "application/octet-stream"
	}
	sessReq := map[string]any{
		"bucket":       bucket,
		"key":          key,
		"total_size":   total,
		"chunk_size":   chunkSize,
		"mime_type":    ct,
		"metadata":     opts.Metadata,
		"storage_type": opts.StorageType,
	}
	if opts.SessionID != "" {
		sessReq["session_id"] = opts.SessionID
	}
	var sess Session
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/upload/sessions", sessReq, &sess); err != nil {
		return nil, err
	}
	done := make(map[int]bool, len(sess.Uploaded))
	for _, p := range sess.Uploaded {
		done[p.Index] = true
	}
	for i := 0; i < sess.TotalChunks; i++ {
		if done[i] {
			continue // 断点续传：跳过已传分片
		}
		start := int64(i) * sess.ChunkSize
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			return nil, err
		}
		// 最后一片可能不足 chunkSize，网关按实际大小校验。
		chunk := make([]byte, sess.ChunkSize)
		n, err := io.ReadFull(f, chunk)
		if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
			return nil, err
		}
		chunk = chunk[:n]
		apiPath := fmt.Sprintf("/api/v1/upload/sessions/%s/chunks/%d", url.PathEscape(sess.ID), i)
		if err := c.do(ctx, http.MethodPut, apiPath, bytes.NewReader(chunk), "application/octet-stream", nil); err != nil {
			return nil, err
		}
		if opts.OnProgress != nil {
			opts.OnProgress(i+1, sess.TotalChunks)
		}
	}
	var out struct {
		Object Object `json:"object"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/v1/upload/sessions/"+url.PathEscape(sess.ID)+"/complete", nil, "", &out); err != nil {
		return nil, err
	}
	return &out.Object, nil
}

// UploadToken 生成云厂商直传凭证（公网客户端可凭 token 直传，文件不经过网关）。
func (c *Client) UploadToken(ctx context.Context, bucket, key string, opts UploadTokenOptions) (*UploadTokenResponse, error) {
	req := map[string]any{
		"bucket": bucket,
		"key":    key,
	}
	if opts.Expires > 0 {
		req["expires_seconds"] = int64(opts.Expires.Seconds())
	}
	if opts.StorageType != "" {
		req["storage_type"] = opts.StorageType
	}
	var out UploadTokenResponse
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/upload-tokens", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func applyMetaHeaders(req *http.Request, meta map[string]string) {
	for k, v := range meta {
		req.Header.Set("x-fs-meta-"+k, v)
	}
}
