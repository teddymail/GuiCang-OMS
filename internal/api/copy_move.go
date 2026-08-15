package api

// 复制与移动：单对象与文件夹递归，支持跨 bucket。

import (
	"context"
	"net/http"
	"strings"

	"fileservice/internal/appkey"
	"fileservice/internal/provider"
)

type objectRef struct {
	Bucket string `json:"bucket"`
	Key    string `json:"key"`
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

func (s *Server) copyMoveHandler(w http.ResponseWriter, r *http.Request, move bool) {
	var req copyMoveRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Src.Bucket == "" || req.Src.Key == "" || req.Dst.Bucket == "" || req.Dst.Key == "" {
		writeError(w, http.StatusBadRequest, "src and dst must each have bucket and key")
		return
	}
	if !s.requirePerm(w, r, appkey.PermManage, req.Src.Bucket) ||
		!s.requirePerm(w, r, appkey.PermManage, req.Dst.Bucket) {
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
	src, ok := s.route(w, req.Src.Bucket)
	if !ok {
		return
	}
	dst, ok := s.route(w, req.Dst.Bucket)
	if !ok {
		return
	}
	if move && strings.HasSuffix(req.Src.Key, "/") &&
		req.Src.Bucket == req.Dst.Bucket &&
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
		res, err := src.Provider.List(ctx, src.Remote(), provider.ListOptions{Prefix: srcKey, Marker: marker, Limit: 1000})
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
	if _, err := createFolder(ctx, dst.Provider, dst.Remote(), dstKey); err != nil {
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
		_, err := src.Provider.Move(ctx, src.Remote(), srcKey, dst.Remote(), dstKey)
		return err
	}
	_, err := src.Provider.Copy(ctx, src.Remote(), srcKey, dst.Remote(), dstKey)
	return err
}

// createFolder implements PUT /api/v1/folders/... by materializing a
// zero-byte folder marker. Cloud OSS stores are key-value; folders only
