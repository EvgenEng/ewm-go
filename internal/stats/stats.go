// Package stats is the domain of the statistics service: it records hits on
// the endpoints of other services and reports how often they were visited.
package stats

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"
)

// Limits mirror the column sizes of the hits table.
const (
	maxAppLen = 100
	maxURILen = 300
)

// Hit is one recorded visit to an endpoint of an application.
type Hit struct {
	ID  int64
	App string
	URI string
	IP  netip.Addr
	At  time.Time
}

// ViewStats is the number of hits on one URI of one application.
type ViewStats struct {
	App  string
	URI  string
	Hits int64
}

// Query selects the hits to be counted. Both ends of the range are inclusive.
// With no URIs, every URI is reported. With Unique set, a visitor counts once
// per URI no matter how often the same IP address hit it.
type Query struct {
	Start  time.Time
	End    time.Time
	URIs   []string
	Unique bool
}

// ValidationError reports input that the service refuses to accept.
type ValidationError struct {
	Field  string
	Reason string
}

func (e *ValidationError) Error() string {
	if e.Field == "" {
		return e.Reason
	}
	return e.Field + ": " + e.Reason
}

// NewHit validates the raw values of a hit and builds it. The address is
// stored in its canonical form, so that an IPv4-mapped IPv6 address and the
// plain IPv4 address count as the same visitor.
func NewHit(app, uri, ip string, at time.Time) (Hit, error) {
	app, uri, ip = strings.TrimSpace(app), strings.TrimSpace(uri), strings.TrimSpace(ip)

	switch {
	case app == "":
		return Hit{}, &ValidationError{"app", "must not be blank"}
	case len([]rune(app)) > maxAppLen:
		return Hit{}, &ValidationError{"app", fmt.Sprintf("must be at most %d characters", maxAppLen)}
	case uri == "":
		return Hit{}, &ValidationError{"uri", "must not be blank"}
	case len([]rune(uri)) > maxURILen:
		return Hit{}, &ValidationError{"uri", fmt.Sprintf("must be at most %d characters", maxURILen)}
	case at.IsZero():
		return Hit{}, &ValidationError{"timestamp", "must be set"}
	}

	addr, err := netip.ParseAddr(ip)
	if err != nil || addr.Zone() != "" {
		return Hit{}, &ValidationError{"ip", "must be a valid IPv4 or IPv6 address"}
	}
	return Hit{App: app, URI: uri, IP: addr.Unmap(), At: at.UTC()}, nil
}

// Store persists hits and aggregates them.
type Store interface {
	Add(ctx context.Context, h Hit) (Hit, error)
	Stats(ctx context.Context, q Query) ([]ViewStats, error)
}

// Service implements the use cases of the statistics service.
type Service struct {
	store Store
}

// NewService returns a Service backed by store.
func NewService(store Store) *Service {
	return &Service{store: store}
}

// Record saves a hit and returns it with its assigned ID.
func (s *Service) Record(ctx context.Context, h Hit) (Hit, error) {
	saved, err := s.store.Add(ctx, h)
	if err != nil {
		return Hit{}, fmt.Errorf("record hit: %w", err)
	}
	return saved, nil
}

// Stats returns hit counts for the query, the most visited URI first.
func (s *Service) Stats(ctx context.Context, q Query) ([]ViewStats, error) {
	if q.Start.After(q.End) {
		return nil, &ValidationError{"start", "must not be after end"}
	}
	res, err := s.store.Stats(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("collect stats: %w", err)
	}
	return res, nil
}

// IsValidation reports whether err was caused by invalid input.
func IsValidation(err error) bool {
	var ve *ValidationError
	return errors.As(err, &ve)
}
