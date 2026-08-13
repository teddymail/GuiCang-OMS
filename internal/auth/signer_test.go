package auth

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestSignVerifyRoundTrip(t *testing.T) {
	s := NewSigner("secret")
	exp := time.Now().Add(time.Hour)
	q := s.Sign("/api/v1/files/b/k", exp, "")

	if err := s.Verify("/api/v1/files/b/k", exp.Unix(), q[SigQueryName], ""); err != nil {
		t.Fatalf("verify: %v", err)
	}
	if err := s.Verify("/api/v1/files/b/other", exp.Unix(), q[SigQueryName], ""); err == nil {
		t.Fatal("signature must not validate for a different resource")
	}
}

func TestVerifyExpired(t *testing.T) {
	s := NewSigner("secret")
	exp := time.Now().Add(-time.Minute)
	q := s.Sign("/a", exp, "")
	if err := s.Verify("/a", exp.Unix(), q[SigQueryName], ""); err != ErrExpired {
		t.Fatalf("want ErrExpired, got %v", err)
	}
}

func TestVerifyBadSignature(t *testing.T) {
	s := NewSigner("secret")
	if err := s.Verify("/a", time.Now().Add(time.Hour).Unix(), "deadbeef", ""); err != ErrInvalidSignature {
		t.Fatalf("want ErrInvalidSignature, got %v", err)
	}
}

func TestVerifyBindsIP(t *testing.T) {
	s := NewSigner("secret")
	exp := time.Now().Add(time.Hour)
	q := s.Sign("/a", exp, "1.2.3.4")
	if err := s.Verify("/a", exp.Unix(), q[SigQueryName], "5.6.7.8"); err != ErrInvalidSignature {
		t.Fatalf("want ErrInvalidSignature for other IP, got %v", err)
	}
	if err := s.Verify("/a", exp.Unix(), q[SigQueryName], "1.2.3.4"); err != nil {
		t.Fatalf("verify same IP: %v", err)
	}
}

func TestVerifyRequest(t *testing.T) {
	s := NewSigner("secret")
	exp := time.Now().Add(5 * time.Minute)
	q := s.Sign("/api/v1/files/b/k", exp, "")
	values := url.Values{}
	for k, v := range q {
		values.Set(k, v)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/files/b/k?"+values.Encode(), nil)
	if err := s.VerifyRequest(req, time.Hour, false); err != nil {
		t.Fatalf("VerifyRequest: %v", err)
	}
}

func TestMiddlewareRejectsMissingSignature(t *testing.T) {
	s := NewSigner("secret")
	req := httptest.NewRequest(http.MethodGet, "/api/v1/files/b/k", nil)
	rec := httptest.NewRecorder()
	s.Middleware(time.Hour, false)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("handler must not run")
	})).ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("want 403, got %d", rec.Code)
	}
}
