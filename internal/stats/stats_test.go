package stats_test

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/stats"
)

var noon = time.Date(2024, 5, 1, 12, 0, 0, 0, time.UTC)

func TestNewHit(t *testing.T) {
	t.Run("valid", func(t *testing.T) {
		h, err := stats.NewHit("  ewm-main-service ", "/events/1", " 192.168.0.1 ", noon)
		if err != nil {
			t.Fatal(err)
		}
		want := stats.Hit{App: "ewm-main-service", URI: "/events/1", IP: netip.MustParseAddr("192.168.0.1"), At: noon}
		if h != want {
			t.Errorf("got %+v, want %+v", h, want)
		}
	})

	t.Run("canonical address", func(t *testing.T) {
		h, err := stats.NewHit("app", "/", "::ffff:10.0.0.1", noon)
		if err != nil {
			t.Fatal(err)
		}
		if got := h.IP.String(); got != "10.0.0.1" {
			t.Errorf("IP = %s, want 10.0.0.1", got)
		}
	})

	t.Run("time is stored in UTC", func(t *testing.T) {
		zone := time.FixedZone("x", 3*3600)
		h, err := stats.NewHit("app", "/", "10.0.0.1", noon.In(zone))
		if err != nil {
			t.Fatal(err)
		}
		if h.At.Location() != time.UTC || !h.At.Equal(noon) {
			t.Errorf("At = %v", h.At)
		}
	})

	invalid := []struct {
		name          string
		app, uri, ip  string
		at            time.Time
		field, reason string
	}{
		{"blank app", "  ", "/", "10.0.0.1", noon, "app", "blank"},
		{"long app", strings.Repeat("a", 101), "/", "10.0.0.1", noon, "app", "at most 100"},
		{"blank uri", "app", "", "10.0.0.1", noon, "uri", "blank"},
		{"long uri", "app", strings.Repeat("u", 301), "10.0.0.1", noon, "uri", "at most 300"},
		{"no timestamp", "app", "/", "10.0.0.1", time.Time{}, "timestamp", "must be set"},
		{"garbage ip", "app", "/", "not-an-ip", noon, "ip", "valid IPv4 or IPv6"},
		{"empty ip", "app", "/", "", noon, "ip", "valid IPv4 or IPv6"},
		{"ip with zone", "app", "/", "fe80::1%eth0", noon, "ip", "valid IPv4 or IPv6"},
		{"prefix instead of ip", "app", "/", "10.0.0.0/8", noon, "ip", "valid IPv4 or IPv6"},
	}
	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			_, err := stats.NewHit(tt.app, tt.uri, tt.ip, tt.at)
			if kind, ok := apperr.KindOf(err); !ok || kind != apperr.Invalid {
				t.Fatalf("err = %v, want an invalid-input error", err)
			}
			if msg := err.Error(); !strings.HasPrefix(msg, tt.field+":") || !strings.Contains(msg, tt.reason) {
				t.Errorf("got %q, want field %q with %q", msg, tt.field, tt.reason)
			}
		})
	}

	t.Run("multibyte names are measured in characters", func(t *testing.T) {
		if _, err := stats.NewHit(strings.Repeat("я", 100), "/", "10.0.0.1", noon); err != nil {
			t.Errorf("100 characters rejected: %v", err)
		}
	})
}

type fakeStore struct {
	added   []stats.Hit
	gotQ    stats.Query
	result  []stats.ViewStats
	failing error
}

func (f *fakeStore) Add(_ context.Context, h stats.Hit) (stats.Hit, error) {
	if f.failing != nil {
		return stats.Hit{}, f.failing
	}
	h.ID = int64(len(f.added) + 1)
	f.added = append(f.added, h)
	return h, nil
}

func (f *fakeStore) Stats(_ context.Context, q stats.Query) ([]stats.ViewStats, error) {
	f.gotQ = q
	return f.result, f.failing
}

func TestServiceRecord(t *testing.T) {
	store := &fakeStore{}
	svc := stats.NewService(store)

	h, err := stats.NewHit("app", "/a", "10.0.0.1", noon)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := svc.Record(context.Background(), h)
	if err != nil {
		t.Fatal(err)
	}
	if saved.ID != 1 {
		t.Errorf("ID = %d, want 1", saved.ID)
	}

	boom := errors.New("boom")
	store.failing = boom
	_, err = svc.Record(context.Background(), h)
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want it to wrap %v", err, boom)
	}
	if _, classified := apperr.KindOf(err); classified {
		t.Error("storage failure reported as a client error")
	}
}

func TestServiceStats(t *testing.T) {
	store := &fakeStore{result: []stats.ViewStats{{App: "app", URI: "/a", Hits: 3}}}
	svc := stats.NewService(store)

	q := stats.Query{Start: noon, End: noon.Add(time.Hour), URIs: []string{"/a"}, Unique: true}
	got, err := svc.Stats(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Hits != 3 {
		t.Errorf("got %+v", got)
	}
	if store.gotQ.Unique != true || len(store.gotQ.URIs) != 1 {
		t.Errorf("query not passed to the store: %+v", store.gotQ)
	}

	t.Run("equal bounds are allowed", func(t *testing.T) {
		if _, err := svc.Stats(context.Background(), stats.Query{Start: noon, End: noon}); err != nil {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("start after end", func(t *testing.T) {
		_, err := svc.Stats(context.Background(), stats.Query{Start: noon.Add(time.Second), End: noon})
		if kind, ok := apperr.KindOf(err); !ok || kind != apperr.Invalid {
			t.Errorf("err = %v, want an invalid-input error", err)
		}
	})
	t.Run("store failure", func(t *testing.T) {
		boom := errors.New("boom")
		failing := stats.NewService(&fakeStore{failing: boom})
		if _, err := failing.Stats(context.Background(), q); !errors.Is(err, boom) {
			t.Errorf("err = %v", err)
		}
	})
}
