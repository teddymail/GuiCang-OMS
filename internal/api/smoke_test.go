package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fileservice/internal/config"
	"fileservice/internal/provider"
	"fileservice/internal/provider/memory"
	"fileservice/internal/upload"
)

func serve(srv *Server, method, path, body, token string) *httptest.ResponseRecorder {
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
	}
	req.Host = "127.0.0.1:8080"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

func jsonBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("invalid JSON (%d): %s", rec.Code, rec.Body.String())
	}
	return m
}

func TestRecovererWrites500OnPanic(t *testing.T) {
	h := recoverer(slog.New(slog.DiscardHandler), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := jsonBody(t, rec)["error"]; got != "internal server error" {
		t.Fatalf("error = %v", got)
	}
}

func TestRecovererKeepsPartialResponse(t *testing.T) {
	h := recoverer(slog.New(slog.DiscardHandler), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("partial"))
		panic("boom")
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Body.String() != "partial" {
		t.Fatalf("body = %q, want partial", rec.Body.String())
	}
}

func TestDecodeJSONRejectsOversizedBody(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(strings.Repeat("x", maxJSONBody+1)))
	var v any
	if err := decodeJSON(rec, req, &v); err == nil {
		t.Fatal("want error for oversized body")
	}
}

func TestHandlerFlowMemoryProvider(t *testing.T) {
	t.Helper()
	cfg := config.Defaults()
	cfg.Auth.AppSecret = "smoke-secret"
	cfg.Auth.AdminUsername = "admin"
	cfg.Auth.AdminPassword = "admin123456"
	cfg.Auth.AdminToken = "admin-token"
	reg := provider.NewRegistry()
	mem := memory.New()
	if err := reg.Register(provider.BucketRoute{
		ProviderName: "demo",
		Name:         "test",
		Provider:     mem,
		Domain:       "http://127.0.0.1:8080",
		Private:      true,
	}); err != nil {
		t.Fatal(err)
	}
	store, err := upload.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := New(&cfg, reg, store, slog.New(slog.DiscardHandler), nil, nil)

	// health
	if rec := serve(srv, http.MethodGet, "/healthz", "", ""); rec.Code != http.StatusOK {
		t.Fatalf("healthz = %d", rec.Code)
	}
	// wrong password
	if rec := serve(srv, http.MethodPost, "/api/v1/admin/login", `{"username":"admin","password":"bad"}`, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad login = %d", rec.Code)
	}
	// login
	rec := serve(srv, http.MethodPost, "/api/v1/admin/login", `{"username":"admin","password":"admin123456"}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("login = %d: %s", rec.Code, rec.Body.String())
	}
	m := jsonBody(t, rec)
	appKey := m["app_key"].(string)

	// direct upload (file APIs use the login-issued app_key, not the session token)
	rec = serve(srv, http.MethodPut, "/api/v1/files/test/hello.txt", "hello world", appKey)
	if rec.Code != http.StatusOK {
		t.Fatalf("put = %d: %s", rec.Code, rec.Body.String())
	}
	if obj := jsonBody(t, rec)["object"].(map[string]any); obj["size"].(float64) != 11 {
		t.Fatalf("size = %v", obj["size"])
	}
	// stat
	rec = serve(srv, http.MethodGet, "/api/v1/meta/test/hello.txt", "", appKey)
	if rec.Code != http.StatusOK || jsonBody(t, rec)["object"] == nil {
		t.Fatalf("stat = %d", rec.Code)
	}
	// list (folder view)
	rec = serve(srv, http.MethodGet, "/api/v1/buckets/test/files?folder=1", "", appKey)
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d", rec.Code)
	}
	if items := jsonBody(t, rec)["items"].([]any); len(items) != 1 {
		t.Fatalf("items = %d", len(items))
	}
	// mint signed url then download through relay (host matches gateway)
	rec = serve(srv, http.MethodGet, "/api/v1/url/test/hello.txt?download=1", "", appKey)
	if rec.Code != http.StatusOK {
		t.Fatalf("mint = %d", rec.Code)
	}
	u := jsonBody(t, rec)["url"].(string)
	rec = serve(srv, http.MethodGet, u, "", "")
	if rec.Code != http.StatusOK || rec.Body.String() != "hello world" {
		t.Fatalf("download = %d: %q", rec.Code, rec.Body.String())
	}
	// delete
	rec = serve(srv, http.MethodDelete, "/api/v1/files/test/hello.txt", "", appKey)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete = %d", rec.Code)
	}
}
