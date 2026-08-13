package api

import (
	"encoding/json"
	"io"
	"net/http"

	"fileservice/internal/config"
)

// maxConfigBody caps admin config payloads at 1 MiB.
const maxConfigBody = 1 << 20

// getAdminConfig returns the current provider/bucket configuration as
// seen by the runtime (YAML defaults overlaid with the persisted admin
// config store).
func (s *Server) getAdminConfig(w http.ResponseWriter, r *http.Request) {
	if s.cm == nil {
		writeError(w, http.StatusServiceUnavailable, "config manager not available")
		return
	}
	writeJSON(w, http.StatusOK, s.cm.Snapshot())
}

// putAdminConfig validates, applies and persists a new provider/bucket
// configuration. The registry is swapped atomically: on validation
// failure the running configuration stays untouched.
func (s *Server) putAdminConfig(w http.ResponseWriter, r *http.Request) {
	if s.cm == nil {
		writeError(w, http.StatusServiceUnavailable, "config manager not available")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxConfigBody))
	if err != nil {
		writeError(w, http.StatusBadRequest, "read config body: "+err.Error())
		return
	}
	var dc config.DynamicConfig
	if err := json.Unmarshal(body, &dc); err != nil {
		writeError(w, http.StatusBadRequest, "invalid config JSON: "+err.Error())
		return
	}
	if err := s.cm.Apply(&dc); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.cm.Snapshot())
}
