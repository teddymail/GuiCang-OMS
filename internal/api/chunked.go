package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"fileservice/internal/appkey"
	"fileservice/internal/provider"
	"fileservice/internal/upload"
)

type sessionResponse struct {
	ID          string            `json:"id"`
	Bucket      string            `json:"bucket"`
	Key         string            `json:"key"`
	TotalSize   int64             `json:"total_size"`
	ChunkSize   int64             `json:"chunk_size"`
	TotalChunks int               `json:"total_chunks"`
	MimeType    string            `json:"mime_type,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
	StorageType string            `json:"storage_type,omitempty"`
	CreatedAt   time.Time         `json:"created_at"`
	UpdatedAt   time.Time         `json:"updated_at"`
	Uploaded    []upload.Part     `json:"uploaded"`
	Missing     []int             `json:"missing"`
}

func toSessionResponse(s *upload.Session) sessionResponse {
	return sessionResponse{
		ID:          s.ID,
		Bucket:      s.Bucket,
		Key:         s.Key,
		TotalSize:   s.TotalSize,
		ChunkSize:   s.ChunkSize,
		TotalChunks: s.TotalChunks,
		MimeType:    s.MimeType,
		Metadata:    s.Metadata,
		StorageType: s.StorageType,
		CreatedAt:   s.CreatedAt,
		UpdatedAt:   s.Updated(),
		Uploaded:    s.UploadedParts(),
		Missing:     s.Missing(),
	}
}

// requireStore rejects requests when resumable uploads are disabled.
func (s *Server) requireStore(w http.ResponseWriter) bool {
	if s.store == nil {
		writeError(w, http.StatusNotImplemented, "resumable uploads are not enabled")
		return false
	}
	return true
}

// createSession starts a resumable multipart upload.
func (s *Server) createSession(w http.ResponseWriter, r *http.Request) {
	if !s.requireStore(w) {
		return
	}
	var req struct {
		Bucket      string            `json:"bucket"`
		Key         string            `json:"key"`
		TotalSize   int64             `json:"total_size"`
		ChunkSize   int64             `json:"chunk_size"`
		MimeType    string            `json:"mime_type"`
		Metadata    map[string]string `json:"metadata"`
		StorageType string            `json:"storage_type"`
		// SessionID resumes an existing session (断点续传): when set and
		// still present with the same bucket/key, it is returned instead
		// of creating a new one.
		SessionID string `json:"session_id"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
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
	if _, ok := s.route(w, providerName, bucket); !ok {
		return
	}
	if req.SessionID != "" {
		if old, err := s.store.Get(req.SessionID); err == nil &&
			old.Bucket == req.Bucket && old.Key == req.Key && old.TotalSize == req.TotalSize {
			writeJSON(w, http.StatusOK, toSessionResponse(old))
			return
		}
	}
	sess, err := s.store.Create(r.Context(), req.Bucket, req.Key, req.TotalSize, req.ChunkSize, req.MimeType, req.Metadata, req.StorageType)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, toSessionResponse(sess))
}

// getSession reports upload progress so a client can resume after an
// interruption by uploading only the missing chunks.
func (s *Server) getSession(w http.ResponseWriter, r *http.Request) {
	if !s.requireStore(w) {
		return
	}
	sess, err := s.store.Get(r.PathValue("id"))
	if err != nil {
		writeProviderError(w, err)
		return
	}
	if !s.requireSessionBucket(w, r, sess.Bucket) {
		return
	}
	writeJSON(w, http.StatusOK, toSessionResponse(sess))
}

// uploadChunk stores one chunk of a session.
func (s *Server) uploadChunk(w http.ResponseWriter, r *http.Request) {
	if !s.requireStore(w) {
		return
	}
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil || index < 0 {
		writeError(w, http.StatusBadRequest, "invalid chunk index")
		return
	}
	sess, err := s.store.Get(r.PathValue("id"))
	if err != nil {
		writeProviderError(w, err)
		return
	}
	if !s.requireSessionBucket(w, r, sess.Bucket) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, sess.ChunkSize+1)
	part, err := s.store.UploadChunk(r.Context(), sess.ID, index, r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"index":    part.Index,
		"size":     part.Size,
		"sha256":   part.SHA256,
		"uploaded": sess.UploadedParts(),
		"missing":  sess.Missing(),
	})
}

// completeSession assembles all chunks and uploads the object to the
// provider. On failure the session is kept so the client can retry.
func (s *Server) completeSession(w http.ResponseWriter, r *http.Request) {
	if !s.requireStore(w) {
		return
	}
	sess, err := s.store.Get(r.PathValue("id"))
	if err != nil {
		writeProviderError(w, err)
		return
	}
	providerName, bucket, ok := parseBucketID(sess.Bucket)
	if !ok {
		writeError(w, http.StatusBadRequest, "session bucket must be in 'provider/bucket' form")
		return
	}
	if !s.requirePerm(w, r, appkey.PermWrite, providerName, bucket) {
		return
	}
	route, ok := s.route(w, providerName, bucket)
	if !ok {
		return
	}
	reader, size, err := s.store.Complete(sess.ID)
	if err != nil {
		writeProviderError(w, err)
		return
	}
	defer reader.Close()
	info, err := route.Provider.Put(r.Context(), bucket, sess.Key, reader, size, provider.PutOptions{
		MimeType:    sess.MimeType,
		Metadata:    sess.Metadata,
		StorageType: sess.StorageType,
	})
	if err != nil {
		writeProviderError(w, err)
		return
	}
	_ = s.store.Delete(sess.ID)
	writeObject(w, info)
}

// abortSession discards an in-progress upload.
func (s *Server) abortSession(w http.ResponseWriter, r *http.Request) {
	if !s.requireStore(w) {
		return
	}
	if sess, err := s.store.Get(r.PathValue("id")); err == nil {
		if !s.requireSessionBucket(w, r, sess.Bucket) {
			return
		}
	}
	err := s.store.Delete(r.PathValue("id"))
	if err != nil && !errors.Is(err, upload.ErrNotFound) {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// requireSessionBucket checks write permission for a session's
// "provider/bucket" identifier.
func (s *Server) requireSessionBucket(w http.ResponseWriter, r *http.Request, bucketID string) bool {
	providerName, bucket, ok := parseBucketID(bucketID)
	if !ok {
		writeError(w, http.StatusBadRequest, "session bucket must be in 'provider/bucket' form")
		return false
	}
	return s.requirePerm(w, r, appkey.PermWrite, providerName, bucket)
}
