// Package auth implements gateway-level URL signing. Every download URL
// issued by the gateway carries an HMAC-SHA256 signature over the resource
// path, an expiry timestamp and (optionally) the client IP, so links cannot
// be forged, replayed after expiry, or hotlinked on other sites.
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// ExpQueryName is the query parameter carrying the unix expiry.
	ExpQueryName = "exp"
	// SigQueryName is the query parameter carrying the hex signature.
	SigQueryName = "sig"
)

var (
	// ErrExpired is returned when the signature's expiry has passed.
	ErrExpired = errors.New("signature expired")
	// ErrInvalidSignature is returned on any signature mismatch.
	ErrInvalidSignature = errors.New("invalid signature")
)

// Signer issues and verifies HMAC-SHA256 signatures for resource paths.
type Signer struct {
	secret []byte
}

// NewSigner returns a Signer bound to secret. Secret should be random and
// kept out of version control.
func NewSigner(secret string) *Signer {
	return &Signer{secret: []byte(secret)}
}

// Sign returns the query parameters that authenticate resource until exp.
// clientIP may be empty to allow the URL to be used from any IP.
func (s *Signer) Sign(resource string, exp time.Time, clientIP string) map[string]string {
	payload := s.payload(resource, exp.Unix(), clientIP)
	return map[string]string{
		ExpQueryName: strconv.FormatInt(exp.Unix(), 10),
		SigQueryName: hex.EncodeToString(s.mac(payload)),
	}
}

// Verify checks that sig authenticates resource for expiry exp and the
// given client IP. clientIP must match the value used at signing time.
func (s *Signer) Verify(resource string, exp int64, sig, clientIP string) error {
	if len(sig) == 0 {
		return ErrInvalidSignature
	}
	if exp <= time.Now().Unix() {
		return ErrExpired
	}
	payload := s.payload(resource, exp, clientIP)
	want := s.mac(payload)
	got, err := hex.DecodeString(sig)
	if err != nil || len(got) != len(want) {
		return ErrInvalidSignature
	}
	if !hmac.Equal(want, got) {
		return ErrInvalidSignature
	}
	return nil
}

// VerifyRequest validates the exp/sig query parameters carried by r
// against r.URL.Path and the client IP. ttl caps how far in the future
// an accepted expiry may be; bindIP requires the client IP to be part of
// the signature.
func (s *Signer) VerifyRequest(r *http.Request, ttl time.Duration, bindIP bool) error {
	q := r.URL.Query()
	exp, err := strconv.ParseInt(q.Get(ExpQueryName), 10, 64)
	if err != nil {
		return fmt.Errorf("missing or invalid %s", ExpQueryName)
	}
	if err := s.Verify(r.URL.Path, exp, q.Get(SigQueryName), ClientIP(r, bindIP)); err != nil {
		return err
	}
	if ttl > 0 && exp > time.Now().Add(ttl).Unix() {
		return errors.New("expiry too far in the future")
	}
	return nil
}

// Middleware returns an http middleware that requires a valid signature on
// the request path. ttl caps how far in the future an accepted expiry may
// be; bindIP requires the client IP to be part of the signature.
func (s *Signer) Middleware(ttl time.Duration, bindIP bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := s.VerifyRequest(r, ttl, bindIP); err != nil {
				writeUnauthorized(w, err.Error())
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// ClientIP extracts the client IP. bindIP false always returns "".
func ClientIP(r *http.Request, bindIP bool) string {
	if !bindIP {
		return ""
	}
	// Use the leftmost value of X-Forwarded-For when behind a reverse
	// proxy; otherwise fall back to the remote address host.
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if i := strings.IndexByte(xff, ','); i >= 0 {
			return strings.TrimSpace(xff[:i])
		}
		return strings.TrimSpace(xff)
	}
	host, _, err := netSplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func netSplitHostPort(addr string) (string, string, error) {
	i := strings.LastIndexByte(addr, ':')
	if i < 0 {
		return addr, "", fmt.Errorf("missing port")
	}
	return addr[:i], addr[i+1:], nil
}

// payload canonicalizes the signed data: resource path, expiry, client IP.
func (s *Signer) payload(resource string, exp int64, clientIP string) []byte {
	return []byte(fmt.Sprintf("%s\n%d\n%s", resource, exp, clientIP))
}

func (s *Signer) mac(payload []byte) []byte {
	m := hmac.New(sha256.New, s.secret)
	m.Write(payload)
	return m.Sum(nil)
}

func writeUnauthorized(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusForbidden)
	fmt.Fprintf(w, `{"error":%q}`, msg)
}

// AdminAppKey derives the admin console's built-in app key secret from
// the gateway secret. The admin UI uses this key for file APIs, so file
// endpoints are authenticated exclusively by app keys — the login
// username/password token never touches them. The key is stable for the
// life of the gateway secret.
func AdminAppKey(appSecret string) string {
	mac := hmac.New(sha256.New, []byte(appSecret))
	mac.Write([]byte("guicang-oms-admin-console-key"))
	return "sk_" + hex.EncodeToString(mac.Sum(nil))
}
