package provider

import (
	"fmt"
	"sort"
	"sync"
)

// BucketRoute binds a unique system bucket name to the provider instance
// serving it plus the download domain and privacy policy of that bucket.
//
// The system bucket name (Name) is what API clients see; it must be
// globally unique across all providers. RemoteName is the real bucket
// name at the cloud provider, which may differ (e.g. "qiniu-agent-resume"
// -> "agent-resume") when the admin uses the provider prefix convention.
type BucketRoute struct {
	// Name is the system-wide unique bucket name used by the API.
	Name string
	// ProviderName is the provider instance name from configuration,
	// e.g. "qiniu". It is internal plumbing: API clients never see it.
	ProviderName string
	// RemoteName is the real bucket name at the cloud provider. Empty
	// means Name is also the remote name.
	RemoteName string
	Provider   Provider
	Domain     string // optional public download domain (used for URL signing)
	Private    bool   // sign upstream download URLs with a deadline
	// AllowedReferers optionally restricts hotlinking for public buckets.
	// Patterns are hostnames; a leading "*." also matches subdomains.
	AllowedReferers []string
}

// Remote returns the remote bucket name to use in provider calls.
func (r BucketRoute) Remote() string {
	if r.RemoteName != "" {
		return r.RemoteName
	}
	return r.Name
}

// Registry resolves unique bucket names to provider instances. Bucket
// names are globally unique across all providers (enforced by
// Register/Reset), so callers only ever need the bucket name; the
// provider is resolved internally.
type Registry struct {
	mu        sync.RWMutex
	buckets   map[string]BucketRoute // unique bucket name -> route
	providers map[string]Provider
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{
		buckets:   make(map[string]BucketRoute),
		providers: make(map[string]Provider),
	}
}

// Register binds a bucket to a provider.
func (r *Registry) Register(route BucketRoute) error {
	if route.Name == "" {
		return fmt.Errorf("bucket name must not be empty")
	}
	if route.Provider == nil {
		return fmt.Errorf("bucket %q has no provider", route.Name)
	}
	if route.ProviderName == "" {
		return fmt.Errorf("bucket %q has no provider name", route.Name)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing, ok := r.buckets[route.Name]; ok {
		return fmt.Errorf("bucket name %q is already bound to provider %q", route.Name, existing.ProviderName)
	}
	r.buckets[route.Name] = route
	if _, ok := r.providers[route.ProviderName]; !ok {
		r.providers[route.ProviderName] = route.Provider
	}
	return nil
}

// Reset replaces the whole routing table atomically. It is used by the
// admin console when providers/buckets are reconfigured at runtime.
func (r *Registry) Reset(routes []BucketRoute) error {
	for i := range routes {
		if routes[i].Name == "" {
			return fmt.Errorf("bucket name must not be empty")
		}
		if routes[i].Provider == nil {
			return fmt.Errorf("bucket %q has no provider", routes[i].Name)
		}
		if routes[i].ProviderName == "" {
			return fmt.Errorf("bucket %q has no provider name", routes[i].Name)
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	next := make(map[string]BucketRoute, len(routes))
	providers := make(map[string]Provider, len(routes))
	for _, rt := range routes {
		if existing, ok := next[rt.Name]; ok {
			return fmt.Errorf("bucket name %q is already bound to provider %q", rt.Name, existing.ProviderName)
		}
		next[rt.Name] = rt
		if _, ok := providers[rt.ProviderName]; !ok {
			providers[rt.ProviderName] = rt.Provider
		}
	}
	r.buckets = next
	r.providers = providers
	return nil
}

// Bucket returns the route for a unique bucket name.
func (r *Registry) Bucket(name string) (BucketRoute, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	route, ok := r.buckets[name]
	return route, ok
}

// Provider returns the provider instance registered under name. It is
// used for account-level operations (bucket listing) that are not tied
// to a specific bucket route.
func (r *Registry) Provider(name string) (Provider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[name]
	return p, ok
}

// HasProvider reports whether a provider instance is registered under
// name (even when it has no bucket routes yet).
func (r *Registry) HasProvider(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.providers[name]
	return ok
}

// RegisterProvider binds a provider instance that has no bucket routes
// (e.g. freshly added from the admin console). Bucket routes still drive
// file operations; this only makes account-level operations possible.
func (r *Registry) RegisterProvider(name string, p Provider) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p == nil {
		return
	}
	r.providers[name] = p
}

// Buckets returns all registered routes sorted by bucket name.
func (r *Registry) Buckets() []BucketRoute {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]BucketRoute, 0, len(r.buckets))
	for _, route := range r.buckets {
		out = append(out, route)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
