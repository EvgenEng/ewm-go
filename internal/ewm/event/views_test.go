package event_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/EvgenEng/ewm-go/internal/ewm/event"
)

type fakeViewStore struct {
	ids    []int64 // published events
	stored map[int64]int64
	idsErr error
	setErr error
}

func (f *fakeViewStore) PublishedIDs(_ context.Context, after int64, limit int) ([]int64, error) {
	if f.idsErr != nil {
		return nil, f.idsErr
	}
	var out []int64
	for _, id := range f.ids {
		if id > after && len(out) < limit {
			out = append(out, id)
		}
	}
	return out, nil
}

func (f *fakeViewStore) SetViews(_ context.Context, views map[int64]int64) (int64, error) {
	if f.setErr != nil {
		return 0, f.setErr
	}
	if f.stored == nil {
		f.stored = map[int64]int64{}
	}
	var changed int64
	for id, n := range views {
		if f.stored[id] != n {
			changed++
		}
		f.stored[id] = n
	}
	return changed, nil
}

type fakeSource struct {
	mu    sync.Mutex
	views map[int64]int64
	err   error
	asked [][]int64
}

func (f *fakeSource) Views(_ context.Context, ids []int64) (map[int64]int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, slices.Clone(ids))
	return f.views, f.err
}

func (f *fakeSource) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.asked)
}

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestSyncCopiesViewsOfAllPublishedEvents(t *testing.T) {
	ids := make([]int64, 450)
	for i := range ids {
		ids[i] = int64(i + 1)
	}
	store := &fakeViewStore{ids: ids}
	source := &fakeSource{views: map[int64]int64{1: 3, 250: 9, 450: 1}}

	changed, err := event.NewViewSync(store, source, quiet).Sync(context.Background())
	if err != nil || changed != 3 {
		t.Fatalf("Sync = %d, %v", changed, err)
	}
	// 450 events go in batches, each batch in one call to the statistics.
	if len(source.asked) != 3 || len(source.asked[0]) != 200 || len(source.asked[2]) != 50 {
		t.Errorf("batches = %d", len(source.asked))
	}
	if len(store.stored) != 450 || store.stored[1] != 3 || store.stored[250] != 9 || store.stored[2] != 0 {
		t.Errorf("stored %d events, 1 = %d, 250 = %d", len(store.stored), store.stored[1], store.stored[250])
	}

	// An event that lost its visitors in the statistics goes back to zero.
	source.views = map[int64]int64{250: 9}
	changed, err = event.NewViewSync(store, source, quiet).Sync(context.Background())
	if err != nil || changed != 2 || store.stored[1] != 0 || store.stored[450] != 0 {
		t.Errorf("second Sync = %d, %v, stored 1 = %d", changed, err, store.stored[1])
	}
}

func TestSyncWithoutEvents(t *testing.T) {
	source := &fakeSource{}
	changed, err := event.NewViewSync(&fakeViewStore{}, source, quiet).Sync(context.Background())
	if err != nil || changed != 0 || source.calls() != 0 {
		t.Errorf("Sync = %d, %v, calls = %d", changed, err, source.calls())
	}
}

func TestSyncFailures(t *testing.T) {
	boom := errors.New("boom")
	ctx := context.Background()

	// The statistics are down: nothing is written, the error says where.
	store := &fakeViewStore{ids: []int64{1, 2}}
	_, err := event.NewViewSync(store, &fakeSource{err: boom}, quiet).Sync(ctx)
	if !errors.Is(err, boom) || len(store.stored) != 0 {
		t.Errorf("stats down: err = %v, stored = %v", err, store.stored)
	}
	_, err = event.NewViewSync(&fakeViewStore{idsErr: boom}, &fakeSource{}, quiet).Sync(ctx)
	if !errors.Is(err, boom) {
		t.Errorf("ids: err = %v", err)
	}
	_, err = event.NewViewSync(&fakeViewStore{ids: []int64{1}, setErr: boom}, &fakeSource{}, quiet).Sync(ctx)
	if !errors.Is(err, boom) {
		t.Errorf("set: err = %v", err)
	}
}

func TestRunSyncsAtOnceThenRepeatsAndStops(t *testing.T) {
	store := &fakeViewStore{ids: []int64{1}}
	source := &fakeSource{views: map[int64]int64{1: 2}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan struct{})
	go func() {
		event.NewViewSync(store, source, quiet).Run(ctx, 10*time.Millisecond)
		close(done)
	}()

	deadline := time.Now().Add(5 * time.Second)
	for source.calls() < 3 {
		if time.Now().After(deadline) {
			t.Fatalf("only %d syncs in 5s", source.calls())
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop after cancel")
	}
}

func TestRunSurvivesFailures(t *testing.T) {
	store := &fakeViewStore{ids: []int64{1}}
	source := &fakeSource{err: errors.New("down")}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		event.NewViewSync(store, source, quiet).Run(ctx, 5*time.Millisecond)
		close(done)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for source.calls() < 2 {
		if time.Now().After(deadline) {
			t.Fatal("Run gave up after a failure")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
}

type recordedSync struct {
	took    time.Duration
	changed int64
	err     error
}

type fakeObserver struct{ syncs []recordedSync }

func (f *fakeObserver) Synced(took time.Duration, changed int64, err error) {
	f.syncs = append(f.syncs, recordedSync{took, changed, err})
}

func TestSyncReportsToTheObserver(t *testing.T) {
	obs := &fakeObserver{}
	store := &fakeViewStore{ids: []int64{1, 2}}
	source := &fakeSource{views: map[int64]int64{1: 4}}
	sync := event.NewViewSync(store, source, quiet, event.WithSyncObserver(obs))

	if _, err := sync.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("stats down")
	source.err = boom
	_, _ = sync.Sync(context.Background())

	if len(obs.syncs) != 2 {
		t.Fatalf("observed %d syncs, want 2", len(obs.syncs))
	}
	if obs.syncs[0].changed != 1 || obs.syncs[0].err != nil || obs.syncs[0].took < 0 {
		t.Errorf("first = %+v", obs.syncs[0])
	}
	if !errors.Is(obs.syncs[1].err, boom) {
		t.Errorf("second = %+v", obs.syncs[1])
	}

	// A sync interrupted by shutdown is not reported as a failure.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _ = sync.Sync(ctx)
	if len(obs.syncs) != 2 {
		t.Errorf("a canceled sync was reported: %+v", obs.syncs)
	}
}
