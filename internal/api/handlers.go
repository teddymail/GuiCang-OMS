package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"fileservice/internal/appkey"
	"fileservice/internal/auth"
	"fileservice/internal/provider"
	"fileservice/internal/upload"
)

// route looks up the bucket route for a provider and remote bucket name.
func (s *Server) route(w http.ResponseWriter, providerName, bucket string) (provider.BucketRoute, bool) {
	route, ok := s.registry.Bucket(providerName, bucket)
	if !ok {
		writeError(w, http.StatusNotFound, "bucket not configured: "+providerName+"/"+bucket)
		return provider.BucketRoute{}, false
	}
	return route, true
}

// pathRoute resolves the {provider}/{bucket} path values to a route.
func (s *Server) pathRoute(w http.ResponseWriter, r *http.Request) (provider.BucketRoute, bool) {
	return s.route(w, r.PathValue("provider"), r.PathValue("bucket"))
}

// writeObject emits a single-object response (the shape every object
// returning endpoint shares).
func writeObject(w http.ResponseWriter, info *provider.ObjectInfo) {
	writeJSON(w, http.StatusOK, map[string]any{"object": info})
}

// parseBucketID splits a composite "provider/bucket" identifier used in
// JSON bodies (upload sessions, upload tokens) into its parts.
func parseBucketID(id string) (providerName, bucket string, ok bool) {
	providerName, bucket, found := strings.Cut(id, "/")
	return providerName, bucket, found && providerName != "" && bucket != ""
}

func (s *Server) listBuckets(w http.ResponseWriter, r *http.Request) {
	type item struct {
		Name     string `json:"name"`
		Provider string `json:"provider"`
		Domain   string `json:"domain,omitempty"`
		Private  bool   `json:"private"`
	}
	routes := s.registry.Buckets()
	out := make([]item, 0, len(routes))
	for _, rt := range routes {
		out = append(out, item{
			Name:     rt.Name,
			Provider: rt.ProviderName,
			Domain:   rt.Domain,
			Private:  rt.Private,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"buckets": out})
}

// listProviderBuckets implements GET /api/v1/providers/{provider}/
// buckets. It enumerates the buckets on the provider's account so the
// admin console can offer real bucket names instead of manual typing.
func (s *Server) listProviderBuckets(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("provider")
	prov, ok := s.registry.Provider(name)
	if !ok {
		writeError(w, http.StatusNotFound, "provider not configured: "+name)
		return
	}
	lister, ok := prov.(provider.BucketLister)
	if !ok {
		writeError(w, http.StatusNotImplemented, "provider does not support bucket listing")
		return
	}
	buckets, err := lister.ListBuckets(r.Context())
	if err != nil {
		writeProviderError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"buckets": buckets})
}

// login implements POST /api/v1/admin/login. It exchanges the admin
// username/password for a time-limited signed session token; the static
// admin_token also remains valid for API clients.
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	pass := s.cfg.Auth.AdminPassword
	if pass == "" {
		pass = s.cfg.Auth.AdminToken
	}
	userOK := subtle.ConstantTimeCompare([]byte(req.Username), []byte(s.cfg.Auth.AdminUsername)) == 1
	passOK := subtle.ConstantTimeCompare([]byte(req.Password), []byte(pass)) == 1
	if !userOK || !passOK {
		writeError(w, http.StatusUnauthorized, "用户名或密码错误")
		return
	}
	exp := time.Now().Add(s.cfg.Auth.AdminSessionTTL)
	sig := s.signer.Sign(adminSessionResource, exp, authClientIP(r, s.cfg.Auth.BindIP))
	token := strconv.FormatInt(exp.Unix(), 10) + "." + sig[auth.SigQueryName]
	writeJSON(w, http.StatusOK, map[string]any{
		"token":      token,
		"expires_at": exp.UTC().Format(time.RFC3339),
	})
}

func (s *Server) listFiles(w http.ResponseWriter, r *http.Request) {
	route, ok := s.pathRoute(w, r)
	if !ok {
		return
	}
	if !s.requirePerm(w, r, appkey.PermRead, r.PathValue("provider"), r.PathValue("bucket")) {
		return
	}
	bucket := r.PathValue("bucket")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	opts := provider.ListOptions{
		Prefix: r.URL.Query().Get("prefix"),
		Marker: r.URL.Query().Get("marker"),
		Limit:  limit,
	}
	// folder=1 switches to one-level directory browsing: files directly
	// under prefix plus synthetic folders (keys ending with "/").
	if r.URL.Query().Get("folder") == "1" {
		opts.Delimiter = "/"
	}
	res, err := route.Provider.List(r.Context(), bucket, opts)
	if err != nil {
		writeProviderError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":  res.Items,
		"marker": res.Marker,
	})
}

func (s *Server) uploadDirect(w http.ResponseWriter, r *http.Request) {
	route, ok := s.pathRoute(w, r)
	if !ok {
		return
	}
	if !s.requirePerm(w, r, appkey.PermWrite, r.PathValue("provider"), r.PathValue("bucket")) {
		return
	}
	bucket := r.PathValue("bucket")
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
	if !s.requirePerm(w, r, appkey.PermWrite, r.PathValue("provider"), r.PathValue("bucket")) {
		return
	}
	bucket := r.PathValue("bucket")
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

func (s *Server) deleteFile(w http.ResponseWriter, r *http.Request) {
	route, ok := s.pathRoute(w, r)
	if !ok {
		return
	}
	if !s.requirePerm(w, r, appkey.PermDelete, r.PathValue("provider"), r.PathValue("bucket")) {
		return
	}
	bucket := r.PathValue("bucket")
	key := r.PathValue("key")
	if strings.HasSuffix(key, "/") {
		deleted, err := s.deleteFolder(r, route, bucket, key)
		if err != nil {
			writeProviderError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted_folder": key, "objects": deleted})
		return
	}
	if err := route.Provider.Delete(r.Context(), bucket, key); err != nil {
		writeProviderError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": key})
}

// objectRef identifies a source or destination in copy/move requests.
// Keys may contain slashes, so they travel as JSON fields instead of
// path segments.
type objectRef struct {
	Provider string `json:"provider"`
	Bucket   string `json:"bucket"`
	Key      string `json:"key"`
}

type copyMoveRequest struct {
	Src objectRef `json:"src"`
	Dst objectRef `json:"dst"`
}

func (s *Server) copyObject(w http.ResponseWriter, r *http.Request) {
	s.copyMoveHandler(w, r, false)
}

func (s *Server) moveObject(w http.ResponseWriter, r *http.Request) {
	s.copyMoveHandler(w, r, true)
}

// copyMoveHandler implements POST /ops/copy and /ops/move. Folder keys
// (ending with "/") are copied/moved recursively.
func (s *Server) copyMoveHandler(w http.ResponseWriter, r *http.Request, move bool) {
	var req copyMoveRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Src.Provider == "" || req.Src.Bucket == "" || req.Src.Key == "" ||
		req.Dst.Provider == "" || req.Dst.Bucket == "" || req.Dst.Key == "" {
		writeError(w, http.StatusBadRequest, "src and dst must each have provider, bucket and key")
		return
	}
	if !s.requirePerm(w, r, appkey.PermManage, req.Src.Provider, req.Src.Bucket) ||
		!s.requirePerm(w, r, appkey.PermManage, req.Dst.Provider, req.Dst.Bucket) {
		return
	}
	verb := "copied"
	if move {
		verb = "moved"
	}
	if req.Src == req.Dst {
		writeJSON(w, http.StatusOK, map[string]any{verb: 0, "src": req.Src.Key, "dst": req.Dst.Key})
		return
	}
	src, ok := s.route(w, req.Src.Provider, req.Src.Bucket)
	if !ok {
		return
	}
	dst, ok := s.route(w, req.Dst.Provider, req.Dst.Bucket)
	if !ok {
		return
	}
	if move && strings.HasSuffix(req.Src.Key, "/") &&
		req.Src.Provider == req.Dst.Provider && req.Src.Bucket == req.Dst.Bucket &&
		strings.HasPrefix(req.Dst.Key, req.Src.Key) {
		writeError(w, http.StatusBadRequest, "cannot move a folder into itself or one of its subfolders")
		return
	}
	n, err := s.copyMove(r.Context(), src, req.Src.Key, dst, req.Dst.Key, move)
	if err != nil {
		writeProviderError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{verb: n, "src": req.Src.Key, "dst": req.Dst.Key})
}

// copyMove copies or moves one object (or a whole folder) to a new key.
// It returns the number of objects processed.
func (s *Server) copyMove(ctx context.Context, src provider.BucketRoute, srcKey string, dst provider.BucketRoute, dstKey string, move bool) (int, error) {
	if !strings.HasSuffix(srcKey, "/") {
		if err := copyMoveOne(ctx, src, srcKey, dst, dstKey, move); err != nil {
			return 0, err
		}
		return 1, nil
	}
	if !strings.HasSuffix(dstKey, "/") {
		dstKey += "/"
	}
	// Enumerate everything under the source prefix first so moves do
	// not disturb the walk.
	var keys []string
	marker := ""
	for {
		res, err := src.Provider.List(ctx, src.Name, provider.ListOptions{Prefix: srcKey, Marker: marker, Limit: 1000})
		if err != nil {
			return 0, err
		}
		for i := range res.Items {
			keys = append(keys, res.Items[i].Key)
		}
		if res.Marker == "" {
			break
		}
		marker = res.Marker
	}
	if _, err := createFolder(ctx, dst.Provider, dst.Name, dstKey); err != nil {
		return 0, err
	}
	n := 0
	for _, k := range keys {
		rel := strings.TrimPrefix(k, srcKey)
		if rel == "" {
			continue // the folder marker itself, already created above
		}
		if err := copyMoveOne(ctx, src, k, dst, dstKey+rel, move); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func copyMoveOne(ctx context.Context, src provider.BucketRoute, srcKey string, dst provider.BucketRoute, dstKey string, move bool) error {
	if move {
		_, err := src.Provider.Move(ctx, src.Name, srcKey, dst.Name, dstKey)
		return err
	}
	_, err := src.Provider.Copy(ctx, src.Name, srcKey, dst.Name, dstKey)
	return err
}

// createFolder implements PUT /api/v1/folders/... by materializing a
// zero-byte folder marker. Cloud OSS stores are key-value; folders only
// exist as markers, which is also how directory views are computed.
func (s *Server) createFolder(w http.ResponseWriter, r *http.Request) {
	route, ok := s.pathRoute(w, r)
	if !ok {
		return
	}
	if !s.requirePerm(w, r, appkey.PermWrite, r.PathValue("provider"), r.PathValue("bucket")) {
		return
	}
	bucket := r.PathValue("bucket")
	key := r.PathValue("key")
	if key == "" || key == "/" || !strings.HasSuffix(key, "/") {
		writeError(w, http.StatusBadRequest, "folder key must be a non-empty path ending with '/'")
		return
	}
	info, err := createFolder(r.Context(), route.Provider, bucket, key)
	if err != nil {
		writeProviderError(w, err)
		return
	}
	writeObject(w, info)
}

func createFolder(ctx context.Context, p provider.Provider, bucket, key string) (*provider.ObjectInfo, error) {
	return p.Put(ctx, bucket, key, strings.NewReader(""), 0, provider.PutOptions{MimeType: "application/x-directory"})
}

// deleteFolder removes every object under a folder prefix by listing it
// recursively and deleting the objects page by page.
func (s *Server) deleteFolder(r *http.Request, route provider.BucketRoute, bucket, folder string) (int, error) {
	deleted := 0
	marker := ""
	for {
		res, err := route.Provider.List(r.Context(), bucket, provider.ListOptions{
			Prefix: folder,
			Marker: marker,
			Limit:  1000,
		})
		if err != nil {
			return deleted, err
		}
		for i := range res.Items {
			if err := route.Provider.Delete(r.Context(), bucket, res.Items[i].Key); err != nil {
				return deleted, err
			}
			deleted++
		}
		if res.Marker == "" {
			return deleted, nil
		}
		marker = res.Marker
	}
}

func (s *Server) statFile(w http.ResponseWriter, r *http.Request) {
	route, ok := s.pathRoute(w, r)
	if !ok {
		return
	}
	if !s.requirePerm(w, r, appkey.PermRead, r.PathValue("provider"), r.PathValue("bucket")) {
		return
	}
	bucket := r.PathValue("bucket")
	key := r.PathValue("key")
	info, err := route.Provider.Stat(r.Context(), bucket, key)
	if err != nil {
		writeProviderError(w, err)
		return
	}
	writeObject(w, info)
}

// mintURL issues a gateway-signed download URL for a file. The URL is
// bound to the resource path and expires after the requested TTL.
func (s *Server) mintURL(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.pathRoute(w, r); !ok {
		return
	}
	if !s.requirePerm(w, r, appkey.PermRead, r.PathValue("provider"), r.PathValue("bucket")) {
		return
	}
	providerName := r.PathValue("provider")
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
	resource := "/api/v1/files/" + providerName + "/" + bucket + "/" + key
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
		Path:     "/api/v1/files/" + providerName + "/" + bucket + "/" + key,
		RawQuery: query.Encode(),
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"url":        u.String(),
		"resource":   resource,
		"expires_at": exp.UTC().Format(time.RFC3339),
	})
}

// download redirects a signed request to a short-lived provider URL.
// The gateway signature is verified by middleware before this runs.
func (s *Server) download(w http.ResponseWriter, r *http.Request) {
	route, ok := s.pathRoute(w, r)
	if !ok {
		return
	}
	bucket := r.PathValue("bucket")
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
// provider endpoint is not reachable from the client).
func (s *Server) relayFile(w http.ResponseWriter, r *http.Request) {
	route, ok := s.pathRoute(w, r)
	if !ok {
		return
	}
	if !s.requirePerm(w, r, appkey.PermRead, r.PathValue("provider"), r.PathValue("bucket")) {
		return
	}
	bucket := r.PathValue("bucket")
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

// parseRange parses a single "bytes=start-end" or suffix "-N" range.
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
	providerName, bucket, ok := parseBucketID(req.Bucket)
	if !ok {
		writeError(w, http.StatusBadRequest, "bucket must be in 'provider/bucket' form")
		return
	}
	if !s.requirePerm(w, r, appkey.PermWrite, providerName, bucket) {
		return
	}
	route, ok := s.route(w, providerName, bucket)
	if !ok {
		return
	}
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

// putOptionsFromHeaders reads content type and x-fs-meta-* headers.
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

// writeProviderError maps provider sentinel errors to HTTP statuses.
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
