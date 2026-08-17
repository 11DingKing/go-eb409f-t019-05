package service

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"microgrid-dispatch/internal/config"
	"microgrid-dispatch/internal/domain"
)

// fakeClock is a controllable clock for deterministic deadline tests.
type fakeClock struct {
	mu    sync.Mutex
	value time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{value: time.Date(2026, 8, 17, 10, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.value
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.value = c.value.Add(d)
	c.mu.Unlock()
}

func newTestService(t *testing.T, clk *fakeClock) (*DispatchService, *fakeClock) {
	t.Helper()
	if clk == nil {
		clk = newFakeClock()
	}
	cfg := config.Default()
	cfg.DataFile = filepath.Join(t.TempDir(), "state.json")
	cfg.BlackStartMaxRetries = 3
	cfg.InspectionInterval = time.Hour
	cfg.InspectionDuration = 15 * time.Minute
	cfg.WorkerTickInterval = 50 * time.Millisecond
	svc, err := NewWithClock(cfg, clk.now)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	return svc, clk
}

func assertGridState(t *testing.T, svc *DispatchService, want domain.GridState) {
	t.Helper()
	if got := svc.State().Grid.State; got != want {
		t.Fatalf("grid state = %s, want %s", got, want)
	}
}

func TestBlackStart_SuccessPath(t *testing.T) {
	svc, _ := newTestService(t, nil)
	if err := svc.TripLine(); err != nil {
		t.Fatalf("trip: %v", err)
	}
	assertGridState(t, svc, domain.StateTripped)

	if err := svc.BlackStart(); err != nil {
		t.Fatalf("black start: %v", err)
	}
	assertGridState(t, svc, domain.StateBlackStarting)
	snap := svc.State().Grid
	if snap.ActiveCabinID == "" || snap.ActiveBranch != domain.BranchMain {
		t.Fatalf("expected active main branch, got cabin=%s branch=%s", snap.ActiveCabinID, snap.ActiveBranch)
	}

	if err := svc.CompleteBlackStart(true); err != nil {
		t.Fatalf("complete black start: %v", err)
	}
	assertGridState(t, svc, domain.StateOffGridRunning)
	if !svc.State().Grid.LoadsShed {
		t.Fatal("loads should be shed off-grid")
	}

	if err := svc.StartSync(); err != nil {
		t.Fatalf("sync: %v", err)
	}
	assertGridState(t, svc, domain.StateSynchronizing)

	if err := svc.CompleteSync(true); err != nil {
		t.Fatalf("complete sync: %v", err)
	}
	assertGridState(t, svc, domain.StateGridConnected)
	if svc.State().Grid.LoadsShed {
		t.Fatal("loads should be restored after reconnection")
	}
}

func TestBlackStart_LowSOC_Rejected(t *testing.T) {
	svc, _ := newTestService(t, nil)
	for _, c := range svc.State().Cabins {
		if err := svc.UpdateCabinTelemetry(c.ID, 10.0, 30.0, 5.0); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.TripLine(); err != nil {
		t.Fatal(err)
	}
	err := svc.BlackStart()
	if err == nil {
		t.Fatal("expected black start to fail with low SOC")
	}
	if !strings.Contains(err.Error(), "SOC") {
		t.Fatalf("error should mention SOC: %v", err)
	}
}

func TestBlackStart_FailureRecovery_SwitchBackup(t *testing.T) {
	svc, _ := newTestService(t, nil)
	if err := svc.TripLine(); err != nil {
		t.Fatal(err)
	}
	if err := svc.BlackStart(); err != nil {
		t.Fatal(err)
	}
	snap := svc.State().Grid
	if snap.ActiveBranch != domain.BranchMain {
		t.Fatalf("expected main, got %s", snap.ActiveBranch)
	}

	// Fail main branch -> switch to backup.
	if err := svc.CompleteBlackStart(false); err != nil {
		t.Fatalf("fail black start: %v", err)
	}
	assertGridState(t, svc, domain.StateBlackStarting)
	snap = svc.State().Grid
	if snap.ActiveBranch != domain.BranchBackup {
		t.Fatalf("expected backup after fail, got %s", snap.ActiveBranch)
	}
	if snap.BlackStartAttempts != 1 {
		t.Fatalf("expected 1 attempt, got %d", snap.BlackStartAttempts)
	}

	// Verify a warning alarm was raised.
	hasWarning := false
	for _, a := range svc.State().Alarms {
		if a.Severity == domain.AlarmSeverityWarning && a.Source == domain.AlarmSourceBlackStart {
			hasWarning = true
		}
	}
	if !hasWarning {
		t.Fatal("expected warning alarm for branch switch")
	}

	// Retry succeeds on backup.
	if err := svc.CompleteBlackStart(true); err != nil {
		t.Fatalf("succeed black start: %v", err)
	}
	assertGridState(t, svc, domain.StateOffGridRunning)
}

func TestBlackStart_AllBranchesFaulty(t *testing.T) {
	svc, _ := newTestService(t, nil)
	if err := svc.TripLine(); err != nil {
		t.Fatal(err)
	}
	if err := svc.BlackStart(); err != nil {
		t.Fatal(err)
	}

	// Fail main.
	if err := svc.CompleteBlackStart(false); err != nil {
		t.Fatal(err)
	}
	assertGridState(t, svc, domain.StateBlackStarting)

	// Fail backup -> faulted.
	if err := svc.CompleteBlackStart(false); err != nil {
		t.Fatal(err)
	}
	assertGridState(t, svc, domain.StateFaulted)

	hasCritical := false
	for _, a := range svc.State().Alarms {
		if a.Severity == domain.AlarmSeverityCritical {
			hasCritical = true
		}
	}
	if !hasCritical {
		t.Fatal("expected critical alarm on fault")
	}

	// Reset clears fault and allows fresh cycle.
	if err := svc.Reset(); err != nil {
		t.Fatal(err)
	}
	assertGridState(t, svc, domain.StateGridConnected)
	cabin := svc.State().Cabins[0]
	if cabin.MainBranchFaulty {
		t.Fatal("reset should clear fault flags")
	}
}

func TestSync_FailureFallback(t *testing.T) {
	svc, _ := newTestService(t, nil)
	if err := svc.TripLine(); err != nil {
		t.Fatal(err)
	}
	if err := svc.BlackStart(); err != nil {
		t.Fatal(err)
	}
	if err := svc.CompleteBlackStart(true); err != nil {
		t.Fatal(err)
	}
	assertGridState(t, svc, domain.StateOffGridRunning)

	if err := svc.StartSync(); err != nil {
		t.Fatal(err)
	}
	assertGridState(t, svc, domain.StateSynchronizing)

	// Sync fails -> revert to off-grid.
	if err := svc.CompleteSync(false); err != nil {
		t.Fatal(err)
	}
	assertGridState(t, svc, domain.StateOffGridRunning)
	if !svc.State().Grid.LoadsShed {
		t.Fatal("loads should remain shed after sync failure (not interrupted)")
	}
}

func TestBlackStart_Idempotent(t *testing.T) {
	svc, _ := newTestService(t, nil)
	if err := svc.TripLine(); err != nil {
		t.Fatal(err)
	}
	if err := svc.BlackStart(); err != nil {
		t.Fatal(err)
	}
	// Second call should be a no-op.
	if err := svc.BlackStart(); err != nil {
		t.Fatalf("second black start should be no-op: %v", err)
	}
	assertGridState(t, svc, domain.StateBlackStarting)
}

func TestReportAnomaly_ConcurrentPriorityQueue(t *testing.T) {
	svc, _ := newTestService(t, nil)
	cabinIDs := []string{"CABIN-01", "CABIN-03", "CABIN-04"}
	var wg sync.WaitGroup
	for _, id := range cabinIDs {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := svc.ReportAnomaly(id, "concurrent anomaly"); err != nil {
				t.Errorf("report anomaly %s: %v", id, err)
			}
		}(id)
	}
	wg.Wait()

	pending := svc.PendingWorkOrdersByPriority()
	if len(pending) != 3 {
		t.Fatalf("expected 3 pending, got %d", len(pending))
	}
	// CABIN-03 is in the wind station (110 kV) -> highest priority.
	if pending[0].CabinID != "CABIN-03" {
		t.Errorf("expected CABIN-03 first (110kV), got %s", pending[0].CabinID)
	}
}

func TestInspection_DeferOnRepairOverlap(t *testing.T) {
	clk := newFakeClock()
	svc, _ := newTestService(t, clk)

	// Report anomaly for CABIN-01 and dispatch (repair active).
	wo, err := svc.ReportAnomaly("CABIN-01", "temperature high")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.DispatchWorkOrder(wo.ID); err != nil {
		t.Fatal(err)
	}

	// Schedule inspection for CABIN-01 at the same time -> should be deferred.
	insp, err := svc.ScheduleInspection("CABIN-01", clk.now())
	if err != nil {
		t.Fatal(err)
	}
	if insp.DeferredCount != 1 {
		t.Fatalf("expected deferred count 1, got %d", insp.DeferredCount)
	}
	if !insp.ScheduledAt.After(clk.now()) {
		t.Fatal("inspection should be deferred to a later time")
	}

	// Schedule inspection for CABIN-03 (no active repair) -> not deferred.
	insp2, err := svc.ScheduleInspection("CABIN-03", clk.now())
	if err != nil {
		t.Fatal(err)
	}
	if insp2.DeferredCount != 0 {
		t.Fatalf("expected deferred count 0 for cabin without repair, got %d", insp2.DeferredCount)
	}
}

func TestWorkOrder_IdempotentDispatchAndClose(t *testing.T) {
	svc, _ := newTestService(t, nil)
	wo, err := svc.ReportAnomaly("CABIN-01", "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.DispatchWorkOrder(wo.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.DispatchWorkOrder(wo.ID); err != nil {
		t.Fatalf("second dispatch should be no-op: %v", err)
	}
	if err := svc.CloseWorkOrder(wo.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.CloseWorkOrder(wo.ID); err != nil {
		t.Fatalf("second close should be no-op: %v", err)
	}
}

func TestCompleteInspection_AbnormalCreatesWorkOrder(t *testing.T) {
	clk := newFakeClock()
	svc, _ := newTestService(t, clk)

	insp, err := svc.ScheduleInspection("CABIN-01", clk.now())
	if err != nil {
		t.Fatal(err)
	}
	findings := []domain.Finding{
		{CabinID: "CABIN-01", Temperature: 45.0, VoltageDiff: 10.0, Abnormal: true, Note: "temp over 40C"},
	}
	if err := svc.CompleteInspection(insp.ID, findings); err != nil {
		t.Fatal(err)
	}

	wos := svc.State().WorkOrders
	if len(wos) != 1 {
		t.Fatalf("expected 1 work order, got %d", len(wos))
	}
	if wos[0].Type != domain.WorkOrderTypeAnomaly {
		t.Fatalf("expected anomaly work order, got %s", wos[0].Type)
	}
}

func TestBackgroundTick_FlagsOverdueWorkOrders(t *testing.T) {
	clk := newFakeClock()
	svc, _ := newTestService(t, clk)

	wo, err := svc.ReportAnomaly("CABIN-01", "overdue test")
	if err != nil {
		t.Fatal(err)
	}
	// Advance past the 4h dispatch deadline.
	clk.advance(5 * time.Hour)
	svc.BackgroundTick()

	hasAlarm := false
	for _, a := range svc.State().Alarms {
		if a.RefID == "dispatch-overdue-"+wo.ID {
			hasAlarm = true
		}
	}
	if !hasAlarm {
		t.Fatal("expected overdue dispatch alarm")
	}
	// Tick again -> no duplicate alarm.
	clk.advance(time.Minute)
	svc.BackgroundTick()
	count := 0
	for _, a := range svc.State().Alarms {
		if a.RefID == "dispatch-overdue-"+wo.ID {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected 1 deduplicated alarm, got %d", count)
	}
}

func TestBackgroundTick_SchedulesInspections(t *testing.T) {
	clk := newFakeClock()
	svc, _ := newTestService(t, clk)
	// First tick schedules inspections for all cabins.
	svc.BackgroundTick()
	insps := svc.State().Inspections
	if len(insps) < 4 {
		t.Fatalf("expected at least 4 inspections, got %d", len(insps))
	}
	// Second tick at the same time should not add more (pending exists).
	svc.BackgroundTick()
	if len(svc.State().Inspections) != len(insps) {
		t.Fatal("second tick should not add inspections while pending exist")
	}
}

func TestService_PersistenceAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.DataFile = filepath.Join(dir, "state.json")
	clk := newFakeClock()
	svc1, err := NewWithClock(cfg, clk.now)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc1.TripLine(); err != nil {
		t.Fatal(err)
	}
	if err := svc1.BlackStart(); err != nil {
		t.Fatal(err)
	}

	// Recreate the service from the same data file.
	svc2, err := NewWithClock(cfg, clk.now)
	if err != nil {
		t.Fatal(err)
	}
	if svc2.State().Grid.State != domain.StateBlackStarting {
		t.Fatalf("expected black_starting after restart, got %s", svc2.State().Grid.State)
	}
	if svc2.State().Grid.ActiveCabinID != svc1.State().Grid.ActiveCabinID {
		t.Fatal("active cabin should persist across restart")
	}
}

func TestUpdateCabinTelemetry_UpdatesStatus(t *testing.T) {
	svc, _ := newTestService(t, nil)
	if err := svc.UpdateCabinTelemetry("CABIN-01", 50.0, 45.0, 10.0); err != nil {
		t.Fatal(err)
	}
	cabins := svc.State().Cabins
	var cabin domain.BatteryCabin
	for _, c := range cabins {
		if c.ID == "CABIN-01" {
			cabin = c
		}
	}
	if cabin.Status != domain.CabinStatusAbnormal {
		t.Fatalf("expected abnormal, got %s", cabin.Status)
	}
	if cabin.SOC != 50.0 || cabin.Temperature != 45.0 {
		t.Fatal("telemetry not updated")
	}
}

func TestReportAnomaly_UnknownCabin(t *testing.T) {
	svc, _ := newTestService(t, nil)
	_, err := svc.ReportAnomaly("NOPE", "test")
	if err == nil {
		t.Fatal("expected error for unknown cabin")
	}
}
