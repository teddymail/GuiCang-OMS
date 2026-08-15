package api

// 对象与目录管理接口：bucket 列表、后台登录、文件列表 / 统计 / 删除、目录创建与递归删除。

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strconv"
	"strings"
	"time"

	"fileservice/internal/appkey"
	"fileservice/internal/auth"
	"fileservice/internal/provider"
)

// bucketItem is the shared bucket list entry. Perms is populated by
// GET /api/v1/my/buckets (接入密钥视角); the admin bucket list leaves it
// empty so the field is omitted.
type bucketItem struct {
	Name     string   `json:"name"`
	Provider string   `json:"provider"`
	Domain   string   `json:"domain,omitempty"`
	Private  bool     `json:"private"`
	Perms    []string `json:"perms,omitempty"`
}

// bucketItems renders routes as bucketItem list entries. perms maps a
// bucket name to the permissions to report (nil to omit the field).
func bucketItems(routes []provider.BucketRoute, perms map[string][]string) []bucketItem {
	out := make([]bucketItem, 0, len(routes))
	for _, rt := range routes {
		out = append(out, bucketItem{
			Name:     rt.Name,
			Provider: rt.ProviderName,
			Domain:   rt.Domain,
			Private:  rt.Private,
			Perms:    perms[rt.Name],
		})
	}
	return out
}

func (s *Server) listBuckets(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"buckets": bucketItems(s.registry.Buckets(), nil)})
}

// myBuckets implements GET /api/v1/my/buckets for 接入密钥 holders. It
// returns only the buckets the key is granted, with its per-bucket
// permissions, so external systems can discover what they can operate on
// without admin access. The admin console's built-in key sees all
// buckets with every permission.
func (s *Server) myBuckets(w http.ResponseWriter, r *http.Request) {
	p, _ := r.Context().Value(principalKey{}).(principal)
	if p.admin {
		routes := s.registry.Buckets()
		perms := make(map[string][]string, len(routes))
		for _, rt := range routes {
			perms[rt.Name] = appkey.AllPerms
		}
		writeJSON(w, http.StatusOK, map[string]any{"buckets": bucketItems(routes, perms)})
		return
	}
	perms := make(map[string][]string, len(p.key.Buckets))
	routes := make([]provider.BucketRoute, 0, len(p.key.Buckets))
	for _, bp := range p.key.Buckets {
		perms[bp.Bucket] = bp.Perms
		if rt, ok := s.registry.Bucket(bp.Bucket); ok {
			routes = append(routes, rt)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"buckets": bucketItems(routes, perms)})
}

// listProviderBuckets implements GET /api/v1/providers/{provider}/
// buckets. It enumerates the buckets on the provider's account so the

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
		"app_key":    auth.AdminAppKey(s.cfg.Auth.AppSecret),
		"expires_at": exp.UTC().Format(time.RFC3339),
	})
}

func (s *Server) listFiles(w http.ResponseWriter, r *http.Request) {
	route, ok := s.pathRoute(w, r)
	if !ok {
		return
	}
	if !s.requirePerm(w, r, appkey.PermRead, r.PathValue("bucket")) {
		return
	}
	bucket := route.Remote()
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

func (s *Server) deleteFile(w http.ResponseWriter, r *http.Request) {
	route, ok := s.pathRoute(w, r)
	if !ok {
		return
	}
	if !s.requirePerm(w, r, appkey.PermDelete, r.PathValue("bucket")) {
		return
	}
	bucket := route.Remote()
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
// path segments. The bucket is the system-wide unique name; the

func (s *Server) createFolder(w http.ResponseWriter, r *http.Request) {
	route, ok := s.pathRoute(w, r)
	if !ok {
		return
	}
	if !s.requirePerm(w, r, appkey.PermWrite, r.PathValue("bucket")) {
		return
	}
	bucket := route.Remote()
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
	if !s.requirePerm(w, r, appkey.PermRead, r.PathValue("bucket")) {
		return
	}
	bucket := route.Remote()
	key := r.PathValue("key")
	info, err := route.Provider.Stat(r.Context(), bucket, key)
	if err != nil {
		writeProviderError(w, err)
		return
	}
	writeObject(w, info)
}

// mintURL issues a gateway-signed download URL for a file. The URL is
