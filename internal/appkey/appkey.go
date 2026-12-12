// Package appkey implements scoped access keys for external services.
// Each key is bound to one or more buckets with a permission set
// (read / write / delete / manage); clients authenticate by sending
// the plaintext secret as "Authorization: Bearer <secret>".
package appkey

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Permission names granted per bucket.
const (
	PermRead   = "read"   // 列表 / 元数据 / 下载 / 签名链接
	PermWrite  = "write"  // 上传 / 建文件夹 / 直传凭证 / 分片会话
	PermDelete = "delete" // 删除文件
	PermManage = "manage" // 复制 / 移动，且包含以上全部权限
)

// AllPerms lists every known permission.
var AllPerms = []string{PermRead, PermWrite, PermDelete, PermManage}

// ValidPerm reports whether p is a known permission name.
func ValidPerm(p string) bool {
	for _, x := range AllPerms {
		if p == x {
			return true
		}
	}
	return false
}

// BucketPerm grants a permission set on one bucket (the system-wide
// unique bucket name; the provider is resolved internally).
type BucketPerm struct {
	Bucket string   `json:"bucket"`
	Perms  []string `json:"perms"`
}

// Key is a persisted access key. SecretHash remains the authentication
// source; Secret is retained so administrators can recover a key they
// issued. The key file must stay private (0600) because it now contains
// recoverable bearer credentials.
type Key struct {
	ID         string       `json:"id"`
	Name       string       `json:"name"`
	SecretHash string       `json:"secret_hash"`
	Secret     string       `json:"secret,omitempty"`
	Enabled    bool         `json:"enabled"`
	Buckets    []BucketPerm `json:"buckets"`
	ExpiresAt  *time.Time   `json:"expires_at,omitempty"`
	CreatedAt  time.Time    `json:"created_at"`
	UpdatedAt  time.Time    `json:"updated_at"`
}

// HasRecoverableSecret reports whether the stored plaintext secret is
// present and consistent with the authentication hash.
func (k *Key) HasRecoverableSecret() bool {
	return k != nil && k.Secret != "" && HashSecret(k.Secret) == k.SecretHash
}

// Allows reports whether the key grants perm on the given bucket.
// manage implies every other permission; disabled and expired keys
// deny everything.
func (k *Key) Allows(perm, bucket string) bool {
	if k == nil || !k.Enabled {
		return false
	}
	if k.ExpiresAt != nil && time.Now().After(*k.ExpiresAt) {
		return false
	}
	for _, bp := range k.Buckets {
		if bp.Bucket != bucket {
			continue
		}
		for _, p := range bp.Perms {
			if p == PermManage || p == perm {
				return true
			}
		}
	}
	return false
}

// Store persists keys to a JSON file on disk.
type Store struct {
	mu     sync.RWMutex
	path   string
	keys   map[string]*Key
	byHash map[string]string // secret hash -> key ID
}

// NewStore loads the key file at path (created lazily on first save).
func NewStore(path string) (*Store, error) {
	s := &Store{
		path:   path,
		keys:   make(map[string]*Key),
		byHash: make(map[string]string),
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) load() error {
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var list []*Key
	if err := json.Unmarshal(data, &list); err != nil {
		return err
	}
	// Existing installations may have created this file with a more
	// permissive mode. Tighten it before accepting any secrets.
	if err := os.Chmod(s.path, 0o600); err != nil {
		return err
	}
	for _, k := range list {
		s.keys[k.ID] = k
		if k.SecretHash != "" {
			s.byHash[k.SecretHash] = k.ID
		}
	}
	return nil
}

// Save writes the current key set to disk with 0600 permissions.
func (s *Store) Save() error {
	// Keep mutations out until the snapshot is fully written. Otherwise a
	// concurrent create could be overwritten by an older in-flight save.
	s.mu.RLock()
	defer s.mu.RUnlock()
	list := make([]*Key, 0, len(s.keys))
	for _, k := range s.keys {
		list = append(list, cloneKey(k))
	}
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt.After(list[j].CreatedAt) })
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(s.path, data, 0o600); err != nil {
		return err
	}
	// WriteFile does not tighten permissions on an existing file.
	return os.Chmod(s.path, 0o600)
}

// List returns all keys, newest first.
func (s *Store) List() []*Key {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Key, 0, len(s.keys))
	for _, k := range s.keys {
		out = append(out, cloneKey(k))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

// Get returns the key with the given ID.
func (s *Store) Get(id string) (*Key, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	k, ok := s.keys[id]
	if !ok {
		return nil, false
	}
	return cloneKey(k), true
}

// GetBySecret finds a key by its plaintext secret.
func (s *Store) GetBySecret(secret string) (*Key, bool) {
	if secret == "" {
		return nil, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	id, ok := s.byHash[HashSecret(secret)]
	if !ok {
		return nil, false
	}
	return cloneKey(s.keys[id]), true
}

// Create inserts a new key.
func (s *Store) Create(k *Key) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.keys[k.ID]; exists {
		return errors.New("key already exists")
	}
	s.keys[k.ID] = cloneKey(k)
	s.byHash[k.SecretHash] = k.ID
	return nil
}

// Update replaces an existing key in place (ID, secret and CreatedAt
// are preserved by the caller).
func (s *Store) Update(k *Key) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.keys[k.ID]
	if !ok {
		return errors.New("key not found")
	}
	delete(s.byHash, old.SecretHash)
	s.keys[k.ID] = cloneKey(k)
	if k.SecretHash != "" {
		s.byHash[k.SecretHash] = k.ID
	}
	return nil
}

// Delete removes a key.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k, ok := s.keys[id]
	if !ok {
		return errors.New("key not found")
	}
	delete(s.keys, id)
	if k.SecretHash != "" {
		delete(s.byHash, k.SecretHash)
	}
	return nil
}

// NewID returns a random key ID ("ak_...").
func NewID() string {
	return "ak_" + randHex(16)
}

// NewSecret returns a random plaintext secret ("sk_...").
func NewSecret() string {
	return "sk_" + randHex(24)
}

// HashSecret returns the SHA-256 hex digest of a plaintext secret.
func HashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func cloneKey(k *Key) *Key {
	if k == nil {
		return nil
	}
	out := *k
	out.Buckets = make([]BucketPerm, len(k.Buckets))
	for i, bp := range k.Buckets {
		out.Buckets[i] = BucketPerm{
			Bucket: bp.Bucket,
			Perms:  append([]string(nil), bp.Perms...),
		}
	}
	if k.ExpiresAt != nil {
		expiresAt := *k.ExpiresAt
		out.ExpiresAt = &expiresAt
	}
	return &out
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand failure is unrecoverable
	}
	return hex.EncodeToString(b)
}
