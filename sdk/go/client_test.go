package fileservice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// roundTripFunc 让测试在内存中模拟网关，无需真实端口。
type roundTripFunc func(req *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type mockGateway struct {
	objStore map[string][]byte
	session  map[string]any
	calls    []string
}

func newMock() *mockGateway {
	return &mockGateway{
		objStore: map[string][]byte{},
		session:  map[string]any{},
	}
}

func (m *mockGateway) jsonResp(status int, v any) *http.Response {
	b, _ := json.Marshal(v)
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewReader(b)),
	}
}

func (m *mockGateway) handler() roundTripFunc {
	return func(req *http.Request) (*http.Response, error) {
		m.calls = append(m.calls, req.Method+" "+req.URL.EscapedPath())
		p := req.URL.Path
		switch {
		case req.Method == http.MethodPost && p == "/api/v1/admin/login":
			var body map[string]string
			json.NewDecoder(req.Body).Decode(&body)
			if body["username"] != "admin" || body["password"] != "pw" {
				return m.jsonResp(401, map[string]any{"error": "bad credentials"}), nil
			}
			return m.jsonResp(200, map[string]any{"token": "T123", "app_key": "sk_test", "expires_at": "2030-01-01T00:00:00Z"}), nil

		case req.Method == http.MethodGet && p == "/api/v1/buckets":
			return m.jsonResp(200, map[string]any{"buckets": []map[string]any{{"name": "demo", "provider": "demo"}}}), nil

		case req.Method == http.MethodGet && p == "/api/v1/my/buckets":
			return m.jsonResp(200, map[string]any{"buckets": []map[string]any{
				{"name": "demo", "provider": "demo", "private": true, "perms": []string{"read", "write"}},
			}}), nil

		case req.Method == http.MethodGet && strings.HasPrefix(p, "/api/v1/providers/") && strings.HasSuffix(p, "/buckets"):
			return m.jsonResp(200, map[string]any{"buckets": []map[string]any{{"name": "agent-resume", "region": "z0"}}}), nil

		case req.Method == http.MethodGet && strings.HasPrefix(p, "/api/v1/buckets/demo/files"):
			return m.jsonResp(200, map[string]any{"items": []map[string]any{{"key": "sdk-test/a.txt", "size": 123}}, "marker": ""}), nil

		case req.Method == http.MethodPut && strings.HasPrefix(p, "/api/v1/files/demo/"):
			key, _ := url.PathUnescape(strings.TrimPrefix(p, "/api/v1/files/demo/"))
			data, _ := io.ReadAll(req.Body)
			m.objStore[key] = data
			return m.jsonResp(200, map[string]any{"object": map[string]any{"key": key, "size": len(data)}}), nil

		case req.Method == http.MethodGet && strings.HasPrefix(p, "/api/v1/url/demo/"):
			key := strings.TrimPrefix(p, "/api/v1/url/demo/")
			return m.jsonResp(200, map[string]any{
				"url":        "http://gw/api/v1/files/demo/" + key + "?exp=1&sig=x",
				"resource":   "/api/v1/files/demo/" + key,
				"expires_at": "2030-01-01T00:00:00Z",
			}), nil

		case req.Method == http.MethodGet && strings.HasPrefix(p, "/api/v1/files/demo/"):
			key, _ := url.PathUnescape(strings.TrimPrefix(p, "/api/v1/files/demo/"))
			key = strings.SplitN(key, "?", 2)[0]
			return &http.Response{
				StatusCode: 200,
				Body:       io.NopCloser(bytes.NewReader(m.objStore[key])),
			}, nil

		case req.Method == http.MethodPost && p == "/api/v1/upload/sessions":
			var body map[string]any
			json.NewDecoder(req.Body).Decode(&body)
			total := int64(body["total_size"].(float64))
			chunk := int64(body["chunk_size"].(float64))
			n := int((total + chunk - 1) / chunk)
			uploaded := []map[string]any{}
			if body["session_id"] == "RESUME" {
				uploaded = append(uploaded, map[string]any{"index": 0, "size": chunk, "etag": "e0"})
			}
			sess := map[string]any{
				"id": "S1", "bucket": body["bucket"], "key": body["key"],
				"total_size": total, "chunk_size": chunk, "total_chunks": n,
				"uploaded": uploaded,
			}
			m.session = sess
			return m.jsonResp(201, sess), nil

		case req.Method == http.MethodPut && strings.HasPrefix(p, "/api/v1/upload/sessions/S1/chunks/"):
			idx := strings.TrimPrefix(p, "/api/v1/upload/sessions/S1/chunks/")
			uploaded, _ := m.session["uploaded"].([]map[string]any)
			uploaded = append(uploaded, map[string]any{"index": idx, "size": 1, "etag": "e" + idx})
			m.session["uploaded"] = uploaded
			return &http.Response{StatusCode: 204, Body: http.NoBody}, nil

		case req.Method == http.MethodPost && p == "/api/v1/upload/sessions/S1/complete":
			return m.jsonResp(200, map[string]any{"object": map[string]any{"key": "sdk-test/big.bin", "size": 100}}), nil

		case req.Method == http.MethodPost && p == "/api/v1/upload-tokens":
			return m.jsonResp(200, map[string]any{"provider": "qiniu", "token": "UPTOKEN", "expires_at": "2030-01-01T00:00:00Z"}), nil

		case req.Method == http.MethodPost && (p == "/api/v1/ops/copy" || p == "/api/v1/ops/move"):
			var body map[string]any
			json.NewDecoder(req.Body).Decode(&body)
			if body["src"] == nil || body["dst"] == nil {
				return m.jsonResp(400, map[string]any{"error": "src and dst required"}), nil
			}
			return m.jsonResp(200, map[string]any{"copied": 1}), nil

		case req.Method == http.MethodPut && strings.HasPrefix(p, "/api/v1/folders/demo/"):
			key := strings.TrimPrefix(p, "/api/v1/folders/demo/")
			if !strings.HasSuffix(key, "/") {
				return m.jsonResp(400, map[string]any{"error": "folder key must end with '/'"}), nil
			}
			return m.jsonResp(200, map[string]any{"object": map[string]any{"key": key, "size": 0}}), nil

		case req.Method == http.MethodDelete && strings.HasPrefix(p, "/api/v1/files/demo/"):
			return &http.Response{StatusCode: 204, Body: http.NoBody}, nil

		case req.Method == http.MethodGet && strings.HasPrefix(p, "/api/v1/meta/demo/missing.txt"):
			return m.jsonResp(404, map[string]any{"error": "object not found"}), nil
		}
		return m.jsonResp(404, map[string]any{"error": "no mock route for " + req.Method + " " + p}), nil
	}
}

func newTestClient(m *mockGateway) *Client {
	c := New("http://127.0.0.1:8080")
	c.SetToken("admin123456")
	c.HTTP = &http.Client{Transport: m.handler()}
	return c
}

func TestEscapePath(t *testing.T) {
	got := escapePath("demo", "demo", "中文 目录/a b.txt")
	want := "demo/demo/%E4%B8%AD%E6%96%87%20%E7%9B%AE%E5%BD%95/a%20b.txt"
	if got != want {
		t.Fatalf("escapePath = %q, want %q", got, want)
	}
}

func TestLoginAndList(t *testing.T) {
	m := newMock()
	c := newTestClient(m)
	ctx := context.Background()

	lr, err := c.Login(ctx, "admin", "pw")
	if err != nil {
		t.Fatal(err)
	}
	if lr.Token != "T123" || lr.AppKey != "sk_test" || c.Token != "sk_test" || c.AdminToken != "T123" {
		t.Fatalf("login token=%q app_key=%q (client token %q admin %q)", lr.Token, lr.AppKey, c.Token, c.AdminToken)
	}
	buckets, err := c.ListBuckets(ctx)
	if err != nil || len(buckets) != 1 || buckets[0].Name != "demo" {
		t.Fatalf("ListBuckets = %+v, %v", buckets, err)
	}
	pb, err := c.ListProviderBuckets(ctx, "qiniu")
	if err != nil || len(pb) != 1 || pb[0].Name != "agent-resume" {
		t.Fatalf("ListProviderBuckets = %+v, %v", pb, err)
	}
}

func TestListFilesAndCreateFolder(t *testing.T) {
	m := newMock()
	c := newTestClient(m)
	ctx := context.Background()

	res, err := c.ListFiles(ctx, "demo", ListFilesOptions{Prefix: "sdk-test/", Folder: true})
	if err != nil || len(res.Items) != 1 || res.Items[0].Key != "sdk-test/a.txt" {
		t.Fatalf("ListFiles = %+v, %v", res, err)
	}
	obj, err := c.CreateFolder(ctx, "demo", "newdir")
	if err != nil || obj.Key != "newdir/" {
		t.Fatalf("CreateFolder = %+v, %v", obj, err)
	}
}

func TestUploadDirectWithChineseKey(t *testing.T) {
	m := newMock()
	c := newTestClient(m)
	tmp := filepath.Join(t.TempDir(), "a.txt")
	os.WriteFile(tmp, []byte("data"), 0o644)

	obj, err := c.UploadDirect(ctx(), "demo", "中文 目录/a b.txt", tmp, UploadOptions{
		MimeType: "text/plain",
		Metadata: map[string]string{"k": "v"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if obj.Key != "中文 目录/a b.txt" {
		t.Fatalf("key = %q", obj.Key)
	}
	if got := m.objStore["中文 目录/a b.txt"]; !bytes.Equal(got, []byte("data")) {
		t.Fatalf("stored body = %q", got)
	}
	found := false
	for _, c := range m.calls {
		if strings.Contains(c, "%E4%B8%AD%E6%96%87%20%E7%9B%AE%E5%BD%95/a%20b.txt") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expect per-segment escaped URL, calls: %v", m.calls)
	}
}

func TestMintURLAndDownload(t *testing.T) {
	m := newMock()
	m.objStore["a.txt"] = []byte("hello")
	c := newTestClient(m)

	u, err := c.MintURL(ctx(), "demo", "a.txt", MintURLOptions{Download: true})
	if err != nil {
		t.Fatal(err)
	}
	if u.URL == "" || u.Resource == "" {
		t.Fatalf("MintURL = %+v", u)
	}
	dest := filepath.Join(t.TempDir(), "dl.txt")
	if err := c.Download(ctx(), "demo", "a.txt", dest); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(dest)
	if string(data) != "hello" {
		t.Fatalf("downloaded = %q", data)
	}
}

func TestChunkedUploadResume(t *testing.T) {
	m := newMock()
	c := newTestClient(m)
	tmp := filepath.Join(t.TempDir(), "big.bin")
	os.WriteFile(tmp, bytes.Repeat([]byte("x"), 8<<20+10), 0o644) // 两片

	progress := []int{}
	obj, err := c.Upload(ctx(), "demo", "sdk-test/big.bin", tmp, ChunkedUploadOptions{
		SessionID: "RESUME",
		OnProgress: func(done, total int) {
			progress = append(progress, done)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if obj.Key != "sdk-test/big.bin" {
		t.Fatalf("key = %q", obj.Key)
	}
	// 首片已传（RESUME），续传应只发第 1 片
	chunkCalls := 0
	for _, c := range m.calls {
		if strings.Contains(c, "/chunks/") {
			chunkCalls++
		}
	}
	if chunkCalls != 1 {
		t.Fatalf("expected 1 chunk call after resume, got %d (%v)", chunkCalls, m.calls)
	}
	if len(progress) != 1 || progress[0] != 2 {
		t.Fatalf("progress = %v", progress)
	}
}

func TestUploadTokenAndOps(t *testing.T) {
	m := newMock()
	c := newTestClient(m)

	tok, err := c.UploadToken(ctx(), "agent-resume", "tmp/x.png", UploadTokenOptions{StorageType: "infrequent"})
	if err != nil || tok.Token != "UPTOKEN" || tok.Provider != "qiniu" {
		t.Fatalf("UploadToken = %+v, %v", tok, err)
	}
	if err := c.Copy(ctx(), Ref{Bucket: "demo", Key: "a.txt"}, Ref{Bucket: "demo", Key: "b.txt"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Move(ctx(), Ref{Bucket: "demo", Key: "a.txt"}, Ref{Bucket: "demo", Key: "b.txt"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete(ctx(), "demo", "sdk-test/"); err != nil {
		t.Fatal(err)
	}
}

func TestAPIError(t *testing.T) {
	m := newMock()
	c := newTestClient(m)
	_, err := c.Stat(ctx(), "demo", "missing.txt")
	var ae *APIError
	if !errors.As(err, &ae) {
		t.Fatalf("want *APIError, got %T: %v", err, err)
	}
	if ae.Status != 404 || ae.Message != "object not found" {
		t.Fatalf("APIError = %+v", ae)
	}
}

func TestParseRef(t *testing.T) {
	r, err := ParseRef("demo/a/b.txt")
	if err != nil || r.Bucket != "demo" || r.Key != "a/b.txt" {
		t.Fatalf("ParseRef = %+v, %v", r, err)
	}
	if _, err := ParseRef("bad"); err == nil {
		t.Fatal("want error for short ref")
	}
}

func ctx() context.Context { return context.Background() }

func TestListMyBuckets(t *testing.T) {
	m := newMock()
	c := newTestClient(m)
	ctx := context.Background()

	buckets, err := c.ListMyBuckets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(buckets) != 1 || buckets[0].Name != "demo" || len(buckets[0].Perms) != 2 {
		t.Fatalf("ListMyBuckets = %+v, %v", buckets, err)
	}
}
