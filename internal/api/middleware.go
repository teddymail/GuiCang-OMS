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

// guard authenticates a request with either the admin credential or a
// scoped app key and stores the principal in the request context. The
// handler must still call requirePerm to enforce bucket permissions.
func (s *Server) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := principal{}
		switch {
		case s.validAdmin(r):
			p.admin = true
		case s.keys != nil:
			if k, ok := s.keys.GetBySecret(bearerToken(r)); ok && k.Enabled {
				p.key = k
			}
		}
		if !p.admin && p.key == nil {
			writeError(w, http.StatusUnauthorized, "invalid or missing admin token or app key")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
	}
}

// requirePerm denies the request unless the principal is the admin or
// the app key grants perm on provider/bucket.
func (s *Server) requirePerm(w http.ResponseWriter, r *http.Request, perm, provider, bucket string) bool {
	p, _ := r.Context().Value(principalKey{}).(principal)
	if p.admin {
		return true
	}
	if p.key != nil && p.key.Allows(perm, provider, bucket) {
		return true
	}
	writeError(w, http.StatusForbidden, "permission denied: key has no "+perm+" on "+provider+"/"+bucket)
	return false
}
