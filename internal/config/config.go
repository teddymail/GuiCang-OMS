// Package config loads the gateway configuration from a YAML file with
// optional environment overrides for secrets.
package config

import (
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config is the root configuration document.
type Config struct {
	Server    ServerConfig              `yaml:"server"`
	Auth      AuthConfig                `yaml:"auth"`
	Providers map[string]ProviderConfig `yaml:"providers"`
	Buckets   []BucketConfig            `yaml:"buckets"`
}

// ServerConfig tunes the HTTP server.
type ServerConfig struct {
	Addr         string        `yaml:"addr"`
	ReadTimeout  time.Duration `yaml:"read_timeout"`
	WriteTimeout time.Duration `yaml:"write_timeout"`
	IdleTimeout  time.Duration `yaml:"idle_timeout"`
	MaxBodyBytes int64         `yaml:"max_body_bytes"`
	// UploadDir is where resumable upload sessions keep their chunks on
	// disk before the final merge.
	UploadDir string `yaml:"upload_dir"`
	// SessionTTL is how long an unfinished upload session is kept before
	// the janitor deletes it.
	SessionTTL time.Duration `yaml:"session_ttl"`
	// ConfigStore is where admin-console changes to providers/buckets are
	// persisted. Defaults to "data/config.json".
	ConfigStore string `yaml:"config_store"`
	// KeysStore is where scoped app keys (接入密钥) are persisted.
	// Defaults to "data/appkeys.json".
	KeysStore string `yaml:"keys_store"`
}

// AuthConfig controls gateway-level authentication.
type AuthConfig struct {
	// AppSecret is the HMAC secret used to sign download URLs issued by
	// this gateway (anti-hotlink / private access).
	AppSecret string `yaml:"app_secret"`
	// AdminUsername / AdminPassword are the username and password the
	// admin console login form accepts. The console exchanges them for
	// a time-limited signed session token.
	AdminUsername string `yaml:"admin_username"`
	AdminPassword string `yaml:"admin_password"`
	// AdminToken is the bearer token required for write/management APIs.
	// It stays valid for API clients (curl, scripts) and doubles as the
	// fallback when AdminPassword is not configured.
	AdminToken string `yaml:"admin_token"`
	// AdminSessionTTL is how long a console login session stays valid
	// before the user has to sign in again. Defaults to 24h.
	AdminSessionTTL time.Duration `yaml:"admin_session_ttl"`
	// DefaultTTL is how long issued gateway download URLs stay valid.
	DefaultTTL time.Duration `yaml:"default_ttl"`
	// UpstreamTTL is how long the signed provider URL (e.g. Qiniu private
	// URL) stays valid after redirect. Usually shorter than DefaultTTL.
	UpstreamTTL time.Duration `yaml:"upstream_ttl"`
	// BindIP embeds the client IP into the signature so a signed URL
	// cannot be shared with other IPs.
	BindIP bool `yaml:"bind_ip"`
}

// ProviderConfig holds credentials for one cloud OSS provider.
type ProviderConfig struct {
	// Type selects the provider implementation: "qiniu", "aliyun",
	// "tencent" or "memory".
	Type string `yaml:"type" json:"type"`
	// AccessKey is the AK for qiniu/aliyun and the SecretId for tencent.
	AccessKey string `yaml:"access_key" json:"access_key,omitempty"`
	// SecretKey is the SK for qiniu/aliyun and the SecretKey for tencent.
	SecretKey string `yaml:"secret_key" json:"secret_key,omitempty"`
	// SecretID is the tencent SecretId when it differs from AccessKey.
	SecretID string `yaml:"secret_id" json:"secret_id,omitempty"`
	// RegionID selects the provider region, e.g. "z0" (qiniu),
	// "oss-cn-hangzhou" (aliyun) or "ap-guangzhou" (tencent).
	RegionID string `yaml:"region_id" json:"region_id,omitempty"`
	UseHTTPS bool   `yaml:"use_https" json:"use_https,omitempty"`
	// Internal switches the provider to its same-cloud intranet
	// endpoint (aliyun "-internal", tencent "tencentcos.cn") so a
	// gateway deployed inside the cloud talks to storage over the
	// private network instead of the public internet.
	Internal bool `yaml:"internal" json:"internal,omitempty"`
	// Endpoint is the provider API endpoint. For aliyun this is the
	// region endpoint suffix (default "aliyuncs.com"); for tencent the
	// full COS endpoint template (default "cos.{region}.myqcloud.com").
	Endpoint string `yaml:"endpoint" json:"endpoint,omitempty"`
	// CustomDomain, when set, is used as the upload/download endpoint
	// (aliyun CNAME mode / tencent custom domain).
	CustomDomain string `yaml:"custom_domain" json:"custom_domain,omitempty"`
}

// BucketConfig binds a bucket to a provider and defines its download
// domain and privacy policy. Name is the system-wide unique bucket name
// used by the API; RemoteName is the real bucket name at the cloud
// provider when it differs (empty means Name is the remote name).
type BucketConfig struct {
	Name       string `yaml:"name" json:"name"`
	Provider   string `yaml:"provider" json:"provider"`
	RemoteName string `yaml:"remote_name" json:"remote_name,omitempty"`
	Domain     string `yaml:"domain" json:"domain,omitempty"`
	// Private defaults to true: every file is private by default and
	// downloads require a gateway-signed URL.
	Private         *bool    `yaml:"private" json:"private,omitempty"`
	AllowedReferers []string `yaml:"allowed_referers" json:"allowed_referers,omitempty"`
}

// IsPrivate reports whether the bucket requires signed downloads. The
// default is true so files stay fully private unless explicitly
// configured otherwise.
func (b BucketConfig) IsPrivate() bool {
	return b.Private == nil || *b.Private
}

// Defaults returns a config with sane defaults applied.
func Defaults() Config {
	return Config{
		Server: ServerConfig{
			Addr:         ":8080",
			ReadTimeout:  30 * time.Second,
			WriteTimeout: 0,
			IdleTimeout:  120 * time.Second,
			MaxBodyBytes: 1 << 30, // 1 GiB
			UploadDir:    "data/upload",
			SessionTTL:   24 * time.Hour,
			ConfigStore:  "data/config.json",
			KeysStore:    "data/appkeys.json",
		},
		Auth: AuthConfig{
			AppSecret:       "change-me-app-secret",
			AdminUsername:   "admin",
			AdminPassword:   "change-me-admin-password",
			AdminToken:      "change-me-admin-token",
			AdminSessionTTL: 24 * time.Hour,
			DefaultTTL:      15 * time.Minute,
			UpstreamTTL:     10 * time.Minute,
			BindIP:          false,
		},
		Providers: map[string]ProviderConfig{},
	}
}

// Load reads the YAML file at path, applies defaults and environment
// overrides, then validates the result.
func Load(path string) (*Config, error) {
	cfg := Defaults()

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	cfg.applyEnv()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// applyEnv overrides secrets through environment variables so keys never
// have to live in the checked-in YAML file.
func (c *Config) applyEnv() {
	if v := os.Getenv("FILESERVICE_APP_SECRET"); v != "" {
		c.Auth.AppSecret = v
	}
	if v := os.Getenv("FILESERVICE_ADMIN_TOKEN"); v != "" {
		c.Auth.AdminToken = v
	}
	if v := os.Getenv("FILESERVICE_ADMIN_USERNAME"); v != "" {
		c.Auth.AdminUsername = v
	}
	if v := os.Getenv("FILESERVICE_ADMIN_PASSWORD"); v != "" {
		c.Auth.AdminPassword = v
	}
	// Provider-level secret overrides, keyed by provider name upper-cased,
	// e.g. QINIU_ACCESS_KEY / QINIU_SECRET_KEY.
	for name, p := range c.Providers {
		prefix := strings.ToUpper(strings.NewReplacer("-", "_").Replace(name)) + "_"
		if v := os.Getenv(prefix + "ACCESS_KEY"); v != "" {
			p.AccessKey = v
		}
		if v := os.Getenv(prefix + "SECRET_KEY"); v != "" {
			p.SecretKey = v
		}
		if v := os.Getenv(prefix + "SECRET_ID"); v != "" {
			p.SecretID = v
		}
		c.Providers[name] = p
	}
}

// Validate checks required fields.
func (c *Config) Validate() error {
	if c.Auth.AppSecret == "" || c.Auth.AppSecret == "change-me-app-secret" {
		return fmt.Errorf("auth.app_secret must be set (use FILESERVICE_APP_SECRET env)")
	}
	if c.Auth.AdminToken == "" && c.Auth.AdminPassword == "" {
		return fmt.Errorf("auth.admin_token or auth.admin_password must be set")
	}
	if c.Auth.AdminUsername == "" {
		c.Auth.AdminUsername = "admin"
	}
	if c.Auth.AdminSessionTTL <= 0 {
		c.Auth.AdminSessionTTL = 24 * time.Hour
	}
	if c.Auth.DefaultTTL <= 0 {
		return fmt.Errorf("auth.default_ttl must be positive")
	}
	if c.Auth.UpstreamTTL <= 0 {
		return fmt.Errorf("auth.upstream_ttl must be positive")
	}
	for name, p := range c.Providers {
		if p.Type == "" {
			return fmt.Errorf("providers.%s.type is required", name)
		}
	}
	return validateBuckets(c.Providers, c.Buckets)
}

// DynamicConfig is the subset of configuration that can be managed from
// the admin console: cloud providers and bucket routes. It is persisted
// separately from the YAML file and takes precedence over it.
type DynamicConfig struct {
	Providers map[string]ProviderConfig `json:"providers"`
	Buckets   []BucketConfig            `json:"buckets"`
}

// Empty returns a DynamicConfig with initialized maps.
func (d *DynamicConfig) Empty() {
	if d.Providers == nil {
		d.Providers = make(map[string]ProviderConfig)
	}
}

// Validate checks that providers reference known types with the
// credentials they need and that every bucket points at a defined
// provider. It is used by the admin console before applying changes.
func (d *DynamicConfig) Validate() error {
	for name, p := range d.Providers {
		if p.Type == "" {
			return fmt.Errorf("providers.%s.type is required", name)
		}
		switch p.Type {
		case "qiniu", "aliyun":
			if p.AccessKey == "" || p.SecretKey == "" {
				return fmt.Errorf("providers.%s: %s needs access_key and secret_key", name, p.Type)
			}
		case "tencent":
			if p.SecretKey == "" {
				return fmt.Errorf("providers.%s: tencent needs secret_key", name)
			}
			if p.SecretID == "" && p.AccessKey == "" {
				return fmt.Errorf("providers.%s: tencent needs secret_id (or access_key)", name)
			}
		case "memory":
			// no credentials required
		default:
			return fmt.Errorf("providers.%s: unknown provider type %q", name, p.Type)
		}
	}
	return validateBuckets(d.Providers, d.Buckets)
}

// validateBuckets checks bucket/provider references. Uniqueness is on the
// composite "provider/bucket" identifier so the same remote bucket name
// can exist under different providers.
func validateBuckets(providers map[string]ProviderConfig, buckets []BucketConfig) error {
	seen := map[string]bool{}
	for _, b := range buckets {
		if b.Name == "" {
			return fmt.Errorf("buckets[].name is required")
		}
		if b.Provider == "" {
			return fmt.Errorf("bucket %q: provider is required", b.Name)
		}
		// Bucket names are globally unique: the API identifies a bucket
		// by name alone, so two providers cannot share the same name.
		if seen[b.Name] {
			return fmt.Errorf("duplicate bucket name %q (bucket names must be globally unique)", b.Name)
		}
		seen[b.Name] = true
		if _, ok := providers[b.Provider]; !ok {
			return fmt.Errorf("bucket %q: provider %q is not defined", b.Name, b.Provider)
		}
		if b.IsPrivate() && b.Domain == "" && providers[b.Provider].Type == "qiniu" {
			return fmt.Errorf("bucket %q: private qiniu buckets need a download domain", b.Name)
		}
	}
	return nil
}
