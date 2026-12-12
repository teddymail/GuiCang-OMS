package api

// 跨处理器共享的小工具：路由解析、统一响应、错误映射、请求上下文。

import (
	"context"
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

// resolvedPath is the canonical bucket/key after accepting both the
// current /{bucket}/{key...} shape and the legacy
// /{provider}/{bucket}/{key...} shape.
type resolvedPath struct {
	Bucket         string
	Key            string
	ProviderPrefix string
}

type resolvedPathKey struct{}

func withResolvedPath(r *http.Request, p resolvedPath) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), resolvedPathKey{}, p))
}

func resolvedPathFromRequest(r *http.Request) resolvedPath {
	if p, ok := r.Context().Value(resolvedPathKey{}).(resolvedPath); ok {
		return p
	}
	return resolvedPath{
		Bucket: r.PathValue("bucket"),
		Key:    r.PathValue("key"),
	}
}

// resolvePath accepts the old provider/bucket URL shape without passing
// the provider name into permission checks. Bucket names are globally
// unique, so a configured bucket wins over provider-prefix parsing.
func (s *Server) resolvePath(r *http.Request) (resolvedPath, bool) {
	out := resolvedPath{
		Bucket: r.PathValue("bucket"),
		Key:    r.PathValue("key"),
	}
	if out.Bucket == "" {
		return out, true
	}

	if provider := r.PathValue("provider"); provider != "" {
		route, ok := s.registry.Bucket(out.Bucket)
		if !ok || route.ProviderName != provider {
			return out, false
		}
		out.ProviderPrefix = provider
		return out, true
	}

	if _, ok := s.registry.Bucket(out.Bucket); ok {
		return out, true
	}

	provider := out.Bucket
	candidate, rest, found := strings.Cut(out.Key, "/")
	if found && candidate != "" {
		if route, ok := s.registry.Bucket(candidate); ok && route.ProviderName == provider {
			out.Bucket = candidate
			out.Key = rest
			out.ProviderPrefix = provider
			r.SetPathValue("bucket", out.Bucket)
			r.SetPathValue("key", out.Key)
		}
	}
	if _, ok := s.registry.Bucket(out.Bucket); !ok {
		return out, false
	}
	return out, true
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
