// Package config reads the settings shared by all EWM services from the
// environment.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/EvgenEng/ewm-go/internal/httpx"
)

// Config holds the settings every service understands.
type Config struct {
	Addr            string
	DatabaseURL     string
	LogLevel        slog.Level
	JSONLogs        bool
	ShutdownTimeout time.Duration
	// ShutdownDelay is how long the service keeps serving after /readyz has
	// started to fail, so that a load balancer can take it out of rotation.
	ShutdownDelay time.Duration
	// PprofAddr, when set, is the address of a second listener with the
	// profiling endpoints of net/http/pprof. It is off by default, and it
	// belongs on a loopback address: a profile shows the insides of the service.
	PprofAddr string
}

// Load reads the configuration through getenv. defaultAddr is the listen
// address used when HTTP_ADDR is not set.
func Load(getenv func(string) string, defaultAddr string) (Config, error) {
	cfg := Config{
		Addr:            valueOr(getenv("HTTP_ADDR"), defaultAddr),
		DatabaseURL:     getenv("DATABASE_URL"),
		ShutdownTimeout: 10 * time.Second,
		PprofAddr:       getenv("PPROF_ADDR"),
	}
	if cfg.DatabaseURL == "" {
		return Config{}, errors.New("DATABASE_URL is required")
	}

	if raw := getenv("LOG_LEVEL"); raw != "" {
		if err := cfg.LogLevel.UnmarshalText([]byte(raw)); err != nil {
			return Config{}, fmt.Errorf("LOG_LEVEL: %w", err)
		}
	}
	switch format := strings.ToLower(valueOr(getenv("LOG_FORMAT"), "text")); format {
	case "text":
	case "json":
		cfg.JSONLogs = true
	default:
		return Config{}, fmt.Errorf("LOG_FORMAT: unknown format %q (want text or json)", format)
	}
	if raw := getenv("SHUTDOWN_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return Config{}, fmt.Errorf("SHUTDOWN_TIMEOUT: %q is not a positive duration", raw)
		}
		cfg.ShutdownTimeout = d
	}
	if raw := getenv("SHUTDOWN_DELAY"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d < 0 {
			return Config{}, fmt.Errorf("SHUTDOWN_DELAY: %q is not a duration of zero or more", raw)
		}
		cfg.ShutdownDelay = d
	}
	return cfg, nil
}

// Logger builds the logger described by the configuration.
func (c Config) Logger() *slog.Logger {
	opts := &slog.HandlerOptions{Level: c.LogLevel}
	var h slog.Handler = slog.NewTextHandler(os.Stderr, opts)
	if c.JSONLogs {
		h = slog.NewJSONHandler(os.Stderr, opts)
	}
	return slog.New(httpx.LogRequestID(h))
}

func valueOr(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}
