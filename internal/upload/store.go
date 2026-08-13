// Package upload implements resumable, multipart upload sessions. Each
// session stores its chunks as files on local disk so an interrupted
// upload can be resumed later (even after a gateway restart) by asking
// the session which chunks are still missing.
package upload

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultChunkSize is used when the client does not specify one.
	DefaultChunkSize = 8 << 20 // 8 MiB
	// MinChunkSize / MaxChunkSize bound the accepted chunk size.
	MinChunkSize = 1 << 20   // 1 MiB
	MaxChunkSize = 512 << 20 // 512 MiB
)

// Errors returned by the store.
var (
	ErrNotFound    = errors.New("upload session not found")
	ErrNotComplete = errors.New("upload session is not complete")
)

// Part describes one stored chunk.
type Part struct {
	Index  int    `json:"index"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256,omitempty"`
}

// Session describes an in-progress multipart upload.
type Session struct {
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
	Uploaded    []Part            `json:"uploaded"`

	// mu guards parts / Uploaded / UpdatedAt. Concurrent chunk uploads
	// to the same session race on these fields without it.
	mu    sync.RWMutex
	parts map[int]Part // in-memory mirror, rebuilt from disk on load
}

// Missing returns the chunk indexes that still need uploading.
func (s *Session) Missing() []int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.missingLocked()
}

// missingLocked is Missing without locking; the caller must hold s.mu.
func (s *Session) missingLocked() []int {
	var missing []int
	for i := 0; i < s.TotalChunks; i++ {
		if _, ok := s.parts[i]; !ok {
			missing = append(missing, i)
		}
	}
	return missing
}

// UploadedParts returns a snapshot of the uploaded chunks.
func (s *Session) UploadedParts() []Part {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return sessionParts(s)
}

// Updated returns the last modification time (locked).
func (s *Session) Updated() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.UpdatedAt
}

// Store keeps upload sessions on disk under a single root directory.
// A session lives in <dir>/<session-id>/ and is safe for concurrent use.
type Store struct {
	dir      string
	mu       sync.Mutex
	sessions map[string]*Session
}

// New creates a Store rooted at dir, recovering any sessions left behind
// by a previous run.
func New(dir string) (*Store, error) {
	if dir == "" {
		dir = "data/upload"
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("upload: create dir: %w", err)
	}
	s := &Store{dir: dir, sessions: make(map[string]*Session)}
	if err := s.recover(); err != nil {
		return nil, err
	}
	return s, nil
}

// Create starts a new upload session.
func (s *Store) Create(ctx context.Context, bucket, key string, totalSize, chunkSize int64, mimeType string, metadata map[string]string, storageType string) (*Session, error) {
	if bucket == "" || key == "" {
		return nil, errors.New("bucket and key are required")
	}
	if totalSize < 0 {
		return nil, errors.New("total_size must be >= 0")
	}
	if chunkSize <= 0 {
		chunkSize = DefaultChunkSize
	}
	if chunkSize < MinChunkSize || chunkSize > MaxChunkSize {
		return nil, fmt.Errorf("chunk_size must be between %d and %d bytes", MinChunkSize, MaxChunkSize)
	}
	totalChunks := 1
	if totalSize > 0 {
		totalChunks = int((totalSize + chunkSize - 1) / chunkSize)
	}
	id, err := newSessionID()
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	sess := &Session{
		ID:          id,
		Bucket:      bucket,
		Key:         key,
		TotalSize:   totalSize,
		ChunkSize:   chunkSize,
		TotalChunks: totalChunks,
		MimeType:    mimeType,
		Metadata:    metadata,
		StorageType: storageType,
		CreatedAt:   now,
		UpdatedAt:   now,
		parts:       make(map[int]Part, totalChunks),
	}
	if err := os.MkdirAll(filepath.Join(s.dir, id, "parts"), 0o755); err != nil {
		return nil, fmt.Errorf("upload: create session dir: %w", err)
	}
	if err := s.persist(sess); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.sessions[id] = sess
	s.mu.Unlock()
	return sess, nil
}

// UploadChunk stores one chunk. Chunks with the same index are
// idempotent: re-uploading an existing index replaces the previous part.
func (s *Store) UploadChunk(ctx context.Context, id string, index int, r io.Reader) (Part, error) {
	sess, err := s.get(id)
	if err != nil {
		return Part{}, err
	}
	if index < 0 || index >= sess.TotalChunks {
		return Part{}, fmt.Errorf("chunk index %d out of range [0,%d)", index, sess.TotalChunks)
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	dir := filepath.Join(s.dir, id, "parts")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Part{}, err
	}
	tmp, err := os.CreateTemp(dir, ".part-*")
	if err != nil {
		return Part{}, fmt.Errorf("upload: create temp part: %w", err)
	}
	tmpName := tmp.Name()
	hasher := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(r, sess.ChunkSize+1))
	if err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return Part{}, fmt.Errorf("upload: write chunk %d: %w", index, err)
	}
	if n > sess.ChunkSize {
		tmp.Close()
		os.Remove(tmpName)
		return Part{}, fmt.Errorf("upload: chunk %d exceeds chunk_size %d", index, sess.ChunkSize)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return Part{}, fmt.Errorf("upload: sync chunk %d: %w", index, err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return Part{}, err
	}
	final := filepath.Join(dir, partName(index))
	if err := os.Rename(tmpName, final); err != nil {
		os.Remove(tmpName)
		return Part{}, fmt.Errorf("upload: finalize chunk %d: %w", index, err)
	}
	part := Part{Index: index, Size: n, SHA256: hex.EncodeToString(hasher.Sum(nil))}

	sess.parts[index] = part
	sess.Uploaded = sessionParts(sess)
	sess.UpdatedAt = time.Now().UTC()
	if err := s.persist(sess); err != nil {
		return Part{}, err
	}
	return part, nil
}

// Get returns a session's current status, including which chunks have
// already been uploaded (used by clients to resume an upload).
func (s *Store) Get(id string) (*Session, error) {
	return s.get(id)
}

// Complete verifies that every chunk is present and returns a reader
// over the assembled file plus its total size. The caller must close the
// reader when done.
func (s *Store) Complete(id string) (io.ReadCloser, int64, error) {
	sess, err := s.get(id)
	if err != nil {
		return nil, 0, err
	}
	sess.mu.RLock()
	missing := sess.missingLocked()
	if len(missing) > 0 {
		sess.mu.RUnlock()
		return nil, 0, fmt.Errorf("%w: missing chunks %v", ErrNotComplete, missing)
	}
	var total int64
	files := make([]*os.File, 0, len(sess.parts))
	for i := 0; i < sess.TotalChunks; i++ {
		f, err := os.Open(filepath.Join(s.dir, id, "parts", partName(i)))
		if err != nil {
			sess.mu.RUnlock()
			closeAll(files)
			return nil, 0, fmt.Errorf("upload: open chunk %d: %w", i, err)
		}
		st, err := f.Stat()
		if err != nil {
			f.Close()
			sess.mu.RUnlock()
			closeAll(files)
			return nil, 0, err
		}
		total += st.Size()
		files = append(files, f)
	}
	sess.mu.RUnlock()
	if total != sess.TotalSize {
		closeAll(files)
		return nil, 0, fmt.Errorf("upload: assembled size %d does not match total_size %d", total, sess.TotalSize)
	}
	return &joinedReader{files: files}, total, nil
}

// Delete removes a session and all of its chunks.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	delete(s.sessions, id)
	s.mu.Unlock()
	return os.RemoveAll(filepath.Join(s.dir, id))
}

// Janitor periodically removes sessions that have been idle for ttl.
func (s *Store) Janitor(ctx context.Context, ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.mu.Lock()
			now := time.Now()
			for id, sess := range s.sessions {
				sess.mu.RLock()
				idle := now.Sub(sess.UpdatedAt) > ttl
				sess.mu.RUnlock()
				if idle {
					delete(s.sessions, id)
					_ = os.RemoveAll(filepath.Join(s.dir, id))
				}
			}
			s.mu.Unlock()
		}
	}
}

func (s *Store) get(id string) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[id]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return sess, nil
}

func (s *Store) persist(sess *Session) error {
	sess.Uploaded = sessionParts(sess)
	data, err := json.MarshalIndent(sess, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(s.dir, sess.ID, ".meta.tmp")
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("upload: write meta: %w", err)
	}
	return os.Rename(tmp, filepath.Join(s.dir, sess.ID, "meta.json"))
}

// recover loads any sessions left on disk by a previous gateway run.
func (s *Store) recover() error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		id := e.Name()
		path := filepath.Join(s.dir, id, "meta.json")
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var sess Session
		if err := json.Unmarshal(data, &sess); err != nil {
			continue
		}
		sess.parts = make(map[int]Part, len(sess.Uploaded))
		for _, p := range sess.Uploaded {
			sess.parts[p.Index] = p
		}
		// Drop parts that were uploaded but not yet persisted.
		partsDir := filepath.Join(s.dir, id, "parts")
		if names, err := os.ReadDir(partsDir); err == nil {
			for _, n := range names {
				if n.IsDir() || strings.HasPrefix(n.Name(), ".") {
					continue
				}
				idx, err := strconv.Atoi(strings.TrimPrefix(n.Name(), "part-"))
				if err != nil {
					continue
				}
				if _, ok := sess.parts[idx]; !ok {
					if st, err := os.Stat(filepath.Join(partsDir, n.Name())); err == nil {
						sess.parts[idx] = Part{Index: idx, Size: st.Size()}
					}
				}
			}
		}
		sess.Uploaded = sessionParts(&sess)
		s.sessions[id] = &sess
	}
	return nil
}

func sessionParts(sess *Session) []Part {
	out := make([]Part, 0, len(sess.parts))
	for _, p := range sess.parts {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Index < out[j].Index })
	return out
}

func partName(index int) string { return fmt.Sprintf("part-%08d", index) }

func newSessionID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("upload: generate session id: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// joinedReader reads sequentially from a list of open files and closes
// them all when Close is called.
type joinedReader struct {
	files []*os.File
	cur   int
}

func (j *joinedReader) Read(p []byte) (int, error) {
	for j.cur < len(j.files) {
		n, err := j.files[j.cur].Read(p)
		if err == io.EOF {
			j.cur++
			continue
		}
		return n, err
	}
	return 0, io.EOF
}

func (j *joinedReader) Close() error {
	return closeAll(j.files)
}

func closeAll(files []*os.File) error {
	var first error
	for _, f := range files {
		if err := f.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}
