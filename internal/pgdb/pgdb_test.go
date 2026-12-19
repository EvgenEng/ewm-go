package pgdb_test

import (
	"context"
	"testing"
	"time"

	"github.com/EvgenEng/ewm-go/internal/pgdb"
)

func TestConnectGivesUpAfterWait(t *testing.T) {
	start := time.Now()
	_, err := pgdb.Connect(context.Background(), "postgres://postgres@127.0.0.1:1/x?connect_timeout=1", time.Second)
	if err == nil {
		t.Fatal("Connect succeeded against a closed port")
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("Connect took %v, want it to give up soon after the wait", elapsed)
	}
}

func TestConnectStopsWhenContextIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := pgdb.Connect(ctx, "postgres://postgres@127.0.0.1:1/x", time.Minute); err == nil {
		t.Error("Connect succeeded with a canceled context")
	}
}

func TestConnectRejectsMalformedURL(t *testing.T) {
	if _, err := pgdb.Connect(context.Background(), "://nonsense", time.Second); err == nil {
		t.Error("Connect accepted a malformed URL")
	}
}
