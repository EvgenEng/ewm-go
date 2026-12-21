package event

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// syncBatch is how many events are looked up in the statistics at once. It
// keeps the request line of the statistics call short.
const syncBatch = 200

// ViewStore is the part of the storage that keeping views up to date needs.
type ViewStore interface {
	// PublishedIDs returns up to limit IDs of published events greater than
	// afterID, in ascending order.
	PublishedIDs(ctx context.Context, afterID int64, limit int) ([]int64, error)
	// SetViews stores the views of the given events and reports how many
	// events it has changed.
	SetViews(ctx context.Context, views map[int64]int64) (int64, error)
}

// ViewSource tells how many different visitors each event has had.
type ViewSource interface {
	Views(ctx context.Context, ids []int64) (map[int64]int64, error)
}

// ViewSync copies the views of every published event from the statistics into
// the events' own table. stats-service stays the source of truth; the copy is
// what makes it possible to order and page a list by views in SQL.
//
// A sync reads every published event, so its cost grows with their number. That
// is fine for thousands of events; far beyond that, the statistics would have
// to tell which pages have changed since the last sync.
type ViewSync struct {
	store    ViewStore
	stats    ViewSource
	log      *slog.Logger
	batch    int
	observer SyncObserver
	now      func() time.Time
}

// SyncObserver is told how each sync went, for metrics.
type SyncObserver interface {
	// Synced reports a finished sync: how long it took, how many events it
	// changed, and the error if it failed.
	Synced(took time.Duration, changed int64, err error)
}

// SyncOption customizes a ViewSync.
type SyncOption func(*ViewSync)

// WithSyncObserver reports the outcome of every sync to o.
func WithSyncObserver(o SyncObserver) SyncOption {
	return func(v *ViewSync) { v.observer = o }
}

// NewViewSync returns a ViewSync that moves views from stats to store.
func NewViewSync(store ViewStore, stats ViewSource, log *slog.Logger, opts ...SyncOption) *ViewSync {
	v := &ViewSync{store: store, stats: stats, log: log, batch: syncBatch, now: time.Now}
	for _, opt := range opts {
		opt(v)
	}
	return v
}

// Sync refreshes the views of all published events and returns how many events
// changed. If the statistics fail, the views stay as they were from that
// batch on; the next sync tries again.
func (v *ViewSync) Sync(ctx context.Context) (int64, error) {
	start := v.now()
	changed, err := v.sync(ctx)
	// A sync cut short by shutdown is not a failure worth reporting.
	if v.observer != nil && ctx.Err() == nil {
		v.observer.Synced(v.now().Sub(start), changed, err)
	}
	return changed, err
}

func (v *ViewSync) sync(ctx context.Context) (int64, error) {
	var (
		after   int64
		changed int64
	)
	for {
		ids, err := v.store.PublishedIDs(ctx, after, v.batch)
		if err != nil {
			return changed, fmt.Errorf("list published events: %w", err)
		}
		if len(ids) == 0 {
			return changed, nil
		}
		views, err := v.stats.Views(ctx, ids)
		if err != nil {
			return changed, fmt.Errorf("read views: %w", err)
		}
		// An event the statistics do not mention has no visitors.
		all := make(map[int64]int64, len(ids))
		for _, id := range ids {
			all[id] = views[id]
		}
		n, err := v.store.SetViews(ctx, all)
		if err != nil {
			return changed, fmt.Errorf("store views: %w", err)
		}
		changed += n
		after = ids[len(ids)-1]
	}
}

// Run syncs at once and then every interval, until ctx is canceled. A failed
// sync is logged and does not stop the loop: the statistics may come back.
func (v *ViewSync) Run(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		changed, err := v.Sync(ctx)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			v.log.WarnContext(ctx, "sync views", "err", err)
		case changed > 0:
			v.log.DebugContext(ctx, "views synced", "changed", changed)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
