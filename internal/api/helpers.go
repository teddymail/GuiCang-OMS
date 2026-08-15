package api

// 跨处理器共享的小工具：路由解析、统一响应、错误映射、请求上下文。

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"fileservice/internal/auth"
	"fileservice/internal/provider"
	"fileservice/internal/upload"
)

func (s *Server) route(w http.ResponseWriter, bucket string) (provider.BucketRoute, bool) {
	route, ok := s.registry.Bucket(bucket)
	if !ok {
		writeError(w, http.StatusNotFound, "bucket not configured: "+bucket)
		return provider.BucketRoute{}, false
	}
	return route, true
}

func (s *Server) pathRoute(w http.ResponseWriter, r *http.Request) (provider.BucketRoute, bool) {
	return s.route(w, r.PathValue("bucket"))
}

// writeObject emits a single-object response (the shape every object

func writeObject(w http.ResponseWriter, info *provider.ObjectInfo) {
	writeJSON(w, http.StatusOK, map[string]any{"object": info})
}

func putOptionsFromHeaders(r *http.Request) provider.PutOptions {
	opts := provider.PutOptions{MimeType: r.Header.Get("Content-Type")}
	for k, vs := range r.Header {
		key := strings.ToLower(k)
		if !strings.HasPrefix(key, "x-fs-meta-") {
			continue
		}
		if len(vs) == 0 {
			continue
		}
		if opts.Metadata == nil {
			opts.Metadata = make(map[string]string)
		}
		opts.Metadata[strings.TrimPrefix(key, "x-fs-meta-")] = vs[0]
	}
	return opts
}

func decodeJSON(w http.ResponseWriter, r *http.Request, v any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("invalid JSON body: %w", err)
	}
	return nil
}

func writeProviderError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, provider.ErrNotFound):
		writeError(w, http.StatusNotFound, "object not found")
	case errors.Is(err, provider.ErrBucketNotFound):
		writeError(w, http.StatusNotFound, "bucket not configured")
	case errors.Is(err, provider.ErrExists):
		writeError(w, http.StatusConflict, "object already exists")
	case errors.Is(err, provider.ErrNotImplemented):
		writeError(w, http.StatusNotImplemented, "operation not supported by provider")
	case errors.Is(err, upload.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, upload.ErrNotComplete):
		writeError(w, http.StatusConflict, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

func requestScheme(r *http.Request) string {
	if v := r.Header.Get("X-Forwarded-Proto"); v != "" {
		return strings.TrimSpace(strings.Split(v, ",")[0])
	}
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

func authClientIP(r *http.Request, bind bool) string {
	if !bind {
		return ""
	}
	return auth.ClientIP(r, true)
}
