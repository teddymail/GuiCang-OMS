// Package app assembles the configuration, providers, upload store and
// HTTP gateway into a runnable service.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"fileservice/internal/api"
	"fileservice/internal/appkey"
	"fileservice/internal/config"
	"fileservice/internal/provider"
	"fileservice/internal/provider/aliyun"
	"fileservice/internal/provider/memory"
	"fileservice/internal/provider/qiniu"
	"fileservice/internal/provider/tencent"
	"fileservice/internal/upload"
)

// insecureAppSecrets are well-known default values that must never be
// used outside local development: the admin console's built-in app key
// (full file API access) and every signed download URL are derived from
// auth.app_secret, so a predictable value lets anyone on the network
// call the file APIs as admin.
var insecureAppSecrets = map[string]bool{
	"change-me-app-secret":     true,
	"dev-app-secret-change-me": true,
	"dev-only-change-me":       true,
	"demo-app-secret":          true,
}

// buildProviders constructs provider instances from their configs.
func buildProviders(pcs map[string]config.ProviderConfig) (map[string]provider.Provider, error) {
	providers := make(map[string]provider.Provider, len(pcs))
	for name, pc := range pcs {
		var (
			p   provider.Provider
			err error
		)
		switch pc.Type {
		case qiniu.Name:
			p, err = qiniu.New(qiniu.Options{
				AccessKey: pc.AccessKey,
				SecretKey: pc.SecretKey,
				RegionID:  pc.RegionID,
				UseHTTPS:  pc.UseHTTPS,
				Internal:  pc.Internal,
			})
		case aliyun.Name:
			p, err = aliyun.New(aliyun.Options{
				AccessKey:    pc.AccessKey,
				SecretKey:    pc.SecretKey,
				RegionID:     pc.RegionID,
				UseHTTPS:     pc.UseHTTPS,
				Endpoint:     pc.Endpoint,
				CustomDomain: pc.CustomDomain,
				Internal:     pc.Internal,
			})
		case tencent.Name:
			secretID := pc.SecretID
			if secretID == "" {
				secretID = pc.AccessKey
			}
			p, err = tencent.New(tencent.Options{
				SecretID:     secretID,
				SecretKey:    pc.SecretKey,
				Region:       pc.RegionID,
				UseHTTPS:     pc.UseHTTPS,
				Endpoint:     pc.Endpoint,
				CustomDomain: pc.CustomDomain,
				Internal:     pc.Internal,
			})
		case memory.Name:
			p = memory.New()
		default:
			err = fmt.Errorf("unknown provider type %q", pc.Type)
		}
		if err != nil {
			return nil, fmt.Errorf("provider %q: %w", name, err)
		}
		providers[name] = p
	}
	return providers, nil
}

// buildRoutes binds every bucket to its provider and returns the
// routing table for the registry.
func buildRoutes(providers map[string]provider.Provider, buckets []config.BucketConfig) ([]provider.BucketRoute, error) {
	routes := make([]provider.BucketRoute, 0, len(buckets))
	for _, b := range buckets {
		prov, ok := providers[b.Provider]
		if !ok {
			return nil, fmt.Errorf("bucket %q: provider %q is not defined", b.Name, b.Provider)
		}
		remote := b.RemoteName
		if remote == "" {
			remote = b.Name
		}
		routes = append(routes, provider.BucketRoute{
			ProviderName:    b.Provider,
			Name:            b.Name,
			RemoteName:      b.RemoteName,
			Provider:        prov,
			Domain:          b.Domain,
			Private:         b.IsPrivate(),
			AllowedReferers: b.AllowedReferers,
		})
		if b.Domain != "" {
			if d, ok := prov.(provider.BucketDomainer); ok {
				d.SetBucketDomain(remote, b.Domain)
			}
		}
	}
	return routes, nil
}

// BuildRegistry constructs the provider instances declared in cfg and
// binds every configured bucket to its provider.
func BuildRegistry(cfg *config.Config) (*provider.Registry, error) {
	providers, err := buildProviders(cfg.Providers)
	if err != nil {
		return nil, err
	}
	registry := provider.NewRegistry()
	if err := rebuildRegistry(registry, providers, cfg.Buckets); err != nil {
		return nil, err
	}
	return registry, nil
}

// rebuildRegistry validates the bucket routes and atomically swaps the
// registry's routing table. Providers without bucket routes are still
// registered so account-level operations (bucket listing) work.
func rebuildRegistry(registry *provider.Registry, providers map[string]provider.Provider, buckets []config.BucketConfig) error {
	routes, err := buildRoutes(providers, buckets)
	if err != nil {
		return err
	}
	if err := registry.Reset(routes); err != nil {
		return err
	}
	for name, p := range providers {
		if !registry.HasProvider(name) {
			registry.RegisterProvider(name, p)
		}
	}
	return nil
}

// Run starts the HTTP gateway and blocks until ctx is cancelled or the
// server fails, then shuts down gracefully.
func Run(ctx context.Context, cfg *config.Config) error {
	registry, err := BuildRegistry(cfg)
	if err != nil {
		return err
	}
	store, err := upload.New(cfg.Server.UploadDir)
	if err != nil {
		return err
	}
	cm, err := NewConfigManager(cfg, registry, "")
	if err != nil {
		return fmt.Errorf("config manager: %w", err)
	}
	keys, err := appkey.NewStore(cfg.Server.KeysStore)
	if err != nil {
		return fmt.Errorf("app keys store: %w", err)
	}
	if insecureAppSecrets[cfg.Auth.AppSecret] {
		slog.Warn("auth.app_secret is a well-known default; anyone on the network can derive the admin file key. Set FILESERVICE_APP_SECRET to a random value before deploying")
	}
	srv := api.New(cfg, registry, store, nil, cm, keys)

	httpServer := &http.Server{
		Addr:         cfg.Server.Addr,
		Handler:      srv.Handler(),
		ReadTimeout:  cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout,
		IdleTimeout:  cfg.Server.IdleTimeout,
	}

	go store.Janitor(ctx, cfg.Server.SessionTTL)

	slog.Info("guicang-oms started",
		"addr", cfg.Server.Addr,
		"buckets", len(cfg.Buckets),
		"upload_dir", cfg.Server.UploadDir,
		"keys_store", cfg.Server.KeysStore,
	)
	errCh := make(chan error, 1)
	go func() { errCh <- httpServer.ListenAndServe() }()

	select {
	case <-ctx.Done():
		slog.Info("shutting down")
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return httpServer.Shutdown(shutdownCtx)
}
