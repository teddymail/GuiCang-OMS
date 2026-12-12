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

// authLevel declares which credential a route requires. The level is
// enforced by guard() before the handler runs, so every route's auth
// contract lives in one table instead of inside handlers.
type authLevel uint8

const (
	authPublic authLevel = iota // no credential (healthz / login / console)
	authAdmin                   // static admin token or login session token
	authKey                     // app key (sk_xxx), admin console key included
	authSigned                  // gateway exp+sig download signature
)

// routeSpec declares one API route together with its authentication
// level and the bucket permission it requires. perm is enforced against
// the {bucket} path segment before the handler runs; routes whose
// bucket arrives in the JSON body (upload tokens, upload sessions,
// copy/move) leave perm empty and check it inside the handler.
type routeSpec struct {
	method, pattern string
	auth            authLevel
	perm            string
	handler         http.HandlerFunc
}

// Handler assembles the full route table with middleware. Auth and
// per-bucket authorization are declared per route and enforced by
// guard(), keeping the API's security contract in one readable place.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	routes := []routeSpec{
		// Public.
		{http.MethodGet, "/healthz", authPublic, "", s.health},
		{http.MethodPost, "/api/v1/admin/login", authPublic, "", s.login},

		// Admin management (admin token / login session token).
		{http.MethodGet, "/api/v1/buckets", authAdmin, "", s.listBuckets},
		{http.MethodGet, "/api/v1/providers/{provider}/buckets", authAdmin, "", s.listProviderBuckets},
		{http.MethodGet, "/api/v1/admin/config", authAdmin, "", s.getAdminConfig},
		{http.MethodPut, "/api/v1/admin/config", authAdmin, "", s.putAdminConfig},
		{http.MethodGet, "/api/v1/admin/keys", authAdmin, "", s.listAppKeys},
		{http.MethodPost, "/api/v1/admin/keys", authAdmin, "", s.createAppKey},
		{http.MethodGet, "/api/v1/admin/keys/{id}/secret", authAdmin, "", s.revealAppKeySecret},
		{http.MethodPut, "/api/v1/admin/keys/{id}", authAdmin, "", s.updateAppKey},
		{http.MethodDelete, "/api/v1/admin/keys/{id}", authAdmin, "", s.deleteAppKey},

		// File management (app key only; bucket permission from path).
		{http.MethodGet, "/api/v1/my/buckets", authKey, "", s.myBuckets},
		{http.MethodGet, "/api/v1/buckets/{bucket}/files", authKey, appkey.PermRead, s.listFiles},
		// Compatibility for the old provider/bucket list path.
		{http.MethodGet, "/api/v1/buckets/{provider}/{bucket}/files", authKey, appkey.PermRead, s.listFiles},
		{http.MethodPut, "/api/v1/files/{bucket}/{key...}", authKey, appkey.PermWrite, s.uploadDirect},
		{http.MethodPost, "/api/v1/files/{bucket}/{key...}", authKey, appkey.PermWrite, s.uploadMultipart},
		{http.MethodDelete, "/api/v1/files/{bucket}/{key...}", authKey, appkey.PermDelete, s.deleteFile},
		{http.MethodGet, "/api/v1/meta/{bucket}/{key...}", authKey, appkey.PermRead, s.statFile},
		{http.MethodGet, "/api/v1/relay/{bucket}/{key...}", authKey, appkey.PermRead, s.relayFile},
		{http.MethodGet, "/api/v1/url/{bucket}/{key...}", authKey, appkey.PermRead, s.mintURL},
		{http.MethodPut, "/api/v1/folders/{bucket}/{key...}", authKey, appkey.PermWrite, s.createFolder},

		// File operations whose bucket arrives in the JSON body; the
		// handler re-checks the principal against the body bucket.
		{http.MethodPost, "/api/v1/upload-tokens", authKey, "", s.uploadToken},
		{http.MethodPost, "/api/v1/ops/copy", authKey, "", s.copyObject},
		{http.MethodPost, "/api/v1/ops/move", authKey, "", s.moveObject},
		{http.MethodPost, "/api/v1/upload/sessions", authKey, "", s.createSession},
		{http.MethodGet, "/api/v1/upload/sessions/{id}", authKey, "", s.getSession},
		{http.MethodPut, "/api/v1/upload/sessions/{id}/chunks/{index}", authKey, "", s.uploadChunk},
		{http.MethodPost, "/api/v1/upload/sessions/{id}/complete", authKey, "", s.completeSession},
		{http.MethodDelete, "/api/v1/upload/sessions/{id}", authKey, "", s.abortSession},

		// Private download: exp+sig query parameters minted by
		// GET /api/v1/url. Issues a 302 to a short-lived provider URL.
		{http.MethodGet, "/api/v1/files/{bucket}/{key...}", authSigned, "", s.download},
	}
	signed := s.signer.Middleware(s.cfg.Auth.DefaultTTL, s.cfg.Auth.BindIP)
	for _, rt := range routes {
		h := rt.handler
		if rt.auth == authSigned {
			h = signed(h).ServeHTTP
		}
		mux.HandleFunc(rt.method+" "+rt.pattern, s.guard(rt.auth, rt.perm, h))
	}

	// Admin console (React SPA, public page; APIs remain token-gated).
	mux.HandleFunc("GET /admin", s.adminUI)
	mux.HandleFunc("GET /admin/", s.adminUI)

	return recoverer(s.log, logging(s.log, cors(mux)))
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
