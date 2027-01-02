package config_test

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/EvgenEng/ewm-go/internal/config"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := config.Load(env(map[string]string{"DATABASE_URL": "postgres://db/x"}), ":8080")
	if err != nil {
		t.Fatal(err)
	}
	want := config.Config{
		Addr:            ":8080",
		DatabaseURL:     "postgres://db/x",
		LogLevel:        slog.LevelInfo,
		ShutdownTimeout: 10 * time.Second,
	}
	if cfg != want {
		t.Errorf("got %+v, want %+v", cfg, want)
	}
}

func TestLoadOverrides(t *testing.T) {
	cfg, err := config.Load(env(map[string]string{
		"DATABASE_URL":     "postgres://db/x",
		"HTTP_ADDR":        "127.0.0.1:8081",
		"LOG_LEVEL":        "debug",
		"LOG_FORMAT":       "JSON",
		"SHUTDOWN_TIMEOUT": "3s",
		"SHUTDOWN_DELAY":   "5s",
		"PPROF_ADDR":       "127.0.0.1:6060",
	}), ":8080")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PprofAddr != "127.0.0.1:6060" {
		t.Errorf("PprofAddr = %q", cfg.PprofAddr)
	}
	if cfg.Addr != "127.0.0.1:8081" || cfg.LogLevel != slog.LevelDebug || !cfg.JSONLogs || cfg.ShutdownTimeout != 3*time.Second || cfg.ShutdownDelay != 5*time.Second {
		t.Errorf("got %+v", cfg)
	}
}

func TestLoadErrors(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"no database", map[string]string{}, "DATABASE_URL"},
		{"bad level", map[string]string{"DATABASE_URL": "x", "LOG_LEVEL": "loud"}, "LOG_LEVEL"},
		{"bad format", map[string]string{"DATABASE_URL": "x", "LOG_FORMAT": "xml"}, "LOG_FORMAT"},
		{"bad timeout", map[string]string{"DATABASE_URL": "x", "SHUTDOWN_TIMEOUT": "soon"}, "SHUTDOWN_TIMEOUT"},
		{"zero timeout", map[string]string{"DATABASE_URL": "x", "SHUTDOWN_TIMEOUT": "0s"}, "SHUTDOWN_TIMEOUT"},
		{"bad delay", map[string]string{"DATABASE_URL": "x", "SHUTDOWN_DELAY": "later"}, "SHUTDOWN_DELAY"},
		{"negative delay", map[string]string{"DATABASE_URL": "x", "SHUTDOWN_DELAY": "-1s"}, "SHUTDOWN_DELAY"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := config.Load(env(tt.env), ":8080")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want it to mention %s", err, tt.want)
			}
		})
	}
}

func TestLogger(t *testing.T) {
	for _, asJSON := range []bool{false, true} {
		cfg := config.Config{JSONLogs: asJSON}
		if cfg.Logger() == nil {
			t.Errorf("Logger(json=%v) = nil", asJSON)
		}
	}
}
