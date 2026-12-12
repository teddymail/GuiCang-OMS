package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"fileservice/internal/appkey"
	"fileservice/internal/auth"
)

// maxJSONBody caps JSON request bodies (login, copy/move, sessions,
// upload tokens). Payloads beyond this are rejected early so a huge
// body cannot be buffered into memory.
const maxJSONBody = 1 << 20 // 1 MiB

// adminSessionResource is the fixed resource name used to sign admin
// console session tokens issued by POST /api/v1/admin/login.
const adminSessionResource = "admin/session"

func bearerToken(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	token, ok := strings.CutPrefix(auth, "Bearer ")
	if !ok {
		token = strings.TrimSpace(auth)
	}
	return token
}

// validAdmin reports whether the request carries a valid admin
// credential: either the static admin_token (API clients / scripts) or
// a signed session token issued by the login endpoint. Both are
// compared in constant time where possible.
func (s *Server) validAdmin(r *http.Request) bool {
	token := bearerToken(r)
	if token == "" {
		return false
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(s.cfg.Auth.AdminToken)) == 1 {
		return true
	}
	// Signed session token: "<exp>.<sig>" over adminSessionResource.
	expStr, sig, ok := strings.Cut(token, ".")
	if !ok {
		return false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil {
		return false
	}
	return s.signer.Verify(adminSessionResource, exp, sig, authClientIP(r, s.cfg.Auth.BindIP)) == nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// cors allows browser-based admin consoles and external tools to call
// the API. Access is still gated by the admin token / URL signature.
func cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, x-fs-meta-*")
		w.Header().Set("Access-Control-Max-Age", "600")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (r *statusRecorder) WriteHeader(code int) {
	if r.status != 0 {
		return
	}
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += n
	return n, err
}

func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// logging emits one structured log line per request.
func logging(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		if rec.status == 0 {
			rec.status = http.StatusOK
		}
		log.Info("http",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"bytes", rec.bytes,
			"duration", time.Since(start).Round(time.Microsecond).String(),
			"remote", r.RemoteAddr,
		)
	})
}

// headerGuard records whether the response has started so a recoverer
// can avoid writing an error body over an already-sent response. The
// first WriteHeader wins, matching net/http semantics.
type headerGuard struct {
	http.ResponseWriter
	wroteHeader bool
}

func (g *headerGuard) Unwrap() http.ResponseWriter { return g.ResponseWriter }

func (g *headerGuard) WriteHeader(code int) {
	if g.wroteHeader {
		return
	}
	g.wroteHeader = true
	g.ResponseWriter.WriteHeader(code)
}

func (g *headerGuard) Write(b []byte) (int, error) {
	if !g.wroteHeader {
		g.wroteHeader = true
	}
	return g.ResponseWriter.Write(b)
}

func (g *headerGuard) Flush() {
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// recoverer converts panics into 500 responses so one bad request
// cannot take the gateway down.
func recoverer(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		guard := &headerGuard{ResponseWriter: w}
		defer func() {
			if err := recover(); err != nil {
				log.Error("panic", "path", r.URL.Path, "err", err)
				if !guard.wroteHeader {
					writeError(w, http.StatusInternalServerError, "internal server error")
				}
			}
		}()
		next.ServeHTTP(guard, r)
	})
}

// principalKey is the context key for the authenticated principal.
type principalKey struct{}

// principal describes who authenticated the request: either the admin
// (full access) or a scoped app key.
type principal struct {
	admin bool
	key   *appkey.Key
}

// authorizeKey authenticates a request with an app key (sk_xxx) and
// records the principal in the request context. Admin credentials
// (login session token / admin_token) are deliberately NOT accepted:
// uploads and file management are authorized exclusively by 接入密钥,
// while the username/password login is for the admin console.
//
// The admin console uses the built-in key derived from the gateway
// secret (auth.AdminAppKey), which behaves like the admin principal;
// external systems use scoped keys created on the 「接入密钥」 page.
func (s *Server) authorizeKey(w http.ResponseWriter, r *http.Request) (*http.Request, bool) {
	token := bearerToken(r)
	if token == "" {
		writeError(w, http.StatusUnauthorized, "missing app key")
		return nil, false
	}
	p := principal{}
	switch {
	case subtle.ConstantTimeCompare([]byte(token), []byte(auth.AdminAppKey(s.cfg.Auth.AppSecret))) == 1:
		p.admin = true // admin console's built-in app key
	case s.keys != nil:
		if k, ok := s.keys.GetBySecret(token); ok && k.Enabled {
			p.key = k
		}
	}
	if !p.admin && p.key == nil {
		writeError(w, http.StatusUnauthorized, "invalid or missing app key")
		return nil, false
	}
	return r.WithContext(context.WithValue(r.Context(), principalKey{}, p)), true
}

// guard is the single routing-level auth gate. It authenticates the
// request for the route's authLevel, enforces the route's bucket
// permission against the {bucket} path segment, and only then calls
// the handler — so handlers never repeat auth or path-bucket checks.
func (s *Server) guard(auth authLevel, perm string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch auth {
		case authAdmin:
			if !s.validAdmin(r) {
				writeError(w, http.StatusUnauthorized, "invalid or missing admin token")
				return
			}
		case authKey:
			var ok bool
			if r, ok = s.authorizeKey(w, r); !ok {
				return
			}
		case authPublic, authSigned:
			// authSigned is enforced by its own signature middleware.
		}
		resolved, ok := s.resolvePath(r)
		if !ok {
			writeError(w, http.StatusNotFound, "bucket not configured: "+resolved.Bucket)
			return
		}
		r = withResolvedPath(r, resolved)
		if perm != "" && !s.requirePerm(w, r, perm, resolved.Bucket) {
			return
		}
		h(w, r)
	}
}

// requirePerm denies the request unless the principal is the admin or
// the app key grants perm on the bucket.
func (s *Server) requirePerm(w http.ResponseWriter, r *http.Request, perm, bucket string) bool {
	p, _ := r.Context().Value(principalKey{}).(principal)
	if p.admin {
		return true
	}
	if p.key != nil && p.key.Allows(perm, bucket) {
		return true
	}
	writeError(w, http.StatusForbidden, "permission denied: key has no "+perm+" on "+bucket)
	return false
}
