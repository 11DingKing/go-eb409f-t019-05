// Package worker drives the background maintenance loop for the microgrid
// dispatch system. On each tick it asks the service to schedule due
// inspections, defer inspections overlapping active repairs, and flag overdue
// work orders. The worker supports graceful cancellation via context.
package worker

import (
	"context"
	"time"

	"microgrid-dispatch/internal/config"
)

// Ticker is the service contract the worker calls on each tick.
type Ticker interface {
	BackgroundTick()
}

// Worker drives the background maintenance loop.
type Worker struct {
	svc Ticker
	cfg config.Config
}

// New creates a worker bound to the given service and configuration.
func New(svc Ticker, cfg config.Config) *Worker {
	return &Worker{svc: svc, cfg: cfg}
}

// Run blocks until ctx is cancelled, invoking BackgroundTick on each interval.
// The first tick is immediate so that inspections are scheduled without
// waiting for a full interval on boot.
func (w *Worker) Run(ctx context.Context) {
	interval := w.cfg.WorkerTickInterval
	if interval <= 0 {
		interval = 30 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	w.svc.BackgroundTick()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.svc.BackgroundTick()
		}
	}
}
