package api

// 上传接口：原始字节直传、multipart 表单上传、云厂商直传凭证。

import (
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"fileservice/internal/appkey"
	"fileservice/internal/provider"
)

func (s *Server) uploadDirect(w http.ResponseWriter, r *http.Request) {
	route, ok := s.pathRoute(w, r)
	if !ok {
		return
	}
	if !s.requirePerm(w, r, appkey.PermWrite, r.PathValue("bucket")) {
		return
	}
	bucket := route.Remote()
	key := r.PathValue("key")
	opts := putOptionsFromHeaders(r)
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.Server.MaxBodyBytes)

	src := io.Reader(r.Body)
	size := r.ContentLength
	if size < 0 {
		// Unknown length: spool to disk first so every provider gets a
		// real size and can pick its best upload strategy.
		tmp, err := os.CreateTemp("", "fileservice-upload-*")
		if err != nil {
			writeError(w, http.StatusInternalServerError, "cannot spool upload")
			return
		}
		defer os.Remove(tmp.Name())
		defer tmp.Close()
		n, err := io.Copy(tmp, r.Body)
		if err != nil {
			writeError(w, http.StatusBadRequest, "read body: "+err.Error())
			return
		}
		if _, err := tmp.Seek(0, io.SeekStart); err != nil {
			writeError(w, http.StatusInternalServerError, "cannot rewind spool")
			return
		}
		src = tmp
		size = n
	}
	info, err := route.Provider.Put(r.Context(), bucket, key, src, size, opts)
	if err != nil {
		writeProviderError(w, err)
		return
	}
	writeObject(w, info)
}

func (s *Server) uploadMultipart(w http.ResponseWriter, r *http.Request) {
	route, ok := s.pathRoute(w, r)
	if !ok {
		return
	}
	if !s.requirePerm(w, r, appkey.PermWrite, r.PathValue("bucket")) {
		return
	}
	bucket := route.Remote()
	key := r.PathValue("key")
	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.Server.MaxBodyBytes)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "invalid multipart form: "+err.Error())
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "missing 'file' field")
		return
	}
	defer file.Close()

	opts := provider.PutOptions{MimeType: hdr.Header.Get("Content-Type")}
	if opts.MimeType == "" {
		opts.MimeType = mime.TypeByExtension(filepath.Ext(key))
	}
	if v := r.FormValue("mime_type"); v != "" {
		opts.MimeType = v
	}
	info, err := route.Provider.Put(r.Context(), bucket, key, file, hdr.Size, opts)
	if err != nil {
		writeProviderError(w, err)
		return
	}
	writeObject(w, info)
}

func (s *Server) uploadToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Bucket         string `json:"bucket"`
		Key            string `json:"key"`
		ExpiresSeconds int64  `json:"expires_seconds"`
		StorageType    string `json:"storage_type"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Bucket == "" || req.Key == "" {
		writeError(w, http.StatusBadRequest, "bucket and key are required")
		return
	}
	if !s.requirePerm(w, r, appkey.PermWrite, req.Bucket) {
		return
	}
	route, ok := s.route(w, req.Bucket)
	if !ok {
		return
	}
	bucket := route.Remote()
	ttl := s.cfg.Auth.DefaultTTL
	if req.ExpiresSeconds > 0 {
		ttl = time.Duration(req.ExpiresSeconds) * time.Second
	}
	token, err := route.Provider.UploadToken(r.Context(), bucket, req.Key, time.Now().Add(ttl), req.StorageType)
	if err != nil {
		writeProviderError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"provider":   route.Provider.Name(),
		"token":      token,
		"expires_at": time.Now().Add(ttl).UTC().Format(time.RFC3339),
	})
}
