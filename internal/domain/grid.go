package domain

import (
	"errors"
	"fmt"
	"time"
)

// GridState enumerates the operating modes of the microgrid tie line.
type GridState string

const (
	// StateGridConnected: normal parallel operation with the utility grid.
	StateGridConnected GridState = "grid_connected"
	// StateTripped: the single outgoing line has tripped and the network is de-energised.
	StateTripped GridState = "tripped"
	// StateBlackStarting: grid-forming storage is energising the islanded network.
	StateBlackStarting GridState = "black_starting"
	// StateOffGridRunning: the island is stable on storage with non-essential loads shed.
	StateOffGridRunning GridState = "off_grid_running"
	// StateSynchronizing: automatic synchronisation to the grid is in progress.
	StateSynchronizing GridState = "synchronizing"
	// StateFaulted: black start exhausted all branches and manual reset is required.
	StateFaulted GridState = "faulted"
)

// GridEvent is an input that drives a state transition.
type GridEvent string

const (
	EventTrip           GridEvent = "trip"
	EventBlackStart     GridEvent = "black_start"
	EventBlackStartOK   GridEvent = "black_start_ok"
	EventBlackStartFail GridEvent = "black_start_fail"
	EventFault          GridEvent = "fault"
	EventSync           GridEvent = "sync"
	EventSyncOK         GridEvent = "sync_ok"
	EventSyncFail       GridEvent = "sync_fail"
	EventReset          GridEvent = "reset"
)

// Errors surfaced by the state machine.
var (
	ErrInvalidTransition = errors.New("invalid grid state transition")
	ErrMutuallyExclusive = errors.New("operation is mutually exclusive with the current grid state")
)

// transitionTable encodes the legal (state, event) -> next-state pairs. It is
// the single source of truth for the state flow and is unit-tested in full.
var transitionTable = map[GridState]map[GridEvent]GridState{
	StateGridConnected: {
		EventTrip: StateTripped,
	},
	StateTripped: {
		EventBlackStart: StateBlackStarting,
	},
	StateBlackStarting: {
		EventBlackStartOK:   StateOffGridRunning,
		EventBlackStartFail: StateBlackStarting,
		EventFault:          StateFaulted,
	},
	StateOffGridRunning: {
		EventSync: StateSynchronizing,
		EventTrip: StateTripped,
	},
	StateSynchronizing: {
		EventSyncOK:   StateGridConnected,
		EventSyncFail: StateOffGridRunning,
	},
	StateFaulted: {
		EventReset: StateGridConnected,
	},
}

// GridSnapshot is the persisted, observable view of grid operating state.
type GridSnapshot struct {
	State              GridState     `json:"state"`
	ActiveCabinID      string        `json:"active_cabin_id"`
	ActiveBranch       BatteryBranch `json:"active_branch"`
	BlackStartAttempts int           `json:"black_start_attempts"`
	LoadsShed          bool          `json:"loads_shed"`
	UpdatedAt          time.Time     `json:"updated_at"`
}

// GridStateMachine enforces the legal transitions and the mutual-exclusion
// rule between black start and grid synchronisation. It is concurrency-safe
// because callers (the dispatch service) serialise access with a mutex; the
// machine itself stays pure for testability.
type GridStateMachine struct {
	snap GridSnapshot
}

// NewGridStateMachine creates a machine in the normal grid-connected state.
func NewGridStateMachine() *GridStateMachine {
	return &GridStateMachine{snap: GridSnapshot{State: StateGridConnected, UpdatedAt: time.Now()}}
}

// State returns the current operating mode.
func (m *GridStateMachine) State() GridState { return m.snap.State }

// Snapshot returns a value copy of the observable state.
func (m *GridStateMachine) Snapshot() GridSnapshot { return m.snap }

// Restore replaces internal state from a persisted snapshot.
func (m *GridStateMachine) Restore(s GridSnapshot) {
	prev := s
	if prev.UpdatedAt.IsZero() {
		prev.UpdatedAt = time.Now()
	}
	m.snap = prev
}

// CanBlackStart enforces the mutex rule: a fresh black start may only begin
// from the tripped state. In particular it is rejected while a synchronisation
// attempt is in flight ("同期未完成前不得再次触发黑启动") and while a black
// start is already running.
func (m *GridStateMachine) CanBlackStart() bool {
	return m.snap.State == StateTripped
}

// CanSync reports whether auto-synchronisation may begin, which requires a
// stable off-grid island.
func (m *GridStateMachine) CanSync() bool {
	return m.snap.State == StateOffGridRunning
}

// Apply validates and commits an event, returning an error for illegal moves.
// Mutually-exclusive operations are rejected before the transition table is
// consulted so that the error is semantically distinct from a generic miss.
func (m *GridStateMachine) Apply(ev GridEvent) error {
	switch ev {
	case EventBlackStart:
		if m.snap.State != StateTripped {
			return ErrMutuallyExclusive
		}
	case EventSync:
		if m.snap.State != StateOffGridRunning {
			return ErrMutuallyExclusive
		}
	}
	transitions, ok := transitionTable[m.snap.State]
	if !ok {
		return fmt.Errorf("%w: no transitions from %s", ErrInvalidTransition, m.snap.State)
	}
	next, ok := transitions[ev]
	if !ok {
		return fmt.Errorf("%w: %s -/-> %s", ErrInvalidTransition, m.snap.State, ev)
	}
	m.applySideEffects(ev, next)
	return nil
}

// applySideEffects updates derived fields such as attempt counters and the
// non-essential load-shed flag. Keeping these here guarantees the snapshot
// stays consistent with the state regardless of which caller drives events.
func (m *GridStateMachine) applySideEffects(ev GridEvent, next GridState) {
	switch ev {
	case EventBlackStart:
		m.snap.BlackStartAttempts = 0
	case EventBlackStartFail:
		m.snap.BlackStartAttempts++
	case EventSyncOK:
		m.snap.BlackStartAttempts = 0
	}
	switch next {
	case StateOffGridRunning:
		// During islanding, non-essential (non-guaranteed-supply) loads are shed.
		m.snap.LoadsShed = true
	case StateSynchronizing:
		// Synchronisation only requests the tie-breaker close; until the grid is
		// actually reconnected the island still runs on storage alone, so the
		// non-essential loads must stay shed. The active grid-forming cabin and
		// branch are intentionally left untouched so the island is not dropped
		// mid-sync.
		m.snap.LoadsShed = true
	case StateGridConnected:
		m.snap.LoadsShed = false
		m.snap.ActiveCabinID = ""
		m.snap.ActiveBranch = ""
	}
	m.snap.State = next
	m.snap.UpdatedAt = time.Now()
}
