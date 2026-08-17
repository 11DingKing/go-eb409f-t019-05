package worker

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"microgrid-dispatch/internal/config"
)

type mockTicker struct {
	count atomic.Int64
}

func (m *mockTicker) BackgroundTick() {
	m.count.Add(1)
}

func TestWorker_RunsAndStopsOnCancel(t *testing.T) {
	mock := &mockTicker{}
	cfg := config.Default()
	cfg.WorkerTickInterval = 10 * time.Millisecond
	w := New(mock, cfg)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		w.Run(ctx)
		close(done)
	}()

	// Wait for at least the immediate tick + one ticker tick.
	time.Sleep(55 * time.Millisecond)
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not stop after cancel")
	}

	if mock.count.Load() < 2 {
		t.Fatalf("expected at least 2 ticks, got %d", mock.count.Load())
	}

	before := mock.count.Load()
	time.Sleep(30 * time.Millisecond)
	if mock.count.Load() != before {
		t.Fatal("worker should not tick after cancel")
	}
}

func TestWorker_DefaultIntervalWhenZero(t *testing.T) {
	mock := &mockTicker{}
	cfg := config.Default()
	cfg.WorkerTickInterval = 0 // should fall back to 30s default
	w := New(mock, cfg)
	// Just verify Run doesn't panic with zero interval and the immediate tick fires.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		w.Run(ctx)
		close(done)
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	<-done
	if mock.count.Load() < 1 {
		t.Fatal("expected at least 1 immediate tick")
	}
}

// Ensure mockTicker satisfies the Ticker interface.
var _ Ticker = (*mockTicker)(nil)
