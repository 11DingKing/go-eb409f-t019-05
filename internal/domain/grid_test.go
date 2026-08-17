package domain

import (
	"errors"
	"testing"
	"time"
)

func TestGridStateMachine_HappyPath(t *testing.T) {
	m := NewGridStateMachine()
	assertState(t, m, StateGridConnected)

	mustApply(t, m, EventTrip)
	assertState(t, m, StateTripped)

	mustApply(t, m, EventBlackStart)
	assertState(t, m, StateBlackStarting)

	mustApply(t, m, EventBlackStartOK)
	assertState(t, m, StateOffGridRunning)
	if !m.Snapshot().LoadsShed {
		t.Fatal("non-essential loads should be shed during off-grid running")
	}

	mustApply(t, m, EventSync)
	assertState(t, m, StateSynchronizing)

	mustApply(t, m, EventSyncOK)
	assertState(t, m, StateGridConnected)
	if m.Snapshot().LoadsShed {
		t.Fatal("loads should be restored after grid reconnection")
	}
}

func TestGridStateMachine_MutualExclusion(t *testing.T) {
	t.Run("black start rejected while synchronizing", func(t *testing.T) {
		m := newMachineAt(StateSynchronizing)
		err := m.Apply(EventBlackStart)
		if !errors.Is(err, ErrMutuallyExclusive) {
			t.Fatalf("expected ErrMutuallyExclusive, got %v", err)
		}
	})
	t.Run("sync rejected while black starting", func(t *testing.T) {
		m := newMachineAt(StateBlackStarting)
		err := m.Apply(EventSync)
		if !errors.Is(err, ErrMutuallyExclusive) {
			t.Fatalf("expected ErrMutuallyExclusive, got %v", err)
		}
	})
}

func TestGridStateMachine_FailureRecovery(t *testing.T) {
	t.Run("sync fail reverts to off-grid", func(t *testing.T) {
		m := newMachineAt(StateSynchronizing)
		mustApply(t, m, EventSyncFail)
		assertState(t, m, StateOffGridRunning)
		if !m.Snapshot().LoadsShed {
			t.Fatal("loads should remain shed after sync failure")
		}
	})
	t.Run("black start fail stays in black starting and counts attempts", func(t *testing.T) {
		m := newMachineAt(StateBlackStarting)
		mustApply(t, m, EventBlackStartFail)
		assertState(t, m, StateBlackStarting)
		if m.Snapshot().BlackStartAttempts != 1 {
			t.Fatalf("expected 1 attempt, got %d", m.Snapshot().BlackStartAttempts)
		}
	})
}

func TestGridStateMachine_FaultAndReset(t *testing.T) {
	m := newMachineAt(StateBlackStarting)
	mustApply(t, m, EventFault)
	assertState(t, m, StateFaulted)
	mustApply(t, m, EventReset)
	assertState(t, m, StateGridConnected)
}

func TestGridStateMachine_InvalidTransitions(t *testing.T) {
	cases := []struct {
		from  GridState
		event GridEvent
	}{
		{StateGridConnected, EventBlackStart},
		{StateGridConnected, EventSync},
		{StateOffGridRunning, EventBlackStart},
		{StateSynchronizing, EventTrip},
	}
	for _, tc := range cases {
		m := newMachineAt(tc.from)
		err := m.Apply(tc.event)
		if err == nil {
			t.Errorf("from %s with %s: expected error, got nil", tc.from, tc.event)
		}
	}
}

func TestGridStateMachine_RestorePreservesSnapshot(t *testing.T) {
	m := NewGridStateMachine()
	snap := GridSnapshot{
		State:              StateOffGridRunning,
		ActiveCabinID:      "CABIN-01",
		ActiveBranch:       BranchBackup,
		BlackStartAttempts: 2,
		LoadsShed:          true,
		UpdatedAt:          time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	m.Restore(snap)
	got := m.Snapshot()
	if got.State != snap.State || got.ActiveCabinID != snap.ActiveCabinID ||
		got.BlackStartAttempts != snap.BlackStartAttempts || !got.LoadsShed {
		t.Fatalf("restore did not preserve snapshot: %+v", got)
	}
}

// helpers

func assertState(t *testing.T, m *GridStateMachine, want GridState) {
	t.Helper()
	if got := m.State(); got != want {
		t.Fatalf("state = %s, want %s", got, want)
	}
}

func mustApply(t *testing.T, m *GridStateMachine, ev GridEvent) {
	t.Helper()
	if err := m.Apply(ev); err != nil {
		t.Fatalf("apply %s: %v", ev, err)
	}
}

func newMachineAt(state GridState) *GridStateMachine {
	m := NewGridStateMachine()
	m.Restore(GridSnapshot{State: state, UpdatedAt: time.Now()})
	return m
}
