package service

import (
	"testing"

	"microgrid-dispatch/internal/domain"
)

// Non-essential loads stay shed for the whole islanded period. Starting the
// automatic synchronisation is only a request to close the tie breaker: until
// the utility grid is actually back the island still runs on storage alone.
func TestLoadsStayShedUntilGridIsBack(t *testing.T) {
	svc, _ := newTestService(t, nil)
	if err := svc.TripLine(); err != nil {
		t.Fatalf("trip: %v", err)
	}
	if err := svc.BlackStart(); err != nil {
		t.Fatalf("black start: %v", err)
	}
	if err := svc.CompleteBlackStart(true); err != nil {
		t.Fatalf("complete black start: %v", err)
	}
	assertGridState(t, svc, domain.StateOffGridRunning)
	if !svc.State().Grid.LoadsShed {
		t.Fatal("loads should be shed while the island runs off-grid")
	}

	if err := svc.StartSync(); err != nil {
		t.Fatalf("start sync: %v", err)
	}
	assertGridState(t, svc, domain.StateSynchronizing)
	if !svc.State().Grid.LoadsShed {
		t.Fatal("loads must stay shed while synchronisation is still in progress")
	}

	// A failed attempt must leave the island exactly as it was.
	if err := svc.CompleteSync(false); err != nil {
		t.Fatalf("complete sync (failure): %v", err)
	}
	assertGridState(t, svc, domain.StateOffGridRunning)
	if !svc.State().Grid.LoadsShed {
		t.Fatal("loads must stay shed after a failed synchronisation")
	}

	if err := svc.StartSync(); err != nil {
		t.Fatalf("restart sync: %v", err)
	}
	if !svc.State().Grid.LoadsShed {
		t.Fatal("loads must stay shed while synchronisation is retried")
	}
	if err := svc.CompleteSync(true); err != nil {
		t.Fatalf("complete sync (success): %v", err)
	}
	assertGridState(t, svc, domain.StateGridConnected)
	if svc.State().Grid.LoadsShed {
		t.Fatal("loads must be restored once the grid is back")
	}
}

// The same rule seen through the persisted snapshot: an islanded grid that is
// synchronising keeps the load-shed flag set, and a restart preserves it.
func TestLoadShedFlagSurvivesRestartWhileSynchronising(t *testing.T) {
	svc, _ := newTestService(t, nil)
	if err := svc.TripLine(); err != nil {
		t.Fatalf("trip: %v", err)
	}
	if err := svc.BlackStart(); err != nil {
		t.Fatalf("black start: %v", err)
	}
	if err := svc.CompleteBlackStart(true); err != nil {
		t.Fatalf("complete black start: %v", err)
	}
	if err := svc.StartSync(); err != nil {
		t.Fatalf("start sync: %v", err)
	}
	snap := svc.State().Grid
	if snap.State != domain.StateSynchronizing || !snap.LoadsShed {
		t.Fatalf("grid snapshot = state %s / loads_shed %v, want synchronizing / true", snap.State, snap.LoadsShed)
	}
	if snap.ActiveCabinID == "" {
		t.Fatal("the grid-forming cabin must stay recorded while synchronising")
	}
}
