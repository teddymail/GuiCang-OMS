package api

// 下载链路：签名链接签发、302 私有跳转、网关中转流式下载（支持 Range）。

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"fileservice/internal/appkey"
	"fileservice/internal/auth"
	"fileservice/internal/provider"
)

func (s *Server) mintURL(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.pathRoute(w, r); !ok {
		return
	}
	if !s.requirePerm(w, r, appkey.PermRead, r.PathValue("bucket")) {
		return
	}
	bucket := r.PathValue("bucket")
	key := r.PathValue("key")
	ttl := s.cfg.Auth.DefaultTTL
	if v := r.URL.Query().Get("expires"); v != "" {
		secs, err := strconv.ParseInt(v, 10, 64)
		if err != nil || secs <= 0 {
			writeError(w, http.StatusBadRequest, "expires must be a positive number of seconds")
			return
		}
		ttl = time.Duration(secs) * time.Second
	}
	// The signed download middleware caps accepted expiry at the default
	// TTL; clamp here so minted URLs are not rejected on use.
	if s.cfg.Auth.DefaultTTL > 0 && ttl > s.cfg.Auth.DefaultTTL {
		ttl = s.cfg.Auth.DefaultTTL
	}
	exp := time.Now().Add(ttl)
	resource := "/api/v1/files/" + bucket + "/" + key
	sig := s.signer.Sign(resource, exp, authClientIP(r, s.cfg.Auth.BindIP))
	query := url.Values{}
	for k, v := range sig {
		query.Set(k, v)
	}
	if r.URL.Query().Get("download") == "1" {
		query.Set("download", "1")
	}
	// url.URL.String() escapes the path itself; pre-escaping here would
	// double-encode "%" (e.g. Chinese keys become %25E6...), breaking the
	// signature when the download request is decoded.
	u := url.URL{
		Scheme:   requestScheme(r),
		Host:     r.Host,
		Path:     "/api/v1/files/" + bucket + "/" + key,
		RawQuery: query.Encode(),
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"url":        u.String(),
		"resource":   resource,
		"expires_at": exp.UTC().Format(time.RFC3339),
	})
}

// download redirects a signed request to a short-lived provider URL.

func (s *Server) download(w http.ResponseWriter, r *http.Request) {
	route, ok := s.pathRoute(w, r)
	if !ok {
		return
	}
	bucket := route.Remote()
	key := r.PathValue("key")
	q := r.URL.Query()
	q.Del(auth.ExpQueryName)
	q.Del(auth.SigQueryName)
	download := q.Get("download") == "1"
	q.Del("download")
	// Attachment query params must be part of the URL before the provider
	// signs it: Kodo's token covers path + query, so appending attname
	// after signing would invalidate the signature and make the CDN
	// answer 403.
	if download {
		name := path.Base(key)
		switch route.Provider.Name() {
		case "qiniu":
			q.Set("attname", name)
		case "aliyun", "tencent":
			q.Set("response-content-disposition", `attachment; filename="`+name+`"`)
		}
	}
	upstream, err := route.Provider.SignedDownloadURL(r.Context(), bucket, key, time.Now().Add(s.cfg.Auth.UpstreamTTL), provider.SignedURLOptions{
		Domain:  route.Domain,
		Private: route.Private,
		Query:   q,
	})
	if err != nil {
		writeProviderError(w, err)
		return
	}
	// A bucket download domain that points back at this gateway (e.g.
	// the memory provider used for local testing) would redirect to an
	// unserved path; stream the object through the gateway instead.
	if u, perr := url.Parse(upstream); perr == nil && strings.EqualFold(u.Host, r.Host) {
		s.serveRelay(w, r, route, bucket, key, download)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, upstream, http.StatusFound)
}

// relayFile streams the object through the gateway (useful when the

func (s *Server) relayFile(w http.ResponseWriter, r *http.Request) {
	route, ok := s.pathRoute(w, r)
	if !ok {
		return
	}
	if !s.requirePerm(w, r, appkey.PermRead, r.PathValue("bucket")) {
		return
	}
	bucket := route.Remote()
	key := r.PathValue("key")
	s.serveRelay(w, r, route, bucket, key, false)
}

func (s *Server) serveRelay(w http.ResponseWriter, r *http.Request, route provider.BucketRoute, bucket, key string, download bool) {
	body, info, err := route.Provider.Open(r.Context(), bucket, key)
	if err != nil {
		writeProviderError(w, err)
		return
	}
	defer body.Close()
	if info.MimeType != "" {
		w.Header().Set("Content-Type", info.MimeType)
	}
	if download {
		w.Header().Set("Content-Disposition", `attachment; filename="`+path.Base(key)+`"`)
	}
	if info.ETag != "" {
		w.Header().Set("ETag", info.ETag)
	}
	// Video/audio players send Range requests; serve 206 responses so
	// relayed media can start and seek reliably.
	if seeker, ok := body.(io.Seeker); ok && info.Size > 0 {
		if start, end, ok := parseRange(r.Header.Get("Range"), info.Size); ok {
			if _, err := seeker.Seek(start, io.SeekStart); err != nil {
				writeError(w, http.StatusInternalServerError, "seek failed")
				return
			}
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, info.Size))
			w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = io.CopyN(w, body, end-start+1)
			return
		}
	}
	if info.Size >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(info.Size, 10))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, body)
}

func parseRange(header string, size int64) (start, end int64, ok bool) {
	if !strings.HasPrefix(header, "bytes=") || strings.Contains(header, ",") {
		return 0, 0, false
	}
	part := strings.TrimPrefix(header, "bytes=")
	startStr, endStr, found := strings.Cut(part, "-")
	if !found {
		return 0, 0, false
	}
	if startStr == "" {
		n, err := strconv.ParseInt(endStr, 10, 64)
		if err != nil || n <= 0 {
			return 0, 0, false
		}
		if n > size {
			n = size
		}
		return size - n, size - 1, true
	}
	start, err := strconv.ParseInt(startStr, 10, 64)
	if err != nil || start < 0 || start >= size {
		return 0, 0, false
	}
	end = size - 1
	if endStr != "" {
		if v, err := strconv.ParseInt(endStr, 10, 64); err == nil && v >= start && v < size {
			end = v
		}
	}
	return start, end, true
}
