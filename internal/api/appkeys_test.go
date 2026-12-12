package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"fileservice/internal/appkey"
	"fileservice/internal/provider"
	"fileservice/internal/provider/memory"
)

// bearerReq builds a request authenticated with the given token.
func bearerReq(t *testing.T, method, url string, body io.Reader, token string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

// createTestKey creates an app key bound to test with the given
// perms through the admin API and returns its plaintext secret.
func createTestKey(t *testing.T, ts *httptest.Server, name string, perms []string) string {
	t.Helper()
	_, secret := createTestKeyDetails(t, ts, name, perms)
	return secret
}

func createTestKeyDetails(t *testing.T, ts *httptest.Server, name string, perms []string) (keyView, string) {
	t.Helper()
	return createTestKeyForBucketDetails(t, ts, name, "test", perms)
}

func createTestKeyForBucketDetails(t *testing.T, ts *httptest.Server, name, bucket string, perms []string) (keyView, string) {
	t.Helper()
	payload := map[string]any{
		"name": name,
		"buckets": []map[string]any{
			{"bucket": bucket, "perms": perms},
		},
	}
	body, _ := json.Marshal(payload)
	resp := do(t, adminReq(t, http.MethodPost, ts.URL+"/api/v1/admin/keys", strings.NewReader(string(body))))
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create key status = %d", resp.StatusCode)
	}
	var out struct {
		Key    keyView `json:"key"`
		Secret string  `json:"secret"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Key.ID == "" || out.Secret == "" || !strings.HasPrefix(out.Secret, "sk_") {
		t.Fatalf("unexpected key response: %+v", out)
	}
	return out.Key, out.Secret
}

func TestNewAppKeyIsImmediatelyUsableAndRevealable(t *testing.T) {
	ts, srv := newTestServer(t)
	created, secret := createTestKeyDetails(t, ts, "instant", []string{appkey.PermRead, appkey.PermWrite})
	if !created.SecretAvailable {
		t.Fatal("new key should report a recoverable secret")
	}

	// The very next request after creation must authenticate and upload.
	resp := do(t, bearerReq(t, http.MethodPut, ts.URL+"/api/v1/files/test/instant.txt", strings.NewReader("ready"), secret))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("upload immediately after create status = %d, want 200", resp.StatusCode)
	}

	resp = do(t, bearerReq(t, http.MethodGet, ts.URL+"/api/v1/buckets/test/files?prefix=instant", nil, secret))
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list immediately after create status = %d, want 200", resp.StatusCode)
	}
	var listed struct {
		Items []provider.ObjectInfo `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Items) != 1 || listed.Items[0].Key != "instant.txt" {
		t.Fatalf("unexpected listed objects: %+v", listed.Items)
	}

	// Admins can reveal the exact token later; app keys cannot.
	revealURL := ts.URL + "/api/v1/admin/keys/" + url.PathEscape(created.ID) + "/secret"
	resp = do(t, adminReq(t, http.MethodGet, revealURL, nil))
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reveal status = %d, want 200", resp.StatusCode)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("reveal Cache-Control = %q, want no-store", got)
	}
	var revealed struct {
		Secret string `json:"secret"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&revealed); err != nil {
		t.Fatal(err)
	}
	if revealed.Secret != secret {
		t.Fatalf("revealed secret = %q, want created secret", revealed.Secret)
	}

	resp = do(t, bearerReq(t, http.MethodGet, revealURL, nil, secret))
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("app key reveal status = %d, want 401", resp.StatusCode)
	}

	// A pre-existing hash-only key remains usable but its plaintext
	// cannot be reconstructed.
	legacySecret := appkey.NewSecret()
	legacy := &appkey.Key{
		ID:         appkey.NewID(),
		Name:       "legacy",
		SecretHash: appkey.HashSecret(legacySecret),
		Enabled:    true,
		Buckets:    []appkey.BucketPerm{{Bucket: "test", Perms: []string{appkey.PermRead}}},
		CreatedAt:  created.CreatedAt.Add(-time.Hour),
		UpdatedAt:  created.CreatedAt.Add(-time.Hour),
	}
	if err := srv.keys.Create(legacy); err != nil {
		t.Fatal(err)
	}
	resp = do(t, adminReq(t, http.MethodGet, ts.URL+"/api/v1/admin/keys/"+url.PathEscape(legacy.ID)+"/secret", nil))
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("legacy reveal status = %d, want 409", resp.StatusCode)
	}
}

func TestLegacyProviderBucketPathsMapToCanonicalBucket(t *testing.T) {
	ts, srv := newTestServer(t)
	if err := srv.registry.Register(provider.BucketRoute{
		ProviderName: "qiniu",
		Name:         "agent-resume",
		Provider:     memory.New(),
		Domain:       "http://cdn.example.com",
		Private:      true,
	}); err != nil {
		t.Fatal(err)
	}
	_, secret := createTestKeyForBucketDetails(
		t,
		ts,
		"legacy-path",
		"agent-resume",
		[]string{appkey.PermRead, appkey.PermWrite},
	)

	// Old provider/bucket upload path now resolves to bucket agent-resume.
	resp := do(t, bearerReq(
		t,
		http.MethodPut,
		ts.URL+"/api/v1/files/qiniu/agent-resume/legacy/signed.txt",
		strings.NewReader("legacy-compatible"),
		secret,
	))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("legacy upload status = %d, want 200", resp.StatusCode)
	}

	// The matching old list path uses the same canonical bucket.
	resp = do(t, bearerReq(
		t,
		http.MethodGet,
		ts.URL+"/api/v1/buckets/qiniu/agent-resume/files?prefix=legacy/",
		nil,
		secret,
	))
	var list struct {
		Items []provider.ObjectInfo `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		resp.Body.Close()
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(list.Items) != 1 || list.Items[0].Key != "legacy/signed.txt" {
		t.Fatalf("legacy list status=%d items=%+v", resp.StatusCode, list.Items)
	}

	// Minting from an old URL preserves that URL shape in the signature,
	// so the issued link works exactly as returned.
	resp = do(t, bearerReq(
		t,
		http.MethodGet,
		ts.URL+"/api/v1/url/qiniu/agent-resume/legacy/signed.txt",
		nil,
		secret,
	))
	var minted struct {
		URL      string `json:"url"`
		Resource string `json:"resource"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&minted); err != nil {
		resp.Body.Close()
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mint status = %d, want 200", resp.StatusCode)
	}
	if minted.Resource != "/api/v1/files/qiniu/agent-resume/legacy/signed.txt" {
		t.Fatalf("signed resource = %q", minted.Resource)
	}
	signedURL, err := url.Parse(minted.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	signedResp, err := client.Get(signedURL.String())
	if err != nil {
		t.Fatal(err)
	}
	signedResp.Body.Close()
	if signedResp.StatusCode != http.StatusFound {
		t.Fatalf("signed legacy URL status = %d, want 302", signedResp.StatusCode)
	}

	// Direct access without a signed URL remains intentionally forbidden.
	directResp := do(t, bearerReq(
		t,
		http.MethodGet,
		ts.URL+"/api/v1/files/qiniu/agent-resume/legacy/signed.txt",
		nil,
		"",
	))
	directBody, err := io.ReadAll(directResp.Body)
	directResp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if directResp.StatusCode != http.StatusForbidden || !strings.Contains(string(directBody), "missing or invalid exp") {
		t.Fatalf("unsigned download status=%d body=%s", directResp.StatusCode, directBody)
	}

	// Permission failures must name the canonical bucket, not the
	// provider-prefixed pseudo bucket that caused the original 403.
	readOnly := createTestKey(t, ts, "read-only", []string{appkey.PermRead})
	resp = do(t, bearerReq(
		t,
		http.MethodPut,
		ts.URL+"/api/v1/files/demo/test/forbidden.txt",
		strings.NewReader("x"),
		readOnly,
	))
	deniedBody, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("read-only legacy upload status = %d, want 403", resp.StatusCode)
	}
	if !strings.Contains(string(deniedBody), "on test") || strings.Contains(string(deniedBody), "on demo") {
		t.Fatalf("permission error did not use canonical bucket: %s", deniedBody)
	}
}

func TestAppKeyScopedAccess(t *testing.T) {
	ts, _ := newTestServer(t)
	secret := createTestKey(t, ts, "integration", []string{appkey.PermRead, appkey.PermWrite})

	// 1. Unauthenticated requests are rejected.
	resp := do(t, bearerReq(t, http.MethodGet, ts.URL+"/api/v1/buckets/test/files", nil, ""))
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no auth status = %d, want 401", resp.StatusCode)
	}

	// 2. Read + write key can list and upload.
	uploadBody := strings.NewReader("hello appkey")
	resp = do(t, bearerReq(t, http.MethodPut, ts.URL+"/api/v1/files/test/hello.txt", uploadBody, secret))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("upload status = %d, want 200", resp.StatusCode)
	}

	resp = do(t, bearerReq(t, http.MethodGet, ts.URL+"/api/v1/buckets/test/files?prefix=hello", nil, secret))
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list status = %d, want 200", resp.StatusCode)
	}
	var list struct {
		Files []provider.ObjectInfo `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	if len(list.Files) != 1 || list.Files[0].Key != "hello.txt" {
		t.Fatalf("unexpected files: %+v", list.Files)
	}

	// 3. Key without delete permission cannot delete.
	resp = do(t, bearerReq(t, http.MethodDelete, ts.URL+"/api/v1/files/test/hello.txt", nil, secret))
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("delete status = %d, want 403", resp.StatusCode)
	}

	// 4. App key cannot reach admin-only endpoints.
	resp = do(t, bearerReq(t, http.MethodGet, ts.URL+"/api/v1/admin/keys", nil, secret))
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("admin keys with app key status = %d, want 401", resp.StatusCode)
	}

	// 5. The admin console's built-in app key still has full access (登录凭证已不用于文件接口).
	resp = do(t, keyReq(t, http.MethodDelete, ts.URL+"/api/v1/files/test/hello.txt", nil))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("built-in app key delete status = %d, want 200", resp.StatusCode)
	}
}

func TestAppKeyDeletePermAndDisable(t *testing.T) {
	ts, srv := newTestServer(t)
	secret := createTestKey(t, ts, "deleter", []string{appkey.PermRead, appkey.PermDelete})

	// Upload with admin, then delete with the key.
	resp := do(t, keyReq(t, http.MethodPut, ts.URL+"/api/v1/files/test/bye.txt", strings.NewReader("x")))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("upload status = %d", resp.StatusCode)
	}
	resp = do(t, bearerReq(t, http.MethodDelete, ts.URL+"/api/v1/files/test/bye.txt", nil, secret))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete with key status = %d, want 200", resp.StatusCode)
	}

	// Disabling the key revokes access immediately.
	var id string
	for _, k := range srv.keys.List() {
		if k.Name == "deleter" {
			id = k.ID
		}
	}
	if id == "" {
		t.Fatal("deleter key not found")
	}
	payload := map[string]any{
		"name":    "deleter",
		"enabled": false,
		"buckets": []map[string]any{
			{"bucket": "test", "perms": []string{"read", "delete"}},
		},
	}
	body, _ := json.Marshal(payload)
	resp = do(t, adminReq(t, http.MethodPut, ts.URL+"/api/v1/admin/keys/"+id, strings.NewReader(string(body))))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("disable status = %d", resp.StatusCode)
	}
	resp = do(t, bearerReq(t, http.MethodGet, ts.URL+"/api/v1/buckets/test/files", nil, secret))
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("disabled key status = %d, want 401", resp.StatusCode)
	}
}

func TestFileAPIsRejectAdminCredentials(t *testing.T) {
	// 文件接口只认接入密钥（sk_xxx）。后台登录的 session token 与
	// 静态 admin_token 都不能用于文件上传/管理。
	ts, srv := newTestServer(t)

	// 静态 admin_token 被拒绝。
	resp := do(t, adminReq(t, http.MethodPut, ts.URL+"/api/v1/files/test/blocked.txt", strings.NewReader("x")))
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("static admin token upload status = %d, want 401", resp.StatusCode)
	}

	// 登录返回的 session token 同样被拒绝。
	body, _ := json.Marshal(map[string]string{"username": testUser, "password": testPass})
	resp = do(t, adminReq(t, http.MethodPost, ts.URL+"/api/v1/admin/login", strings.NewReader(string(body))))
	var out struct {
		Token   string `json:"token"`
		AppKey  string `json:"app_key"`
		Expires string `json:"expires_at"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || out.Token == "" || out.AppKey == "" {
		t.Fatalf("login: status %d token=%q app_key=%q", resp.StatusCode, out.Token, out.AppKey)
	}
	if !strings.HasPrefix(out.AppKey, "sk_") {
		t.Fatalf("app_key = %q, want sk_ prefix", out.AppKey)
	}
	resp = do(t, bearerReq(t, http.MethodGet, ts.URL+"/api/v1/buckets/test/files", nil, out.Token))
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("session token list status = %d, want 401", resp.StatusCode)
	}

	// 登录下发的 app_key 走文件接口畅通。
	resp = do(t, bearerReq(t, http.MethodPut, ts.URL+"/api/v1/files/test/blocked.txt", strings.NewReader("x"), out.AppKey))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login app_key upload status = %d, want 200", resp.StatusCode)
	}

	// 登录接口本身不要求鉴权，签发的 session token 只能进管理接口。
	if srv == nil {
		t.Fatal("srv is nil")
	}
}

func TestAppKeyMyBuckets(t *testing.T) {
	ts, srv := newTestServer(t)
	if err := srv.registry.Register(provider.BucketRoute{
		ProviderName: "demo",
		Name:         "other",
		Provider:     memory.New(),
		Private:      true,
	}); err != nil {
		t.Fatal(err)
	}

	// 建一把只授权 test(read+write) 和 other(read) 的密钥。
	payload := map[string]any{
		"name": "mybuckets",
		"buckets": []map[string]any{
			{"bucket": "test", "perms": []string{"read", "write"}},
			{"bucket": "other", "perms": []string{"read"}},
		},
	}
	body, _ := json.Marshal(payload)
	resp := do(t, adminReq(t, http.MethodPost, ts.URL+"/api/v1/admin/keys", strings.NewReader(string(body))))
	var created struct {
		Secret string `json:"secret"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&created)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || created.Secret == "" {
		t.Fatalf("create key: status %d secret %q", resp.StatusCode, created.Secret)
	}

	// 接入密钥视角:只返回被授权的 bucket 及权限。
	resp = do(t, bearerReq(t, http.MethodGet, ts.URL+"/api/v1/my/buckets", nil, created.Secret))
	var list struct {
		Buckets []struct {
			Name  string   `json:"name"`
			Perms []string `json:"perms"`
		} `json:"buckets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(list.Buckets) != 2 {
		t.Fatalf("my/buckets: status %d buckets %+v", resp.StatusCode, list.Buckets)
	}
	got := map[string][]string{}
	for _, b := range list.Buckets {
		got[b.Name] = b.Perms
	}
	if len(got["test"]) != 2 || len(got["other"]) != 1 {
		t.Fatalf("unexpected perms: %+v", got)
	}

	// 内置管理密钥视角:返回全部 bucket,权限为全部。
	resp = do(t, keyReq(t, http.MethodGet, ts.URL+"/api/v1/my/buckets", nil))
	var all struct {
		Buckets []struct {
			Name  string   `json:"name"`
			Perms []string `json:"perms"`
		} `json:"buckets"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&all)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(all.Buckets) != 2 {
		t.Fatalf("admin my/buckets: status %d buckets %d", resp.StatusCode, len(all.Buckets))
	}
	for _, b := range all.Buckets {
		if len(b.Perms) != len(appkey.AllPerms) {
			t.Fatalf("bucket %s perms = %v, want all perms", b.Name, b.Perms)
		}
	}

	// 登录凭证 / admin_token 不能访问该接口。
	resp = do(t, adminReq(t, http.MethodGet, ts.URL+"/api/v1/my/buckets", nil))
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("admin token on my/buckets status = %d, want 401", resp.StatusCode)
	}
}
