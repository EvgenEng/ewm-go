package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/EvgenEng/ewm-go/internal/ewm/auth"
)

// defaultTokenLifetime is how long a token lives when JWT_TTL is not set.
const defaultTokenLifetime = time.Hour

// newAuth builds the authentication service from the environment:
//
//	AUTH_ENABLED    true to require tokens; false (the default) to leave the API open
//	JWT_SECRET      the signing key, at least 32 bytes; required when enabled
//	JWT_TTL         how long a token lives, 1h by default
//	ADMIN_EMAIL, ADMIN_PASSWORD
//	                an administrator that is created at start unless it exists
//
// It returns nil when authentication is off.
func newAuth(ctx context.Context, getenv func(string) string, store auth.Store, log *slog.Logger) (*auth.Service, error) {
	enabled := false
	if raw := getenv("AUTH_ENABLED"); raw != "" {
		var err error
		if enabled, err = strconv.ParseBool(raw); err != nil {
			return nil, fmt.Errorf("AUTH_ENABLED: %q is not true or false", raw)
		}
	}
	if !enabled {
		return nil, nil
	}

	secret := getenv("JWT_SECRET")
	if secret == "" {
		return nil, errors.New("JWT_SECRET is required when AUTH_ENABLED is true")
	}
	ttl := defaultTokenLifetime
	if raw := getenv("JWT_TTL"); raw != "" {
		var err error
		if ttl, err = time.ParseDuration(raw); err != nil || ttl <= 0 {
			return nil, fmt.Errorf("JWT_TTL: %q is not a positive duration", raw)
		}
	}
	svc, err := auth.NewService(store, []byte(secret), ttl)
	if err != nil {
		return nil, fmt.Errorf("JWT_SECRET: %w", err)
	}

	email, password := getenv("ADMIN_EMAIL"), getenv("ADMIN_PASSWORD")
	switch {
	case email == "" && password == "":
		log.Warn("authentication is on but ADMIN_EMAIL and ADMIN_PASSWORD are not set: only an existing administrator can log in")
	case email == "" || password == "":
		return nil, errors.New("ADMIN_EMAIL and ADMIN_PASSWORD must be set together")
	default:
		if err := svc.EnsureAdmin(ctx, email, password); err != nil {
			return nil, fmt.Errorf("ADMIN_EMAIL, ADMIN_PASSWORD: %w", err)
		}
	}
	return svc, nil
}
