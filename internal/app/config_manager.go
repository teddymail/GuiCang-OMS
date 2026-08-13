package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sync"

	"fileservice/internal/config"
	"fileservice/internal/provider"
)

// ConfigManager owns the runtime provider/bucket configuration. Changes
// made from the admin console are applied to the registry immediately
// and persisted to disk so they survive restarts.
type ConfigManager struct {
	mu        sync.RWMutex
	registry  *provider.Registry
	path      string
	applied   config.DynamicConfig
	providers map[string]provider.Provider
}

// NewConfigManager loads the persisted dynamic configuration (if any),
// falling back to the YAML providers/buckets, and applies it to the
// registry.
func NewConfigManager(cfg *config.Config, registry *provider.Registry, path string) (*ConfigManager, error) {
	if path == "" {
		path = cfg.Server.ConfigStore
	}
	m := &ConfigManager{registry: registry, path: path}
	dc, err := loadDynamicConfig(path)
	if err != nil {
		return nil, err
	}
	if dc == nil {
		dc = &config.DynamicConfig{Providers: cfg.Providers, Buckets: cfg.Buckets}
	}
	if err := m.applyLocked(dc); err != nil {
		return nil, err
	}
	return m, nil
}

// Apply validates, applies and persists a new provider/bucket
// configuration. On validation failure the current configuration stays
// untouched.
func (m *ConfigManager) Apply(dc *config.DynamicConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.applyLocked(dc); err != nil {
		return err
	}
	return saveDynamicConfig(m.path, &m.applied)
}

// Snapshot returns the currently applied provider/bucket configuration.
func (m *ConfigManager) Snapshot() *config.DynamicConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cp := m.applied
	cp.Providers = maps.Clone(m.applied.Providers)
	return &cp
}

func (m *ConfigManager) applyLocked(dc *config.DynamicConfig) error {
	dc.Empty()
	if err := dc.Validate(); err != nil {
		return err
	}
	providers, err := buildProviders(dc.Providers)
	if err != nil {
		return err
	}
	if err := rebuildRegistry(m.registry, providers, dc.Buckets); err != nil {
		return err
	}
	m.providers = providers
	m.applied = *dc
	return nil
}

func loadDynamicConfig(path string) (*config.DynamicConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read config store %s: %w", path, err)
	}
	var dc config.DynamicConfig
	if err := json.Unmarshal(data, &dc); err != nil {
		return nil, fmt.Errorf("parse config store %s: %w", path, err)
	}
	return &dc, nil
}

func saveDynamicConfig(path string, dc *config.DynamicConfig) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create config store dir: %w", err)
	}
	data, err := json.MarshalIndent(dc, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("write config store: %w", err)
	}
	return os.Rename(tmp, path)
}
