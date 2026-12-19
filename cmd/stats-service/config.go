package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"
)

type config struct {
	addr            string
	databaseURL     string
	logLevel        slog.Level
	jsonLogs        bool
	shutdownTimeout time.Duration
}

// loadConfig reads the configuration from environment variables.
func loadConfig(getenv func(string) string) (config, error) {
	cfg := config{
		addr:            valueOr(getenv("HTTP_ADDR"), ":9090"),
		databaseURL:     getenv("DATABASE_URL"),
		shutdownTimeout: 10 * time.Second,
	}
	if cfg.databaseURL == "" {
		return config{}, errors.New("DATABASE_URL is required")
	}

	if raw := getenv("LOG_LEVEL"); raw != "" {
		if err := cfg.logLevel.UnmarshalText([]byte(raw)); err != nil {
			return config{}, fmt.Errorf("LOG_LEVEL: %w", err)
		}
	}
	switch format := strings.ToLower(valueOr(getenv("LOG_FORMAT"), "text")); format {
	case "text":
	case "json":
		cfg.jsonLogs = true
	default:
		return config{}, fmt.Errorf("LOG_FORMAT: unknown format %q (want text or json)", format)
	}
	if raw := getenv("SHUTDOWN_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return config{}, fmt.Errorf("SHUTDOWN_TIMEOUT: %q is not a positive duration", raw)
		}
		cfg.shutdownTimeout = d
	}
	return cfg, nil
}

func (c config) logger() *slog.Logger {
	opts := &slog.HandlerOptions{Level: c.logLevel}
	if c.jsonLogs {
		return slog.New(slog.NewJSONHandler(os.Stderr, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stderr, opts))
}

func valueOr(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}
