// Scoped app key (接入密钥) administration endpoints. Keys are managed
// by the admin console and used by external services to call the file
// APIs with per-bucket permissions instead of the full admin token.
package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"fileservice/internal/appkey"
)

// keyView is the safe representation of a key returned to clients.
// Plaintext secrets are omitted from list responses and can only be
// fetched through the admin-only reveal endpoint.
type keyView struct {
	ID              string              `json:"id"`
	Name            string              `json:"name"`
	Enabled         bool                `json:"enabled"`
	SecretAvailable bool                `json:"secret_available"`
	Buckets         []appkey.BucketPerm `json:"buckets"`
	ExpiresAt       *time.Time          `json:"expires_at,omitempty"`
	CreatedAt       time.Time           `json:"created_at"`
	UpdatedAt       time.Time           `json:"updated_at"`
}

func toKeyView(k *appkey.Key) keyView {
	return keyView{
		ID:              k.ID,
		Name:            k.Name,
		Enabled:         k.Enabled,
		SecretAvailable: k.HasRecoverableSecret(),
		Buckets:         k.Buckets,
		ExpiresAt:       k.ExpiresAt,
		CreatedAt:       k.CreatedAt,
		UpdatedAt:       k.UpdatedAt,
	}
}

// requireKeys rejects requests when the app key store is not configured.
func (s *Server) requireKeys(w http.ResponseWriter) bool {
	if s.keys == nil {
		writeError(w, http.StatusNotImplemented, "app keys store is not configured")
		return false
	}
	return true
}

// validateKeyInput normalizes bucket grants: bucket must be configured,
// permissions must be known and deduplicated.
func (s *Server) validateKeyInput(buckets []appkey.BucketPerm) error {
	if len(buckets) == 0 {
		return errors.New("at least one bucket grant is required")
	}
	for i := range buckets {
		bp := &buckets[i]
		if bp.Bucket == "" {
			return errors.New("bucket name is required")
		}
		if _, ok := s.registry.Bucket(bp.Bucket); !ok {
			return errors.New("bucket not configured: " + bp.Bucket)
		}
		if len(bp.Perms) == 0 {
			return errors.New("bucket " + bp.Bucket + " needs at least one permission")
		}
		seen := make(map[string]bool, len(bp.Perms))
		perms := bp.Perms[:0]
		for _, p := range bp.Perms {
			if !appkey.ValidPerm(p) {
				return errors.New("unknown permission: " + p)
			}
			if !seen[p] {
				seen[p] = true
				perms = append(perms, p)
			}
		}
		bp.Perms = perms
	}
	return nil
}

// listAppKeys implements GET /api/v1/admin/keys.
func (s *Server) listAppKeys(w http.ResponseWriter, r *http.Request) {
	if !s.requireKeys(w) {
		return
	}
	keys := s.keys.List()
	out := make([]keyView, 0, len(keys))
	for _, k := range keys {
		out = append(out, toKeyView(k))
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": out})
}

// createAppKey implements POST /api/v1/admin/keys. The plaintext secret
// is stored so administrators can reveal it later, while the hash
// remains the authentication source.
func (s *Server) createAppKey(w http.ResponseWriter, r *http.Request) {
	if !s.requireKeys(w) {
		return
	}
	var req struct {
		Name      string              `json:"name"`
		Enabled   *bool               `json:"enabled"`
		Buckets   []appkey.BucketPerm `json:"buckets"`
		ExpiresAt *time.Time          `json:"expires_at"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	if err := s.validateKeyInput(req.Buckets); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	secret := appkey.NewSecret()
	now := time.Now()
	k := &appkey.Key{
		ID:         appkey.NewID(),
		Name:       name,
		SecretHash: appkey.HashSecret(secret),
		Secret:     secret,
		Enabled:    enabled,
		Buckets:    req.Buckets,
		ExpiresAt:  req.ExpiresAt,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if err := s.keys.Create(k); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.keys.Save(); err != nil {
		writeError(w, http.StatusInternalServerError, "persist keys: "+err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, map[string]any{
		"key":     toKeyView(k),
		"secret":  secret,
		"warning": "secret is available to authenticated administrators; store it securely",
	})
}

// updateAppKey implements PUT /api/v1/admin/keys/{id}. It replaces the
// editable fields (name, enabled, bucket grants, expiry); the secret is
// never changed here.
func (s *Server) updateAppKey(w http.ResponseWriter, r *http.Request) {
	if !s.requireKeys(w) {
		return
	}
	id := r.PathValue("id")
	k, ok := s.keys.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "key not found")
		return
	}
	var req struct {
		Name      string              `json:"name"`
		Enabled   *bool               `json:"enabled"`
		Buckets   []appkey.BucketPerm `json:"buckets"`
		ExpiresAt *time.Time          `json:"expires_at"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	if req.Enabled == nil {
		writeError(w, http.StatusBadRequest, "enabled is required")
		return
	}
	if err := s.validateKeyInput(req.Buckets); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	k.Name = name
	k.Enabled = *req.Enabled
	k.Buckets = req.Buckets
	k.ExpiresAt = req.ExpiresAt // nil 表示清除过期时间
	k.UpdatedAt = time.Now()
	if err := s.keys.Update(k); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.keys.Save(); err != nil {
		writeError(w, http.StatusInternalServerError, "persist keys: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": toKeyView(k)})
}

// deleteAppKey implements DELETE /api/v1/admin/keys/{id}.
func (s *Server) deleteAppKey(w http.ResponseWriter, r *http.Request) {
	if !s.requireKeys(w) {
		return
	}
	id := r.PathValue("id")
	if err := s.keys.Delete(id); err != nil {
		writeError(w, http.StatusNotFound, "key not found")
		return
	}
	if err := s.keys.Save(); err != nil {
		writeError(w, http.StatusInternalServerError, "persist keys: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

// revealAppKeySecret implements GET /api/v1/admin/keys/{id}/secret.
// Legacy keys only contain a one-way hash and must be recreated before
// their plaintext token can be recovered.
func (s *Server) revealAppKeySecret(w http.ResponseWriter, r *http.Request) {
	if !s.requireKeys(w) {
		return
	}
	id := r.PathValue("id")
	k, ok := s.keys.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "key not found")
		return
	}
	if !k.HasRecoverableSecret() {
		writeError(w, http.StatusConflict, "plaintext secret unavailable for legacy key; recreate the key")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, http.StatusOK, map[string]string{"secret": k.Secret})
}
