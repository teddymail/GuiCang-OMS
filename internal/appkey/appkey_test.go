package appkey

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStorePersistsRecoverableSecret(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "appkeys.json")
	store, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	secret := NewSecret()
	now := time.Now().UTC().Truncate(time.Second)
	key := &Key{
		ID:         NewID(),
		Name:       "persisted",
		SecretHash: HashSecret(secret),
		Secret:     secret,
		Enabled:    true,
		Buckets: []BucketPerm{{
			Bucket: "agent-resume",
			Perms:  []string{PermRead},
		}},
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := store.Create(key); err != nil {
		t.Fatal(err)
	}
	if got, ok := store.GetBySecret(secret); !ok || got.ID != key.ID {
		t.Fatal("new secret did not authenticate before persistence")
	}
	if err := store.Save(); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("file mode = %o, want 600", got)
	}

	reloaded, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := reloaded.GetBySecret(secret)
	if !ok {
		t.Fatal("reloaded store did not authenticate the secret")
	}
	if got.Secret != secret || !got.HasRecoverableSecret() {
		t.Fatalf("recoverable secret missing or inconsistent: %+v", got)
	}
}

func TestLegacyKeyWithoutPlaintextSecret(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "appkeys.json")
	secret := NewSecret()
	data := []byte(`[{
  "id": "ak_legacy",
  "name": "legacy",
  "secret_hash": "` + HashSecret(secret) + `",
  "enabled": true,
  "buckets": [{"bucket": "agent-resume", "perms": ["read"]}],
  "created_at": "2026-01-01T00:00:00Z",
  "updated_at": "2026-01-01T00:00:00Z"
}]`)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}

	store, err := NewStore(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("loaded key file mode = %o, want 600", got)
	}
	got, ok := store.GetBySecret(secret)
	if !ok {
		t.Fatal("legacy key hash must still authenticate")
	}
	if got.HasRecoverableSecret() {
		t.Fatal("legacy key unexpectedly reports a recoverable secret")
	}
}

func TestStoreReturnsCopies(t *testing.T) {
	t.Parallel()

	store, err := NewStore(filepath.Join(t.TempDir(), "appkeys.json"))
	if err != nil {
		t.Fatal(err)
	}
	secret := NewSecret()
	key := &Key{
		ID:         NewID(),
		Name:       "copy",
		SecretHash: HashSecret(secret),
		Secret:     secret,
		Enabled:    true,
		Buckets:    []BucketPerm{{Bucket: "demo", Perms: []string{PermRead}}},
		CreatedAt:  time.Now(),
	}
	if err := store.Create(key); err != nil {
		t.Fatal(err)
	}

	got, ok := store.Get(key.ID)
	if !ok {
		t.Fatal("created key not found")
	}
	got.Name = "mutated"
	got.Buckets[0].Perms[0] = PermWrite

	again, ok := store.Get(key.ID)
	if !ok {
		t.Fatal("created key not found")
	}
	if again.Name != "copy" || again.Buckets[0].Perms[0] != PermRead {
		t.Fatalf("store returned mutable internal data: %+v", again)
	}
}
