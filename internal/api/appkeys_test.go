package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fileservice/internal/appkey"
	"fileservice/internal/provider"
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

// createTestKey creates an app key bound to demo/test with the given
// perms through the admin API and returns its plaintext secret.
func createTestKey(t *testing.T, ts *httptest.Server, name string, perms []string) string {
	t.Helper()
	payload := map[string]any{
		"name": name,
		"buckets": []map[string]any{
			{"bucket": "demo/test", "perms": perms},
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
	return out.Secret
}

func TestAppKeyScopedAccess(t *testing.T) {
	ts, _ := newTestServer(t)
	secret := createTestKey(t, ts, "integration", []string{appkey.PermRead, appkey.PermWrite})

	// 1. Unauthenticated requests are rejected.
	resp := do(t, bearerReq(t, http.MethodGet, ts.URL+"/api/v1/buckets/demo/test/files", nil, ""))
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no auth status = %d, want 401", resp.StatusCode)
	}

	// 2. Read + write key can list and upload.
	uploadBody := strings.NewReader("hello appkey")
	resp = do(t, bearerReq(t, http.MethodPut, ts.URL+"/api/v1/files/demo/test/hello.txt", uploadBody, secret))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("upload status = %d, want 200", resp.StatusCode)
	}

	resp = do(t, bearerReq(t, http.MethodGet, ts.URL+"/api/v1/buckets/demo/test/files?prefix=hello", nil, secret))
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
	resp = do(t, bearerReq(t, http.MethodDelete, ts.URL+"/api/v1/files/demo/test/hello.txt", nil, secret))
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

	// 5. Admin token still has full access.
	resp = do(t, adminReq(t, http.MethodDelete, ts.URL+"/api/v1/files/demo/test/hello.txt", nil))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin delete status = %d, want 200", resp.StatusCode)
	}
}

func TestAppKeyDeletePermAndDisable(t *testing.T) {
	ts, srv := newTestServer(t)
	secret := createTestKey(t, ts, "deleter", []string{appkey.PermRead, appkey.PermDelete})

	// Upload with admin, then delete with the key.
	resp := do(t, adminReq(t, http.MethodPut, ts.URL+"/api/v1/files/demo/test/bye.txt", strings.NewReader("x")))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("upload status = %d", resp.StatusCode)
	}
	resp = do(t, bearerReq(t, http.MethodDelete, ts.URL+"/api/v1/files/demo/test/bye.txt", nil, secret))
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
			{"bucket": "demo/test", "perms": []string{"read", "delete"}},
		},
	}
	body, _ := json.Marshal(payload)
	resp = do(t, adminReq(t, http.MethodPut, ts.URL+"/api/v1/admin/keys/"+id, strings.NewReader(string(body))))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("disable status = %d", resp.StatusCode)
	}
	resp = do(t, bearerReq(t, http.MethodGet, ts.URL+"/api/v1/buckets/demo/test/files", nil, secret))
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("disabled key status = %d, want 401", resp.StatusCode)
	}
}
