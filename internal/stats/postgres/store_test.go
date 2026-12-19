package postgres_test

import (
	"context"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/EvgenEng/ewm-go/internal/pgdb/pgtest"
	"github.com/EvgenEng/ewm-go/internal/stats"
	"github.com/EvgenEng/ewm-go/internal/stats/postgres"
)

var day = time.Date(2024, 5, 1, 0, 0, 0, 0, time.UTC)

func newStore(t *testing.T) *postgres.Store {
	t.Helper()
	return postgres.New(pgtest.New(t, postgres.Migrate))
}

func hit(t *testing.T, app, uri, ip string, at time.Time) stats.Hit {
	t.Helper()
	h, err := stats.NewHit(app, uri, ip, at)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func seed(t *testing.T, s *postgres.Store, hits ...stats.Hit) {
	t.Helper()
	for _, h := range hits {
		if _, err := s.Add(context.Background(), h); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMigrateIsRepeatable(t *testing.T) {
	pool := pgtest.New(t, postgres.Migrate)
	if err := postgres.Migrate(context.Background(), pool); err != nil {
		t.Errorf("second Migrate: %v", err)
	}
}

func TestAdd(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()

	first, err := s.Add(ctx, hit(t, "app", "/a", "10.0.0.1", day))
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Add(ctx, hit(t, "app", "/a", "2001:db8::1", day))
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == 0 || second.ID <= first.ID {
		t.Errorf("IDs = %d, %d, want increasing positive values", first.ID, second.ID)
	}
	if first.IP != netip.MustParseAddr("10.0.0.1") {
		t.Errorf("IP = %v", first.IP)
	}
}

func TestAddConcurrently(t *testing.T) {
	s := newStore(t)
	const n = 50

	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.Add(context.Background(), hit(t, "app", "/a", "10.0.0.1", day.Add(time.Duration(i)*time.Second))); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()

	got, err := s.Stats(context.Background(), stats.Query{Start: day, End: day.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Hits != n {
		t.Errorf("got %+v, want %d hits", got, n)
	}
}

func TestStats(t *testing.T) {
	s := newStore(t)
	seed(t, s,
		hit(t, "main", "/events/1", "10.0.0.1", day.Add(1*time.Hour)),
		hit(t, "main", "/events/1", "10.0.0.1", day.Add(2*time.Hour)),
		hit(t, "main", "/events/1", "10.0.0.2", day.Add(3*time.Hour)),
		hit(t, "main", "/events/2", "10.0.0.1", day.Add(4*time.Hour)),
		hit(t, "main", "/events/3", "10.0.0.3", day.Add(5*time.Hour)),
		hit(t, "other", "/events/1", "10.0.0.9", day.Add(6*time.Hour)),
		hit(t, "main", "/events/1", "10.0.0.7", day.Add(48*time.Hour)), // outside every window below
	)
	week := stats.Query{Start: day, End: day.Add(24 * time.Hour)}

	tests := []struct {
		name  string
		query func(stats.Query) stats.Query
		want  []stats.ViewStats
	}{
		{
			name:  "all hits, most visited first",
			query: func(q stats.Query) stats.Query { return q },
			want: []stats.ViewStats{
				{App: "main", URI: "/events/1", Hits: 3},
				{App: "main", URI: "/events/2", Hits: 1},
				{App: "main", URI: "/events/3", Hits: 1},
				{App: "other", URI: "/events/1", Hits: 1},
			},
		},
		{
			name:  "unique visitors",
			query: func(q stats.Query) stats.Query { q.Unique = true; return q },
			want: []stats.ViewStats{
				{App: "main", URI: "/events/1", Hits: 2},
				{App: "main", URI: "/events/2", Hits: 1},
				{App: "main", URI: "/events/3", Hits: 1},
				{App: "other", URI: "/events/1", Hits: 1},
			},
		},
		{
			name:  "selected uris",
			query: func(q stats.Query) stats.Query { q.URIs = []string{"/events/2", "/events/3"}; return q },
			want: []stats.ViewStats{
				{App: "main", URI: "/events/2", Hits: 1},
				{App: "main", URI: "/events/3", Hits: 1},
			},
		},
		{
			name: "selected uris, unique",
			query: func(q stats.Query) stats.Query {
				q.URIs, q.Unique = []string{"/events/1"}, true
				return q
			},
			want: []stats.ViewStats{
				{App: "main", URI: "/events/1", Hits: 2},
				{App: "other", URI: "/events/1", Hits: 1},
			},
		},
		{
			name:  "unknown uri",
			query: func(q stats.Query) stats.Query { q.URIs = []string{"/nothing"}; return q },
			want:  []stats.ViewStats{},
		},
		{
			name: "narrow window",
			query: func(q stats.Query) stats.Query {
				q.Start, q.End = day.Add(3*time.Hour), day.Add(4*time.Hour)
				return q
			},
			want: []stats.ViewStats{
				{App: "main", URI: "/events/1", Hits: 1},
				{App: "main", URI: "/events/2", Hits: 1},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := s.Stats(context.Background(), tt.query(week))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

func TestStatsBoundsAreInclusive(t *testing.T) {
	s := newStore(t)
	seed(t, s, hit(t, "app", "/a", "10.0.0.1", day))

	for name, q := range map[string]stats.Query{
		"at start": {Start: day, End: day.Add(time.Hour)},
		"at end":   {Start: day.Add(-time.Hour), End: day},
		"exactly":  {Start: day, End: day},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := s.Stats(context.Background(), q)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 {
				t.Errorf("got %+v, want the hit on the boundary", got)
			}
		})
	}
}

func TestStatsTreatsIPv4MappedAddressAsOneVisitor(t *testing.T) {
	s := newStore(t)
	seed(t, s,
		hit(t, "app", "/a", "10.0.0.1", day),
		hit(t, "app", "/a", "::ffff:10.0.0.1", day),
	)
	got, err := s.Stats(context.Background(), stats.Query{Start: day, End: day, Unique: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Hits != 1 {
		t.Errorf("got %+v, want one unique visitor", got)
	}
}

func TestStatsLooksUpUriLiterally(t *testing.T) {
	s := newStore(t)
	seed(t, s,
		hit(t, "app", "/events/1", "10.0.0.1", day),
		hit(t, "app", "/events/%", "10.0.0.1", day),
	)
	got, err := s.Stats(context.Background(), stats.Query{Start: day, End: day, URIs: []string{"/events/%"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].URI != "/events/%" {
		t.Errorf("got %+v, want only the literal match", got)
	}
}

func TestContextCancellation(t *testing.T) {
	s := newStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := s.Add(ctx, hit(t, "app", "/a", "10.0.0.1", day)); err == nil {
		t.Error("Add with a canceled context succeeded")
	}
	if _, err := s.Stats(ctx, stats.Query{Start: day, End: day}); err == nil {
		t.Error("Stats with a canceled context succeeded")
	}
}
