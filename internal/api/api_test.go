package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fileservice/internal/appkey"
	"fileservice/internal/auth"
	"fileservice/internal/config"
	"fileservice/internal/provider"
	"fileservice/internal/provider/memory"
	"fileservice/internal/upload"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	testSecret = "test-app-secret"
	testAdmin  = "test-admin-token"
	testUser   = "admin"
	testPass   = "test-admin-pass"
)

// testAppKey is the admin console's built-in app key derived from
// testSecret; file APIs accept only app keys, never the admin token.
var testAppKey = auth.AdminAppKey(testSecret)

func newTestServer(t *testing.T) (*httptest.Server, *Server) {
	t.Helper()
	cfg := config.Defaults()
	cfg.Auth.AppSecret = testSecret
	cfg.Auth.AdminToken = testAdmin
	cfg.Auth.AdminUsername = testUser
	cfg.Auth.AdminPassword = testPass
	cfg.Auth.DefaultTTL = time.Hour
	cfg.Auth.UpstreamTTL = time.Minute
	cfg.Auth.AdminSessionTTL = time.Hour

	reg := provider.NewRegistry()
	mem := memory.New()
	if err := reg.Register(provider.BucketRoute{
		ProviderName: "demo",
		Name:         "test",
		Provider:     mem,
		Domain:       "http://cdn.example.com",
		Private:      true,
	}); err != nil {
		t.Fatal(err)
	}
	store, err := upload.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	keys, err := appkey.NewStore(t.TempDir() + "/appkeys.json")
	if err != nil {
		t.Fatal(err)
	}
	srv := New(&cfg, reg, store, slog.New(slog.DiscardHandler), nil, keys)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, srv
}

func adminReq(t *testing.T, method, url string, body io.Reader) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+testAdmin)
	return req
}

// keyReq authenticates like adminReq but with the admin console's
// built-in app key, which is what file APIs accept now (登录凭证不再用于文件接口)。
func keyReq(t *testing.T, method, url string, body io.Reader) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+testAppKey)
	return req
}

func do(t *testing.T, req *http.Request) *http.Response {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// stubCM is a minimal ConfigManager for exercising the admin config
// endpoints without touching the real registry.
type stubCM struct {
	dc  *config.DynamicConfig
	err error
}

func (s *stubCM) Snapshot() *config.DynamicConfig { return s.dc }
func (s *stubCM) Apply(dc *config.DynamicConfig) error {
	if s.err != nil {
		return s.err
	}
	if err := dc.Validate(); err != nil {
		return err
	}
	s.dc = dc
	return nil
}

func TestHealth(t *testing.T) {
	ts, _ := newTestServer(t)
	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
}

func TestAdminAuthRequired(t *testing.T) {
	ts, _ := newTestServer(t)
	req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/files/test/hello.txt", strings.NewReader("hello"))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", resp.StatusCode)
	}
}

func TestFileLifecycle(t *testing.T) {
	ts, _ := newTestServer(t)

	// Upload.
	resp := do(t, keyReq(t, http.MethodPut, ts.URL+"/api/v1/files/test/hello.txt", strings.NewReader("hello world")))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("upload: want 200, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	// Stat.
	resp = do(t, keyReq(t, http.MethodGet, ts.URL+"/api/v1/meta/test/hello.txt", nil))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stat: want 200, got %d", resp.StatusCode)
	}
	var stat struct {
		Object struct {
			Key  string `json:"key"`
			Size int64  `json:"size"`
		} `json:"object"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&stat); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if stat.Object.Key != "hello.txt" || stat.Object.Size != 11 {
		t.Fatalf("unexpected stat: %+v", stat.Object)
	}

	// List.
	resp = do(t, keyReq(t, http.MethodGet, ts.URL+"/api/v1/buckets/test/files", nil))
	var list struct {
		Items []provider.ObjectInfo `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(list.Items) != 1 || list.Items[0].Key != "hello.txt" {
		t.Fatalf("unexpected list: %+v", list.Items)
	}

	// Mint a signed URL, then follow it to the provider redirect.
	resp = do(t, keyReq(t, http.MethodGet, ts.URL+"/api/v1/url/test/hello.txt", nil))
	var minted struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&minted); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if minted.URL == "" || !strings.Contains(minted.URL, "exp=") || !strings.Contains(minted.URL, "sig=") {
		t.Fatalf("unexpected minted URL: %s", minted.URL)
	}
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Get(minted.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("download: want 302, got %d", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); !strings.HasPrefix(loc, "http://cdn.example.com/hello.txt") {
		t.Fatalf("unexpected redirect: %s", loc)
	}

	// Tampered signature is rejected.
	tampered := strings.Replace(minted.URL, "sig=", "sig=deadbeef", 1)
	resp, err = client.Get(tampered)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("tampered: want 403, got %d", resp.StatusCode)
	}

	// Delete, then stat must 404.
	resp = do(t, keyReq(t, http.MethodDelete, ts.URL+"/api/v1/files/test/hello.txt", nil))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete: want 200, got %d", resp.StatusCode)
	}
	resp = do(t, keyReq(t, http.MethodGet, ts.URL+"/api/v1/meta/test/hello.txt", nil))
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("stat after delete: want 404, got %d", resp.StatusCode)
	}
}

func TestChunkedUploadWithResume(t *testing.T) {
	ts, _ := newTestServer(t)
	base := ts.URL + "/api/v1/upload/sessions"

	chunkSize := int64(1 << 20)
	totalSize := chunkSize*2 + chunkSize/2
	create := func(sessionID string) (*http.Response, map[string]any) {
		body := map[string]any{
			"bucket":     "test",
			"key":        "big.bin",
			"total_size": totalSize,
			"chunk_size": chunkSize,
		}
		if sessionID != "" {
			body["session_id"] = sessionID
		}
		data, _ := json.Marshal(body)
		resp := do(t, keyReq(t, http.MethodPost, base, bytes.NewReader(data)))
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		resp.Body.Close()
		return resp, out
	}

	resp, sess := create("")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: want 201, got %d (%v)", resp.StatusCode, sess)
	}
	id := sess["id"].(string)

	// Upload two chunks.
	for _, idx := range []int{0, 1} {
		resp := do(t, keyReq(t, http.MethodPut, base+"/"+id+"/chunks/"+strconv.Itoa(idx), strings.NewReader(strings.Repeat("x", int(chunkSize)))))
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("chunk %d: want 200, got %d", idx, resp.StatusCode)
		}
		resp.Body.Close()
	}

	// Status shows progress (resume point).
	resp = do(t, keyReq(t, http.MethodGet, base+"/"+id, nil))
	var status struct {
		Uploaded []upload.Part `json:"uploaded"`
		Missing  []int         `json:"missing"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(status.Uploaded) != 2 || len(status.Missing) != 1 || status.Missing[0] != 2 {
		t.Fatalf("want 2 uploaded / missing [2], got %+v / %v", status.Uploaded, status.Missing)
	}

	// Completing early conflicts.
	resp = do(t, keyReq(t, http.MethodPost, base+"/"+id+"/complete", nil))
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("early complete: want 409, got %d", resp.StatusCode)
	}

	// Resume with the stored session id: server returns the same session.
	resp, resumed := create(id)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("resume: want 200, got %d (%v)", resp.StatusCode, resumed)
	}
	if resumed["id"] != id {
		t.Fatalf("resume: want session %s, got %v", id, resumed["id"])
	}

	// Upload the last chunk and complete.
	resp = do(t, keyReq(t, http.MethodPut, base+"/"+id+"/chunks/2", strings.NewReader(strings.Repeat("y", int(chunkSize/2)))))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chunk 2: want 200, got %d", resp.StatusCode)
	}
	resp = do(t, keyReq(t, http.MethodPost, base+"/"+id+"/complete", nil))
	var done struct {
		Object struct {
			Key  string `json:"key"`
			Size int64  `json:"size"`
		} `json:"object"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&done); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("complete: want 200, got %d", resp.StatusCode)
	}
	if done.Object.Key != "big.bin" || done.Object.Size != totalSize {
		t.Fatalf("unexpected object: %+v", done.Object)
	}

	// Relay reads it back through the gateway.
	resp = do(t, keyReq(t, http.MethodGet, ts.URL+"/api/v1/relay/test/big.bin", nil))
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || int64(len(body)) != totalSize {
		t.Fatalf("relay: status %d, len %d", resp.StatusCode, len(body))
	}
}

func TestUploadToken(t *testing.T) {
	ts, _ := newTestServer(t)
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/upload-tokens", strings.NewReader(`{"bucket":"test","key":"uploads/a.txt","expires_seconds":600}`))
	req.Header.Set("Authorization", "Bearer "+testAppKey)
	req.Header.Set("Content-Type", "application/json")
	resp := do(t, req)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
	var out struct {
		Provider string `json:"provider"`
		Token    string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Provider != "memory" || !strings.HasPrefix(out.Token, "memory:") {
		t.Fatalf("unexpected token response: %+v", out)
	}
}

// TestRelayDownloadAttachmentAndRange covers the self-hosted relay path:
// a bucket download domain that points back at the gateway should serve
// the object directly with attachment/range semantics instead of
// redirecting to an unserved path.
func TestRelayDownloadAttachmentAndRange(t *testing.T) {
	cfg := config.Defaults()
	cfg.Auth.AppSecret = testSecret
	cfg.Auth.AdminToken = testAdmin
	cfg.Auth.DefaultTTL = time.Hour
	cfg.Auth.UpstreamTTL = time.Minute

	reg := provider.NewRegistry()
	mem := memory.New()
	store, err := upload.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := New(&cfg, reg, store, slog.New(slog.DiscardHandler), nil, nil)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	if err := reg.Register(provider.BucketRoute{
		ProviderName: "demo",
		Name:         "self",
		Provider:     mem,
		Domain:       ts.URL,
		Private:      true,
	}); err != nil {
		t.Fatal(err)
	}

	content := []byte("hello range world")
	if _, err := mem.Put(context.Background(), "self", "a.txt", bytes.NewReader(content), int64(len(content)), provider.PutOptions{MimeType: "text/plain"}); err != nil {
		t.Fatal(err)
	}

	// Mint a download URL (download=1) and follow the signed link.
	resp := do(t, keyReq(t, http.MethodGet, ts.URL+"/api/v1/url/self/a.txt?download=1", nil))
	var minted struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&minted); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !strings.Contains(minted.URL, "download=1") {
		t.Fatalf("minted URL missing download=1: %s", minted.URL)
	}

	req, _ := http.NewRequest(http.MethodGet, minted.URL, nil)
	resp = do(t, req)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("download: want 200, got %d", resp.StatusCode)
	}
	if !strings.Contains(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("download: missing Content-Disposition attachment, got %q", resp.Header.Get("Content-Disposition"))
	}
	if !bytes.Equal(body, content) {
		t.Fatalf("download body mismatch: %q", body)
	}

	// Range request should answer with 206 + Content-Range.
	req, _ = http.NewRequest(http.MethodGet, minted.URL, nil)
	req.Header.Set("Range", "bytes=0-4")
	resp = do(t, req)
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("range: want 206, got %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Range"); got != "bytes 0-4/17" {
		t.Fatalf("range: Content-Range = %q", got)
	}
	if string(body) != "hello" {
		t.Fatalf("range body = %q", body)
	}
}

// TestMintURLChineseKey verifies a signed URL round-trips for keys with
// non-ASCII characters: the URL must be escaped exactly once so the
// signature (over the real key) validates when the request arrives.
func TestMintURLChineseKey(t *testing.T) {
	cfg := config.Defaults()
	cfg.Auth.AppSecret = testSecret
	cfg.Auth.AdminToken = testAdmin
	cfg.Auth.DefaultTTL = time.Hour
	cfg.Auth.UpstreamTTL = time.Minute

	reg := provider.NewRegistry()
	mem := memory.New()
	store, err := upload.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := New(&cfg, reg, store, slog.New(slog.DiscardHandler), nil, nil)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	if err := reg.Register(provider.BucketRoute{
		ProviderName: "demo",
		Name:         "self",
		Provider:     mem,
		Domain:       ts.URL,
		Private:      true,
	}); err != nil {
		t.Fatal(err)
	}

	key := "qiniu测试/photo.jpeg"
	content := []byte("image-bytes")
	if _, err := mem.Put(context.Background(), "self", key, bytes.NewReader(content), int64(len(content)), provider.PutOptions{MimeType: "image/jpeg"}); err != nil {
		t.Fatal(err)
	}

	// Mint via the API; the key segment is percent-encoded once.
	encKey := "qiniu%E6%B5%8B%E8%AF%95/photo.jpeg"
	resp := do(t, keyReq(t, http.MethodGet, ts.URL+"/api/v1/url/self/"+encKey, nil))
	var minted struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&minted); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if strings.Contains(minted.URL, "%25") {
		t.Fatalf("minted URL is double-escaped: %s", minted.URL)
	}

	req, _ := http.NewRequest(http.MethodGet, minted.URL, nil)
	resp = do(t, req)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("download: want 200, got %d (%s)", resp.StatusCode, body)
	}
	if !bytes.Equal(body, content) {
		t.Fatalf("body mismatch: %q", body)
	}
}

// qiniuNamed wraps the memory provider so the gateway routes attachment
// params through the qiniu branch of the download handler.
type qiniuNamed struct{ *memory.Provider }

func (qiniuNamed) Name() string { return "qiniu" }

// TestDownloadAttnameSignedUpstream verifies download=1 puts attname into
// the upstream URL before the provider signs it. Appending it afterwards
// (as used to happen) invalidates the Kodo token and yields 403.
func TestDownloadAttnameSignedUpstream(t *testing.T) {
	cfg := config.Defaults()
	cfg.Auth.AppSecret = testSecret
	cfg.Auth.AdminToken = testAdmin
	cfg.Auth.DefaultTTL = time.Hour
	cfg.Auth.UpstreamTTL = time.Minute

	reg := provider.NewRegistry()
	mem := qiniuNamed{memory.New()}
	store, err := upload.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := New(&cfg, reg, store, slog.New(slog.DiscardHandler), nil, nil)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	if err := reg.Register(provider.BucketRoute{
		ProviderName: "demo",
		Name:         "test",
		Provider:     mem,
		Domain:       "http://cdn.example.com",
		Private:      true,
	}); err != nil {
		t.Fatal(err)
	}

	content := []byte("attachment data")
	if _, err := mem.Put(context.Background(), "test", "a.txt", bytes.NewReader(content), int64(len(content)), provider.PutOptions{MimeType: "text/plain"}); err != nil {
		t.Fatal(err)
	}

	resp := do(t, keyReq(t, http.MethodGet, ts.URL+"/api/v1/url/test/a.txt?download=1", nil))
	var minted struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&minted); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequest(http.MethodGet, minted.URL, nil)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("want 302 redirect to CDN, got %d", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	if !strings.Contains(loc, "attname=a.txt") {
		t.Fatalf("upstream URL missing attname: %s", loc)
	}
	// attname must sit inside the signed query (before e= / token=), not
	// appended after signing.
	if i := strings.Index(loc, "attname=a.txt"); i < 0 || strings.Contains(loc[:i], "&e=") || strings.Contains(loc[:i], "&token=") {
		t.Fatalf("attname appended after signing: %s", loc)
	}
}

func TestBuckets(t *testing.T) {
	ts, _ := newTestServer(t)
	resp := do(t, adminReq(t, http.MethodGet, ts.URL+"/api/v1/buckets", nil))
	defer resp.Body.Close()
	var out struct {
		Buckets []struct {
			Name     string `json:"name"`
			Private  bool   `json:"private"`
			Provider string `json:"provider"`
		} `json:"buckets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Buckets) != 1 || out.Buckets[0].Name != "test" || !out.Buckets[0].Private || out.Buckets[0].Provider != "demo" {
		t.Fatalf("unexpected buckets: %+v", out.Buckets)
	}
}

type listerProvider struct {
	*memory.Provider
	names []string
}

func (l *listerProvider) ListBuckets(ctx context.Context) ([]provider.BucketInfo, error) {
	out := make([]provider.BucketInfo, 0, len(l.names))
	for _, n := range l.names {
		out = append(out, provider.BucketInfo{Name: n})
	}
	return out, nil
}

// recordingProvider records the PutOptions of the last Put so tests can
// assert storage type propagation.
type recordingProvider struct {
	*memory.Provider
	putOpts []provider.PutOptions
}

func (r *recordingProvider) Put(ctx context.Context, bucket, key string, src io.Reader, size int64, opts provider.PutOptions) (*provider.ObjectInfo, error) {
	r.putOpts = append(r.putOpts, opts)
	return r.Provider.Put(ctx, bucket, key, src, size, opts)
}

// TestSessionStorageTypePropagation verifies storage_type survives the
// resumable session and reaches the provider PutOptions.
func TestSessionStorageTypePropagation(t *testing.T) {
	cfg := config.Defaults()
	cfg.Auth.AppSecret = testSecret
	cfg.Auth.AdminToken = testAdmin
	cfg.Auth.DefaultTTL = time.Hour

	reg := provider.NewRegistry()
	rec := &recordingProvider{Provider: memory.New()}
	if err := reg.Register(provider.BucketRoute{
		ProviderName: "demo",
		Name:         "test",
		Provider:     rec,
		Domain:       "http://cdn.example.com",
		Private:      true,
	}); err != nil {
		t.Fatal(err)
	}
	store, err := upload.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := New(&cfg, reg, store, slog.New(slog.DiscardHandler), nil, nil)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	body := strings.NewReader(`{"bucket":"test","key":"dir/archive.bin","total_size":5,"chunk_size":1048576,"mime_type":"application/octet-stream","storage_type":"archive"}`)
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/upload/sessions", body)
	req.Header.Set("Authorization", "Bearer "+testAppKey)
	req.Header.Set("Content-Type", "application/json")
	resp := do(t, req)
	var created struct {
		ID          string `json:"id"`
		StorageType string `json:"storage_type"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if created.StorageType != "archive" {
		t.Fatalf("session storage_type = %q", created.StorageType)
	}

	req, _ = http.NewRequest(http.MethodPut, ts.URL+"/api/v1/upload/sessions/"+created.ID+"/chunks/0", strings.NewReader("hello"))
	req.Header.Set("Authorization", "Bearer "+testAppKey)
	resp = do(t, req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("chunk upload: %d", resp.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/v1/upload/sessions/"+created.ID+"/complete", nil)
	req.Header.Set("Authorization", "Bearer "+testAppKey)
	resp = do(t, req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("complete: %d", resp.StatusCode)
	}
	if len(rec.putOpts) != 1 || rec.putOpts[0].StorageType != "archive" {
		t.Fatalf("provider PutOptions = %+v", rec.putOpts)
	}
}

func TestListProviderBuckets(t *testing.T) {
	cfg := config.Defaults()
	cfg.Auth.AppSecret = testSecret
	cfg.Auth.AdminToken = testAdmin
	reg := provider.NewRegistry()
	if err := reg.Register(provider.BucketRoute{
		ProviderName: "demo",
		Name:         "test",
		Provider:     memory.New(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(provider.BucketRoute{
		ProviderName: "oss",
		Name:         "bkt-a",
		Provider:     &listerProvider{Provider: memory.New(), names: []string{"bkt-a", "bkt-b"}},
	}); err != nil {
		t.Fatal(err)
	}
	// A provider without any bucket route is still discoverable for
	// account-level operations.
	reg.RegisterProvider("oss-empty", &listerProvider{Provider: memory.New(), names: []string{"only-bucket"}})
	store, err := upload.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := New(&cfg, reg, store, slog.New(slog.DiscardHandler), nil, nil)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// The memory provider does not implement bucket listing.
	resp := do(t, adminReq(t, http.MethodGet, ts.URL+"/api/v1/providers/demo/buckets", nil))
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("memory provider: want 501, got %d", resp.StatusCode)
	}

	// A provider implementing BucketLister returns its buckets.
	resp = do(t, adminReq(t, http.MethodGet, ts.URL+"/api/v1/providers/oss/buckets", nil))
	var out struct {
		Buckets []provider.BucketInfo `json:"buckets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(out.Buckets) != 2 || out.Buckets[1].Name != "bkt-b" {
		t.Fatalf("lister: status %d buckets %+v", resp.StatusCode, out.Buckets)
	}

	// Bucket-less provider resolves too.
	resp = do(t, adminReq(t, http.MethodGet, ts.URL+"/api/v1/providers/oss-empty/buckets", nil))
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(out.Buckets) != 1 || out.Buckets[0].Name != "only-bucket" {
		t.Fatalf("empty provider: status %d buckets %+v", resp.StatusCode, out.Buckets)
	}

	// Unknown provider is 404.
	resp = do(t, adminReq(t, http.MethodGet, ts.URL+"/api/v1/providers/nope/buckets", nil))
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown provider: want 404, got %d", resp.StatusCode)
	}
}

func TestAdminUI(t *testing.T) {
	ts, _ := newTestServer(t)

	// The console page is public (no token) so browsers can load it.
	resp, err := http.Get(ts.URL + "/admin")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
	if !strings.Contains(string(body), `id="root"`) {
		t.Fatal("admin ui should render the react root")
	}

	// Every bundled asset referenced by the page loads without a token.
	re := regexp.MustCompile(`/admin/assets/[^" ]+\.js`)
	assets := re.FindAllString(string(body), -1)
	if len(assets) == 0 {
		t.Fatal("no bundled assets referenced")
	}
	for _, a := range assets {
		resp, err := http.Get(ts.URL + a)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("asset %s: want 200, got %d", a, resp.StatusCode)
		}
	}

	// The management API behind the console still requires the token.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/buckets", nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("api without token: want 401, got %d", resp.StatusCode)
	}
}

func TestAdminLogin(t *testing.T) {
	ts, srv := newTestServer(t)
	login := func(username, password string) (*http.Response, string) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"username": username, "password": password})
		resp := do(t, adminReq(t, http.MethodPost, ts.URL+"/api/v1/admin/login", bytes.NewReader(body)))
		var out struct {
			Token string `json:"token"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		resp.Body.Close()
		return resp, out.Token
	}

	// Wrong password is rejected.
	resp, _ := login(testUser, "wrong-password")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong password: want 401, got %d", resp.StatusCode)
	}

	// Correct credentials yield a session token.
	resp, token := login(testUser, testPass)
	if resp.StatusCode != http.StatusOK || token == "" || !strings.Contains(token, ".") {
		t.Fatalf("login: status %d token %q", resp.StatusCode, token)
	}

	// The session token authorizes admin endpoints.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/buckets", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp = do(t, req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("session token: want 200, got %d", resp.StatusCode)
	}

	// An expired session token is rejected.
	expired := time.Now().Add(-time.Minute)
	sig := srv.signer.Sign(adminSessionResource, expired, "")
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/api/v1/buckets", nil)
	req.Header.Set("Authorization", "Bearer "+strconv.FormatInt(expired.Unix(), 10)+"."+sig["sig"])
	resp = do(t, req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expired session: want 401, got %d", resp.StatusCode)
	}

	// The static admin token still works for API clients.
	resp = do(t, adminReq(t, http.MethodGet, ts.URL+"/api/v1/buckets", nil))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("static token: want 200, got %d", resp.StatusCode)
	}
}

func TestAdminConfig(t *testing.T) {
	cfg := config.Defaults()
	cfg.Auth.AppSecret = testSecret
	cfg.Auth.AdminToken = testAdmin
	reg := provider.NewRegistry()
	store, err := upload.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cm := &stubCM{dc: &config.DynamicConfig{
		Providers: map[string]config.ProviderConfig{
			"demo": {Type: "memory"},
		},
	}}
	srv := New(&cfg, reg, store, slog.New(slog.DiscardHandler), cm, nil)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp := do(t, adminReq(t, http.MethodGet, ts.URL+"/api/v1/admin/config", nil))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET config status = %d", resp.StatusCode)
	}
	var got config.DynamicConfig
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got.Providers["demo"].Type != "memory" {
		t.Fatalf("unexpected providers: %+v", got.Providers)
	}

	// PUT applies a new config and returns the applied snapshot.
	body := []byte(`{"providers":{"oss":{"type":"aliyun","access_key":"ak","secret_key":"sk","region_id":"oss-cn-hangzhou"}},"buckets":[{"name":"bkt","provider":"oss"}]}`)
	resp = do(t, adminReq(t, http.MethodPut, ts.URL+"/api/v1/admin/config", bytes.NewReader(body)))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT config status = %d", resp.StatusCode)
	}
	resp.Body.Close()
	if cm.dc.Buckets[0].Name != "bkt" || !cm.dc.Buckets[0].IsPrivate() {
		t.Fatalf("applied config not as expected: %+v", cm.dc)
	}

	// Invalid config (bucket referencing unknown provider) is rejected.
	body = []byte(`{"providers":{},"buckets":[{"name":"bkt","provider":"nope"}]}`)
	resp = do(t, adminReq(t, http.MethodPut, ts.URL+"/api/v1/admin/config", bytes.NewReader(body)))
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid PUT status = %d, want 400", resp.StatusCode)
	}
	resp.Body.Close()
	if cm.dc.Buckets[0].Provider != "oss" {
		t.Fatalf("failed PUT must not change applied config: %+v", cm.dc)
	}

	// Unauthenticated access is rejected.
	resp, err = http.Get(ts.URL + "/api/v1/admin/config")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d, want 401", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestFolderViewAndDelete(t *testing.T) {
	ts, _ := newTestServer(t)
	put := func(key, body string) {
		t.Helper()
		resp := do(t, keyReq(t, http.MethodPut, ts.URL+"/api/v1/files/test/"+key, strings.NewReader(body)))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("put %s: want 200, got %d", key, resp.StatusCode)
		}
	}
	put("a/b/c.txt", "c")
	put("a/d.txt", "d")
	put("e.txt", "e")
	put("a/b/", "")

	// Folder view at root: one folder "a/", one file "e.txt".
	resp := do(t, keyReq(t, http.MethodGet, ts.URL+"/api/v1/buckets/test/files?folder=1", nil))
	var list struct {
		Items []provider.ObjectInfo `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(list.Items) != 2 || list.Items[0].Key != "a/" || list.Items[1].Key != "e.txt" {
		t.Fatalf("root folder view: %+v", list.Items)
	}

	// Enter folder a/: one folder "a/b/", one file "a/d.txt".
	resp = do(t, keyReq(t, http.MethodGet, ts.URL+"/api/v1/buckets/test/files?folder=1&prefix=a/", nil))
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(list.Items) != 2 || list.Items[0].Key != "a/b/" || list.Items[1].Key != "a/d.txt" {
		t.Fatalf("folder view a/: %+v", list.Items)
	}

	// Flat listing still returns every object.
	resp = do(t, keyReq(t, http.MethodGet, ts.URL+"/api/v1/buckets/test/files?prefix=a/", nil))
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(list.Items) != 3 {
		t.Fatalf("flat listing under a/: want 3, got %+v", list.Items)
	}

	// Deleting the folder removes every object under it, including the
	// synthetic directory entry.
	resp = do(t, keyReq(t, http.MethodDelete, ts.URL+"/api/v1/files/test/a/", nil))
	var del struct {
		Objects int `json:"objects"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&del); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || del.Objects != 3 {
		t.Fatalf("folder delete: status %d objects %d", resp.StatusCode, del.Objects)
	}
	resp = do(t, keyReq(t, http.MethodGet, ts.URL+"/api/v1/buckets/test/files?folder=1", nil))
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(list.Items) != 1 || list.Items[0].Key != "e.txt" {
		t.Fatalf("after folder delete: %+v", list.Items)
	}
}

func TestFolderCreateCopyMoveRename(t *testing.T) {
	ts, _ := newTestServer(t)
	put := func(key, body string) {
		t.Helper()
		resp := do(t, keyReq(t, http.MethodPut, ts.URL+"/api/v1/files/test/"+key, strings.NewReader(body)))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("put %s: want 200, got %d", key, resp.StatusCode)
		}
	}
	put("docs/readme.md", "readme")
	put("docs/guide/start.md", "start")

	// Create a folder marker.
	resp := do(t, keyReq(t, http.MethodPut, ts.URL+"/api/v1/folders/test/archive/", nil))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create folder: want 200, got %d", resp.StatusCode)
	}
	var stat struct {
		Object struct {
			Key  string `json:"key"`
			Size int64  `json:"size"`
		} `json:"object"`
	}
	resp = do(t, keyReq(t, http.MethodGet, ts.URL+"/api/v1/meta/test/archive/", nil))
	if err := json.NewDecoder(resp.Body).Decode(&stat); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if stat.Object.Key != "archive/" || stat.Object.Size != 0 {
		t.Fatalf("folder marker: %+v", stat.Object)
	}

	// Copy a single file.
	body := []byte(`{"src":{"bucket":"test","key":"docs/readme.md"},"dst":{"bucket":"test","key":"archive/readme-copy.md"}}`)
	resp = do(t, keyReq(t, http.MethodPost, ts.URL+"/api/v1/ops/copy", bytes.NewReader(body)))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("copy file: want 200, got %d", resp.StatusCode)
	}
	resp = do(t, keyReq(t, http.MethodGet, ts.URL+"/api/v1/relay/test/archive/readme-copy.md", nil))
	relayed, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(relayed) != "readme" {
		t.Fatalf("copied content: status %d body %q", resp.StatusCode, relayed)
	}

	// Rename = move to a new key in the same bucket.
	body = []byte(`{"src":{"bucket":"test","key":"docs/readme.md"},"dst":{"bucket":"test","key":"docs/readme-renamed.md"}}`)
	resp = do(t, keyReq(t, http.MethodPost, ts.URL+"/api/v1/ops/move", bytes.NewReader(body)))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rename: want 200, got %d", resp.StatusCode)
	}
	resp = do(t, keyReq(t, http.MethodGet, ts.URL+"/api/v1/meta/test/docs/readme.md", nil))
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("old key after rename: want 404, got %d", resp.StatusCode)
	}

	// Moving a folder relocates every object under it.
	body = []byte(`{"src":{"bucket":"test","key":"docs/"},"dst":{"bucket":"test","key":"archive/docs/"}}`)
	resp = do(t, keyReq(t, http.MethodPost, ts.URL+"/api/v1/ops/move", bytes.NewReader(body)))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("move folder: want 200, got %d", resp.StatusCode)
	}
	resp = do(t, keyReq(t, http.MethodGet, ts.URL+"/api/v1/buckets/test/files?folder=1&prefix=archive/", nil))
	var list struct {
		Items []provider.ObjectInfo `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(list.Items) != 2 || list.Items[0].Key != "archive/docs/" || list.Items[1].Key != "archive/readme-copy.md" {
		t.Fatalf("after folder move: %+v", list.Items)
	}
	resp = do(t, keyReq(t, http.MethodGet, ts.URL+"/api/v1/meta/test/docs/guide/start.md", nil))
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("old folder content after move: want 404, got %d", resp.StatusCode)
	}

	// Copying to an existing destination conflicts.
	body = []byte(`{"src":{"bucket":"test","key":"archive/readme-copy.md"},"dst":{"bucket":"test","key":"archive/docs/guide/start.md"}}`)
	resp = do(t, keyReq(t, http.MethodPost, ts.URL+"/api/v1/ops/copy", bytes.NewReader(body)))
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("copy onto existing: want 409, got %d", resp.StatusCode)
	}

	// Moving a folder into itself is rejected up front.
	body = []byte(`{"src":{"bucket":"test","key":"archive/docs/"},"dst":{"bucket":"test","key":"archive/docs/inner/"}}`)
	resp = do(t, keyReq(t, http.MethodPost, ts.URL+"/api/v1/ops/move", bytes.NewReader(body)))
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("move into self: want 400, got %d", resp.StatusCode)
	}
}

// TestRouteAuthMatrix locks the routing-level auth contract: admin
// endpoints accept only admin/session tokens, file endpoints accept
// only app keys, and path-bucket permissions are enforced per route.
func TestRouteAuthMatrix(t *testing.T) {
	ts, srv := newTestServer(t)

	// Scoped key with read-only access to bucket "test".
	readKey := &appkey.Key{
		ID:         appkey.NewID(),
		Name:       "read-only",
		SecretHash: appkey.HashSecret("sk_read_only_test"),
		Enabled:    true,
		Buckets:    []appkey.BucketPerm{{Bucket: "test", Perms: []string{appkey.PermRead}}},
		CreatedAt:  time.Now(),
		UpdatedAt:  time.Now(),
	}
	if err := srv.keys.Create(readKey); err != nil {
		t.Fatal(err)
	}

	// Login to obtain a session token.
	body, _ := json.Marshal(map[string]string{"username": testUser, "password": testPass})
	resp := do(t, adminReq(t, http.MethodPost, ts.URL+"/api/v1/admin/login", bytes.NewReader(body)))
	var loginOut struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&loginOut); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	session := loginOut.Token

	// get issues a request with the given bearer credential.
	get := func(method, path, cred string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest(method, ts.URL+path, nil)
		if cred != "" {
			req.Header.Set("Authorization", "Bearer "+cred)
		}
		return do(t, req)
	}

	cases := []struct {
		name               string
		method, path, cred string
		want               int
	}{
		{"admin api + app key -> 401", http.MethodGet, "/api/v1/buckets", testAppKey, http.StatusUnauthorized},
		{"admin api + session -> 200", http.MethodGet, "/api/v1/buckets", session, http.StatusOK},
		{"file api + session -> 401", http.MethodGet, "/api/v1/buckets/test/files?folder=1", session, http.StatusUnauthorized},
		{"file api + admin token -> 401", http.MethodGet, "/api/v1/buckets/test/files?folder=1", testAdmin, http.StatusUnauthorized},
		{"file api + app key -> 200", http.MethodGet, "/api/v1/buckets/test/files?folder=1", testAppKey, http.StatusOK},
		{"file api + no cred -> 401", http.MethodGet, "/api/v1/buckets/test/files?folder=1", "", http.StatusUnauthorized},
		{"my buckets + scoped read key -> 200", http.MethodGet, "/api/v1/my/buckets", "sk_read_only_test", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := get(tc.method, tc.path, tc.cred)
			resp.Body.Close()
			if resp.StatusCode != tc.want {
				t.Fatalf("got %d, want %d", resp.StatusCode, tc.want)
			}
		})
	}

	// Path-bucket permission from the route table: a read-only key can
	// list but cannot upload (write) or delete.
	if resp := get(http.MethodPut, "/api/v1/files/test/denied.txt", "sk_read_only_test"); resp.StatusCode != http.StatusForbidden {
		resp.Body.Close()
		t.Fatalf("read-only upload: got %d, want 403", resp.StatusCode)
	} else {
		resp.Body.Close()
	}
	if resp := get(http.MethodDelete, "/api/v1/files/test/denied.txt", "sk_read_only_test"); resp.StatusCode != http.StatusForbidden {
		resp.Body.Close()
		t.Fatalf("read-only delete: got %d, want 403", resp.StatusCode)
	} else {
		resp.Body.Close()
	}
	// The admin console's built-in key passes every route-level check.
	if resp := get(http.MethodPut, "/api/v1/files/test/ok.txt", testAppKey); resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		t.Fatalf("admin key upload: got %d, want 200", resp.StatusCode)
	} else {
		resp.Body.Close()
	}
}
