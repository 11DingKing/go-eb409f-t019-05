// Package service implements the application orchestration for the microgrid
// dispatch system. It owns the grid state machine and all in-memory domain
// collections, serialising every mutation through a single mutex so that
// concurrent HTTP requests and background worker ticks cannot corrupt state.
// After each mutation the service atomically persists a snapshot to disk.
package service

import (
	"fmt"
	"sort"
	"sync"
	"time"

	"microgrid-dispatch/internal/config"
	"microgrid-dispatch/internal/domain"
	"microgrid-dispatch/internal/store"
)

// StateSnapshot is a consistent, read-only view of the entire dispatch state
// returned to HTTP callers and the background worker.
type StateSnapshot struct {
	Grid        domain.GridSnapshot   `json:"grid"`
	Stations    []domain.Station      `json:"stations"`
	Cabins      []domain.BatteryCabin `json:"cabins"`
	Inspections []domain.Inspection   `json:"inspections"`
	WorkOrders  []domain.WorkOrder    `json:"work_orders"`
	Alarms      []domain.Alarm        `json:"alarms"`
}

// DispatchService is the application core.
type DispatchService struct {
	cfg   config.Config
	store *store.Store

	mu      sync.Mutex
	machine *domain.GridStateMachine
	now     func() time.Time

	stations    []domain.Station
	cabins      []domain.BatteryCabin
	inspections []domain.Inspection
	workOrders  []domain.WorkOrder
	alarms      []domain.Alarm

	seq int64
}

// New creates a service backed by the given configuration.
func New(cfg config.Config) (*DispatchService, error) {
	return NewWithClock(cfg, time.Now)
}

// NewWithClock is the testable constructor that injects a clock.
func NewWithClock(cfg config.Config, now func() time.Time) (*DispatchService, error) {
	if now == nil {
		now = time.Now
	}
	st, err := store.New(cfg.DataFile)
	if err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}
	svc := &DispatchService{
		cfg:   cfg,
		store: st,
		now:   now,
	}
	if err := svc.loadOrSeed(); err != nil {
		return nil, err
	}
	return svc, nil
}

func (s *DispatchService) loadOrSeed() error {
	state, err := s.store.Load()
	if err != nil {
		return fmt.Errorf("load state: %w", err)
	}
	s.machine = domain.NewGridStateMachine()
	if state.IsEmpty() {
		s.seed()
	} else {
		s.stations = state.Stations
		s.cabins = state.Cabins
		s.inspections = state.Inspections
		s.workOrders = state.WorkOrders
		s.alarms = state.Alarms
		s.machine.Restore(state.Grid)
	}
	return s.persist()
}

// seed populates the three field stations and their battery cabins. The
// grid-forming storage station carries two cabins: one healthy main branch and
// one with a low SOC to exercise the black-start guard rule.
func (s *DispatchService) seed() {
	s.stations = []domain.Station{
		{ID: "ST-GRID-01", Name: "构网型储能站", Type: domain.StationTypeGridFormingStorage, Voltage: 35, ImpactRank: 9},
		{ID: "ST-WIND-01", Name: "风电场", Type: domain.StationTypeWind, Voltage: 110, ImpactRank: 8},
		{ID: "ST-PV-01", Name: "光伏电站", Type: domain.StationTypePV, Voltage: 35, ImpactRank: 5},
	}
	s.cabins = []domain.BatteryCabin{
		{ID: "CABIN-01", StationID: "ST-GRID-01", Name: "构网型1号舱", SOC: 85.0, Temperature: 35.0, VoltageDiff: 10.0, Branch: domain.BranchMain, Status: domain.CabinStatusNormal},
		{ID: "CABIN-02", StationID: "ST-GRID-01", Name: "构网型2号舱", SOC: 12.0, Temperature: 36.0, VoltageDiff: 8.0, Branch: domain.BranchMain, Status: domain.CabinStatusNormal},
		{ID: "CABIN-03", StationID: "ST-WIND-01", Name: "风电储能舱", SOC: 70.0, Temperature: 33.0, VoltageDiff: 12.0, Branch: domain.BranchMain, Status: domain.CabinStatusNormal},
		{ID: "CABIN-04", StationID: "ST-PV-01", Name: "光伏储能舱", SOC: 60.0, Temperature: 37.0, VoltageDiff: 14.0, Branch: domain.BranchMain, Status: domain.CabinStatusNormal},
	}
}

// persist writes the full in-memory state to disk.
func (s *DispatchService) persist() error {
	return s.store.Commit(store.State{
		Stations:    s.stations,
		Cabins:      s.cabins,
		Grid:        s.machine.Snapshot(),
		Inspections: s.inspections,
		WorkOrders:  s.workOrders,
		Alarms:      s.alarms,
	})
}

// State returns a consistent snapshot of all domain state for external callers.
// The returned slices are copies so callers cannot mutate internal state.
func (s *DispatchService) State() StateSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return StateSnapshot{
		Grid:        s.machine.Snapshot(),
		Stations:    append([]domain.Station(nil), s.stations...),
		Cabins:      append([]domain.BatteryCabin(nil), s.cabins...),
		Inspections: append([]domain.Inspection(nil), s.inspections...),
		WorkOrders:  append([]domain.WorkOrder(nil), s.workOrders...),
		Alarms:      append([]domain.Alarm(nil), s.alarms...),
	}
}

// ---------------------------------------------------------------------------
// Grid operations: trip, black start, synchronisation
// ---------------------------------------------------------------------------

// TripLine records a single-circuit outgoing line trip. It is idempotent:
// a repeated trip while already tripped is a no-op.
func (s *DispatchService) TripLine() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.machine.State() == domain.StateTripped {
		return nil
	}
	if err := s.machine.Apply(domain.EventTrip); err != nil {
		return err
	}
	return s.persist()
}

// BlackStart initiates the black-start sequence from the tripped state. It
// selects a grid-forming cabin with sufficient state-of-charge and activates
// the healthy converter branch. The call is idempotent if a black start is
// already in progress or the island is already running off-grid.
func (s *DispatchService) BlackStart() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch s.machine.State() {
	case domain.StateBlackStarting, domain.StateOffGridRunning:
		return nil
	}
	if !s.machine.CanBlackStart() {
		return fmt.Errorf("black start not permitted in state %s: %w", s.machine.State(), domain.ErrMutuallyExclusive)
	}
	cabin, branch, err := s.selectBlackStartCabin()
	if err != nil {
		return err
	}
	if err := s.machine.Apply(domain.EventBlackStart); err != nil {
		return err
	}
	cabin.Activate(branch)
	snap := s.machine.Snapshot()
	snap.ActiveCabinID = cabin.ID
	snap.ActiveBranch = branch
	s.machine.Restore(snap)
	return s.persist()
}

// CompleteBlackStart records the outcome of the field black-start operation.
// On success the island enters stable off-grid running. On failure the active
// branch is marked faulty and the service automatically switches to the backup
// branch for a retry; when all branches are exhausted the grid enters the
// faulted state and a critical alarm is raised.
func (s *DispatchService) CompleteBlackStart(success bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.machine.State() != domain.StateBlackStarting {
		return fmt.Errorf("not in black start state (current: %s)", s.machine.State())
	}
	if success {
		if err := s.machine.Apply(domain.EventBlackStartOK); err != nil {
			return err
		}
		return s.persist()
	}

	snap := s.machine.Snapshot()
	cabin := s.findCabin(snap.ActiveCabinID)
	if cabin != nil {
		if snap.ActiveBranch == domain.BranchMain {
			cabin.MainBranchFaulty = true
		} else {
			cabin.BackupBranchFaulty = true
		}
	}
	if err := s.machine.Apply(domain.EventBlackStartFail); err != nil {
		return err
	}
	snap = s.machine.Snapshot()

	// Attempt to switch to the alternate branch for a retry.
	if cabin != nil && snap.BlackStartAttempts < s.cfg.BlackStartMaxRetries {
		if snap.ActiveBranch == domain.BranchMain && !cabin.BackupBranchFaulty {
			cabin.SwitchBranch()
			snap.ActiveBranch = cabin.Branch
			s.machine.Restore(snap)
			s.raiseAlarm(domain.AlarmSourceBlackStart, domain.AlarmSeverityWarning,
				"main branch failed; switched to backup branch", "blackstart-retry-"+cabin.ID, s.now())
			return s.persist()
		}
	}

	// No usable alternate branch or retries exhausted.
	if err := s.machine.Apply(domain.EventFault); err != nil {
		return err
	}
	refID := "blackstart-fault"
	if cabin != nil {
		refID = "blackstart-fault-" + cabin.ID
	}
	s.raiseAlarm(domain.AlarmSourceBlackStart, domain.AlarmSeverityCritical,
		"black start exhausted all branches", refID, s.now())
	return s.persist()
}

// StartSync begins automatic synchronisation from a stable off-grid island.
// It enforces the mutual-exclusion rule: sync may only start from off-grid
// running. The call is idempotent if synchronisation is already in progress.
func (s *DispatchService) StartSync() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.machine.State() == domain.StateSynchronizing {
		return nil
	}
	if !s.machine.CanSync() {
		return fmt.Errorf("sync not permitted in state %s: %w", s.machine.State(), domain.ErrMutuallyExclusive)
	}
	if err := s.machine.Apply(domain.EventSync); err != nil {
		return err
	}
	return s.persist()
}

// CompleteSync records the outcome of the synchronisation attempt. On success
// the island reconnects to the grid and load-shedding stops. On failure the
// grid reverts to off-grid running without interrupting served loads, and a
// warning alarm is raised.
func (s *DispatchService) CompleteSync(success bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.machine.State() != domain.StateSynchronizing {
		return fmt.Errorf("not in synchronizing state (current: %s)", s.machine.State())
	}
	if success {
		if err := s.machine.Apply(domain.EventSyncOK); err != nil {
			return err
		}
		return s.persist()
	}
	if err := s.machine.Apply(domain.EventSyncFail); err != nil {
		return err
	}
	s.raiseAlarm(domain.AlarmSourceSync, domain.AlarmSeverityWarning,
		"synchronisation failed; reverted to off-grid operation", "sync-fail", s.now())
	return s.persist()
}

// Reset clears a faulted grid state and cabin fault flags so a fresh recovery
// cycle can begin. Only valid from the faulted state.
func (s *DispatchService) Reset() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.machine.Apply(domain.EventReset); err != nil {
		return err
	}
	for i := range s.cabins {
		s.cabins[i].MainBranchFaulty = false
		s.cabins[i].BackupBranchFaulty = false
		s.cabins[i].Active = false
	}
	return s.persist()
}

func (s *DispatchService) selectBlackStartCabin() (*domain.BatteryCabin, domain.BatteryBranch, error) {
	for i := range s.cabins {
		cabin := &s.cabins[i]
		station := s.findStation(cabin.StationID)
		if station == nil || !station.IsGridForming() {
			continue
		}
		if !cabin.CanBlackStart(s.cfg.StorageThresholdPercent) {
			continue
		}
		if !cabin.MainBranchFaulty {
			return cabin, domain.BranchMain, nil
		}
		if !cabin.BackupBranchFaulty {
			return cabin, domain.BranchBackup, nil
		}
	}
	return nil, "", fmt.Errorf("no grid-forming cabin available for black start (SOC floor %.0f%%)", s.cfg.StorageThresholdPercent)
}

// ---------------------------------------------------------------------------
// Cabin telemetry
// ---------------------------------------------------------------------------

// UpdateCabinTelemetry updates a cabin's SOC, temperature and voltage diff,
// re-evaluating its health status. Used by field telemetry ingest.
func (s *DispatchService) UpdateCabinTelemetry(cabinID string, soc, temp, vdiff float64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cabin := s.findCabin(cabinID)
	if cabin == nil {
		return fmt.Errorf("cabin %s not found", cabinID)
	}
	cabin.SOC = soc
	cabin.Temperature = temp
	cabin.VoltageDiff = vdiff
	if cabin.IsAbnormal(s.cfg.MaxTemperatureCelsius, s.cfg.MaxVoltageDiffVolts) {
		cabin.Status = domain.CabinStatusAbnormal
	} else {
		cabin.Status = domain.CabinStatusNormal
	}
	return s.persist()
}

// ---------------------------------------------------------------------------
// Anomaly reporting and work orders
// ---------------------------------------------------------------------------

// ReportAnomaly creates an anomaly work order for a cabin and marks the cabin
// abnormal. Dispatch and close deadlines are anchored at the current time per
// the operating rules (4h dispatch, 24h closure).
func (s *DispatchService) ReportAnomaly(cabinID, reason string) (domain.WorkOrder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cabin := s.findCabin(cabinID)
	if cabin == nil {
		return domain.WorkOrder{}, fmt.Errorf("cabin %s not found", cabinID)
	}
	station := s.findStation(cabin.StationID)
	if station == nil {
		return domain.WorkOrder{}, fmt.Errorf("station %s not found", cabin.StationID)
	}
	now := s.now()
	wo := domain.NewWorkOrder(
		s.nextID("WO"), cabinID, *station, domain.WorkOrderTypeAnomaly, reason, now,
		s.cfg.WorkOrderDispatchWindow, s.cfg.WorkOrderCloseWindow,
	)
	s.workOrders = append(s.workOrders, wo)
	cabin.Status = domain.CabinStatusAbnormal
	return wo, s.persist()
}

// DispatchWorkOrder assigns a crew to an open work order. Idempotent for
// already-dispatched or closed orders.
func (s *DispatchService) DispatchWorkOrder(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	wo := s.findWorkOrder(id)
	if wo == nil {
		return fmt.Errorf("work order %s not found", id)
	}
	if wo.Status != domain.WorkOrderStatusOpen {
		return nil
	}
	if err := wo.Dispatch(s.now()); err != nil {
		return err
	}
	return s.persist()
}

// CloseWorkOrder closes a dispatched work order. Idempotent for closed orders.
func (s *DispatchService) CloseWorkOrder(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	wo := s.findWorkOrder(id)
	if wo == nil {
		return fmt.Errorf("work order %s not found", id)
	}
	if wo.Status == domain.WorkOrderStatusClosed {
		return nil
	}
	if err := wo.Close(s.now()); err != nil {
		return err
	}
	return s.persist()
}

// WorkOrder retrieves a single work order by ID.
func (s *DispatchService) WorkOrder(id string) (domain.WorkOrder, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	wo := s.findWorkOrder(id)
	if wo == nil {
		return domain.WorkOrder{}, false
	}
	return *wo, true
}

// PendingWorkOrdersByPriority returns open work orders sorted by descending
// priority (voltage rank then FIFO), implementing the concurrent-anomaly queue.
func (s *DispatchService) PendingWorkOrdersByPriority() []domain.WorkOrder {
	s.mu.Lock()
	defer s.mu.Unlock()
	var open []domain.WorkOrder
	for _, wo := range s.workOrders {
		if wo.Status == domain.WorkOrderStatusOpen {
			open = append(open, wo)
		}
	}
	sort.Sort(domain.ByPriorityDesc(open))
	return open
}

// ---------------------------------------------------------------------------
// Inspections
// ---------------------------------------------------------------------------

// ScheduleInspection creates a pending inspection for a cabin at the given
// time. If a repair crew is active for the same cabin during the inspection
// window the inspection is automatically deferred to a later slot.
func (s *DispatchService) ScheduleInspection(cabinID string, at time.Time) (domain.Inspection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cabin := s.findCabin(cabinID)
	if cabin == nil {
		return domain.Inspection{}, fmt.Errorf("cabin %s not found", cabinID)
	}
	insp := domain.NewInspection(s.nextID("INS"), cabinID, at, s.cfg.InspectionDuration)
	if s.inspectionOverlapsRepair(insp) {
		if err := insp.Defer(at.Add(s.cfg.InspectionInterval)); err != nil {
			return domain.Inspection{}, err
		}
	}
	s.inspections = append(s.inspections, insp)
	return insp, s.persist()
}

// CompleteInspection records findings and, if any finding is abnormal, raises
// an anomaly work order within the ten-minute report window.
func (s *DispatchService) CompleteInspection(id string, findings []domain.Finding) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	insp := s.findInspection(id)
	if insp == nil {
		return fmt.Errorf("inspection %s not found", id)
	}
	if err := insp.Complete(s.now(), findings); err != nil {
		return err
	}
	if insp.HasAbnormalFinding() {
		cabin := s.findCabin(insp.CabinID)
		if cabin != nil {
			station := s.findStation(cabin.StationID)
			if station != nil {
				wo := domain.NewWorkOrder(
					s.nextID("WO"), insp.CabinID, *station, domain.WorkOrderTypeAnomaly,
					"abnormal finding during inspection", s.now(),
					s.cfg.WorkOrderDispatchWindow, s.cfg.WorkOrderCloseWindow,
				)
				s.workOrders = append(s.workOrders, wo)
			}
		}
	}
	return s.persist()
}

// inspectionOverlapsRepair reports whether the given pending inspection's time
// window intersects any active repair (dispatched work order) for the same
// cabin. This drives the "巡检自动顺延" rule.
func (s *DispatchService) inspectionOverlapsRepair(insp domain.Inspection) bool {
	start, end := insp.Window()
	for i := range s.workOrders {
		wo := &s.workOrders[i]
		if wo.CabinID != insp.CabinID || wo.Status != domain.WorkOrderStatusDispatched {
			continue
		}
		repairStart := wo.CreatedAt
		if wo.DispatchedAt != nil {
			repairStart = *wo.DispatchedAt
		}
		if wo.ClosedAt != nil {
			repairEnd := *wo.ClosedAt
			if start.Before(repairEnd) && repairStart.Before(end) {
				return true
			}
			continue
		}
		// Ongoing repair: crew busy from repairStart forward.
		if repairStart.Before(end) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Background tick (called by the worker)
// ---------------------------------------------------------------------------

// BackgroundTick is invoked by the worker on each interval. It defers
// inspections that now overlap an active repair, schedules due periodic
// inspections, and raises alarms for work orders that have breached their
// dispatch or closure deadlines.
func (s *DispatchService) BackgroundTick() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()

	// Defer pending inspections that now overlap an active repair.
	for i := range s.inspections {
		if s.inspections[i].Status != domain.InspectionStatusPending {
			continue
		}
		if s.inspectionOverlapsRepair(s.inspections[i]) {
			_ = s.inspections[i].Defer(s.inspections[i].ScheduledAt.Add(s.cfg.InspectionInterval))
		}
	}

	// Schedule due periodic inspections.
	s.scheduleDueInspections(now)

	// Flag overdue work orders (deduplicated via RefID).
	for i := range s.workOrders {
		wo := &s.workOrders[i]
		if wo.IsDispatchOverdue(now) {
			s.raiseAlarmOnce(domain.AlarmSourceWorkOrder, domain.AlarmSeverityWarning,
				fmt.Sprintf("work order %s missed its dispatch deadline", wo.ID),
				"dispatch-overdue-"+wo.ID, now)
		}
		if wo.IsCloseOverdue(now) {
			s.raiseAlarmOnce(domain.AlarmSourceWorkOrder, domain.AlarmSeverityCritical,
				fmt.Sprintf("work order %s missed its closure deadline", wo.ID),
				"close-overdue-"+wo.ID, now)
		}
	}

	_ = s.persist()
}

// scheduleDueInspections creates a new pending inspection for each cabin whose
// last scheduled inspection is older than the inspection interval (or has
// never been inspected). Cabins with a pending inspection are skipped.
func (s *DispatchService) scheduleDueInspections(now time.Time) {
	for i := range s.cabins {
		cabin := &s.cabins[i]
		var lastAt time.Time
		hasPending := false
		for j := range s.inspections {
			insp := &s.inspections[j]
			if insp.CabinID != cabin.ID {
				continue
			}
			if insp.Status == domain.InspectionStatusPending {
				hasPending = true
			}
			if insp.ScheduledAt.After(lastAt) {
				lastAt = insp.ScheduledAt
			}
		}
		if hasPending {
			continue
		}
		nextAt := now
		if !lastAt.IsZero() {
			nextAt = lastAt.Add(s.cfg.InspectionInterval)
		}
		if nextAt.After(now) {
			continue
		}
		insp := domain.NewInspection(s.nextID("INS"), cabin.ID, nextAt, s.cfg.InspectionDuration)
		if s.inspectionOverlapsRepair(insp) {
			_ = insp.Defer(nextAt.Add(s.cfg.InspectionInterval))
		}
		s.inspections = append(s.inspections, insp)
	}
}

// ---------------------------------------------------------------------------
// Alarms
// ---------------------------------------------------------------------------

// AcknowledgeAlarm marks an alarm as acknowledged by an operator.
func (s *DispatchService) AcknowledgeAlarm(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.alarms {
		if s.alarms[i].ID == id {
			s.alarms[i].Acknowledge()
			return s.persist()
		}
	}
	return fmt.Errorf("alarm %s not found", id)
}

func (s *DispatchService) raiseAlarm(source domain.AlarmSource, severity domain.AlarmSeverity, message, refID string, at time.Time) {
	s.alarms = append(s.alarms, domain.NewAlarm(s.nextID("ALM"), refID, source, severity, message, at))
}

func (s *DispatchService) raiseAlarmOnce(source domain.AlarmSource, severity domain.AlarmSeverity, message, refID string, at time.Time) {
	for _, a := range s.alarms {
		if a.Source == source && a.RefID == refID {
			return
		}
	}
	s.raiseAlarm(source, severity, message, refID, at)
}

// ---------------------------------------------------------------------------
// Internal lookups
// ---------------------------------------------------------------------------

func (s *DispatchService) findCabin(id string) *domain.BatteryCabin {
	for i := range s.cabins {
		if s.cabins[i].ID == id {
			return &s.cabins[i]
		}
	}
	return nil
}

func (s *DispatchService) findStation(id string) *domain.Station {
	for i := range s.stations {
		if s.stations[i].ID == id {
			return &s.stations[i]
		}
	}
	return nil
}

func (s *DispatchService) findWorkOrder(id string) *domain.WorkOrder {
	for i := range s.workOrders {
		if s.workOrders[i].ID == id {
			return &s.workOrders[i]
		}
	}
	return nil
}

func (s *DispatchService) findInspection(id string) *domain.Inspection {
	for i := range s.inspections {
		if s.inspections[i].ID == id {
			return &s.inspections[i]
		}
	}
	return nil
}

func (s *DispatchService) nextID(prefix string) string {
	s.seq++
	return fmt.Sprintf("%s-%d", prefix, s.seq)
}
