// Package api implements the HTTP gateway: admin management endpoints,
// signed private downloads, and resumable multipart uploads. Clients in
// any language (Go, Python, PHP, ...) talk to it over plain HTTP/JSON.
package api

import (
	"log/slog"
	"net/http"

	"fileservice/internal/appkey"
	"fileservice/internal/auth"
	"fileservice/internal/config"
	"fileservice/internal/provider"
	"fileservice/internal/upload"
)

// Server wires the configuration, provider registry and upload store
// behind a single http.Handler.
type Server struct {
	cfg      *config.Config
	registry *provider.Registry
	signer   *auth.Signer
	store    *upload.Store
	cm       ConfigManager
	keys     *appkey.Store
	log      *slog.Logger
}

// ConfigManager is the runtime provider/bucket configuration store that
// the admin console reads and updates. Changes are applied to the
// registry immediately and persisted to disk by the implementation.
type ConfigManager interface {
	Snapshot() *config.DynamicConfig
	Apply(dc *config.DynamicConfig) error
}

// New builds a Server. store may be nil when resumable uploads are not
// needed (tests can pass a real store against a temp dir). cm may be nil
// when the admin config endpoints are not wanted.
func New(cfg *config.Config, registry *provider.Registry, store *upload.Store, log *slog.Logger, cm ConfigManager, keys *appkey.Store) *Server {
	if log == nil {
		log = slog.Default()
	}
	return &Server{
		cfg:      cfg,
		registry: registry,
		signer:   auth.NewSigner(cfg.Auth.AppSecret),
		store:    store,
		cm:       cm,
		keys:     keys,
		log:      log,
	}
}

// Handler assembles the full route table with middleware.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("POST /api/v1/admin/login", s.login)
	mux.HandleFunc("GET /api/v1/buckets", s.admin(s.listBuckets))
	mux.HandleFunc("GET /api/v1/my/buckets", s.keyGuard(s.myBuckets))
	mux.HandleFunc("GET /api/v1/providers/{provider}/buckets", s.admin(s.listProviderBuckets))
	mux.HandleFunc("GET /api/v1/admin/config", s.admin(s.getAdminConfig))
	mux.HandleFunc("PUT /api/v1/admin/config", s.admin(s.putAdminConfig))

	// Scoped app keys (接入密钥) management, admin only.
	mux.HandleFunc("GET /api/v1/admin/keys", s.admin(s.listAppKeys))
	mux.HandleFunc("POST /api/v1/admin/keys", s.admin(s.createAppKey))
	mux.HandleFunc("PUT /api/v1/admin/keys/{id}", s.admin(s.updateAppKey))
	mux.HandleFunc("DELETE /api/v1/admin/keys/{id}", s.admin(s.deleteAppKey))

	// File management (接入密钥 only). Buckets are identified by their
	// globally unique name; the provider is resolved internally, so
	// upstream clients never see it.
	mux.HandleFunc("GET /api/v1/buckets/{bucket}/files", s.keyGuard(s.listFiles))
	mux.HandleFunc("PUT /api/v1/files/{bucket}/{key...}", s.keyGuard(s.uploadDirect))
	mux.HandleFunc("POST /api/v1/files/{bucket}/{key...}", s.keyGuard(s.uploadMultipart))
	mux.HandleFunc("DELETE /api/v1/files/{bucket}/{key...}", s.keyGuard(s.deleteFile))
	mux.HandleFunc("GET /api/v1/meta/{bucket}/{key...}", s.keyGuard(s.statFile))
	mux.HandleFunc("GET /api/v1/relay/{bucket}/{key...}", s.keyGuard(s.relayFile))
	mux.HandleFunc("GET /api/v1/url/{bucket}/{key...}", s.keyGuard(s.mintURL))
	mux.HandleFunc("POST /api/v1/upload-tokens", s.keyGuard(s.uploadToken))
	mux.HandleFunc("PUT /api/v1/folders/{bucket}/{key...}", s.keyGuard(s.createFolder))
	mux.HandleFunc("POST /api/v1/ops/copy", s.keyGuard(s.copyObject))
	mux.HandleFunc("POST /api/v1/ops/move", s.keyGuard(s.moveObject))

	// Resumable multipart upload sessions (接入密钥 only).
	mux.HandleFunc("POST /api/v1/upload/sessions", s.keyGuard(s.createSession))
	mux.HandleFunc("GET /api/v1/upload/sessions/{id}", s.keyGuard(s.getSession))
	mux.HandleFunc("PUT /api/v1/upload/sessions/{id}/chunks/{index}", s.keyGuard(s.uploadChunk))
	mux.HandleFunc("POST /api/v1/upload/sessions/{id}/complete", s.keyGuard(s.completeSession))
	mux.HandleFunc("DELETE /api/v1/upload/sessions/{id}", s.keyGuard(s.abortSession))

	// Private download: requires exp+sig query parameters minted by
	// GET /api/v1/url. Issues a 302 to a short-lived provider URL.
	signed := s.signer.Middleware(s.cfg.Auth.DefaultTTL, s.cfg.Auth.BindIP)
	mux.Handle("GET /api/v1/files/{bucket}/{key...}", signed(http.HandlerFunc(s.download)))

	// Admin console (React SPA, public page; APIs remain token-gated).
	mux.HandleFunc("GET /admin", s.adminUI)
	mux.HandleFunc("GET /admin/", s.adminUI)

	return recoverer(s.log, logging(s.log, cors(mux)))
}

// admin guards a handler with the bearer admin token.
func (s *Server) admin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.validAdmin(r) {
			writeError(w, http.StatusUnauthorized, "invalid or missing admin token")
			return
		}
		next(w, r)
	}
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
