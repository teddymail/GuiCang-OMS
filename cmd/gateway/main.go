// Command gateway runs the GuiCang-OMS cloud storage gateway.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"fileservice/internal/app"
	"fileservice/internal/config"
)

func main() {
	configPath := flag.String("config", "config.yaml", "path to the YAML configuration file")
	demo := flag.Bool("demo", false, "start in demo mode: in-memory provider, no config file needed")
	flag.Parse()

	var (
		cfg *config.Config
		err error
	)
	if *demo {
		cfg = demoConfig()
	} else {
		cfg, err = config.Load(*configPath)
		if err != nil {
			slog.Error("load config", "err", err)
			os.Exit(1)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := app.Run(ctx, cfg); err != nil {
		slog.Error("run", "err", err)
		os.Exit(1)
	}
}

// demoConfig builds a ready-to-run configuration with an in-memory
// provider and a randomly generated admin token, so the project can be
// tried without writing any config file or cloud credentials.
func demoConfig() *config.Config {
	cfg := config.Defaults()
	cfg.Auth.AppSecret = "demo-app-secret"
	cfg.Auth.AdminToken = randomToken()
	cfg.Providers["demo"] = config.ProviderConfig{Type: "memory"}
	cfg.Buckets = []config.BucketConfig{
		{
			Name:     "demo",
			Provider: "demo",
			Domain:   "http://127.0.0.1:8080",
			Private:  boolPtr(true),
		},
	}
	slog.Info("demo mode",
		"url", "http://127.0.0.1:8080/admin",
		"admin_token", cfg.Auth.AdminToken,
		"bucket", "demo",
	)
	return &cfg
}

func boolPtr(v bool) *bool { return &v }

func randomToken() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "demo-admin-token"
	}
	return hex.EncodeToString(b)
}
