package domain

import (
	"sort"
	"testing"
	"time"
)

func TestBatteryCabin_CanBlackStart(t *testing.T) {
	cases := []struct {
		name      string
		cabin     BatteryCabin
		threshold float64
		want      bool
	}{
		{"healthy above threshold", BatteryCabin{SOC: 85, Status: CabinStatusNormal}, 20, true},
		{"below threshold", BatteryCabin{SOC: 15, Status: CabinStatusNormal}, 20, false},
		{"at threshold", BatteryCabin{SOC: 20, Status: CabinStatusNormal}, 20, true},
		{"offline", BatteryCabin{SOC: 90, Status: CabinStatusOffline}, 20, false},
		{"zero value", BatteryCabin{}, 20, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cabin := tc.cabin
			if got := cabin.CanBlackStart(tc.threshold); got != tc.want {
				t.Errorf("CanBlackStart = %v, want %v", got, tc.want)
			}
		})
	}
	var nilCabin *BatteryCabin
	if nilCabin.CanBlackStart(20) {
		t.Error("nil cabin should not black start")
	}
}

func TestBatteryCabin_IsAbnormal(t *testing.T) {
	cases := []struct {
		name  string
		temp  float64
		vdiff float64
		want  bool
	}{
		{"normal", 35, 10, false},
		{"temp over limit", 41, 10, true},
		{"vdiff over limit", 35, 51, true},
		{"temp at limit", 40, 10, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cabin := BatteryCabin{Temperature: tc.temp, VoltageDiff: tc.vdiff}
			if got := cabin.IsAbnormal(40, 50); got != tc.want {
				t.Errorf("IsAbnormal = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBatteryCabin_SwitchBranch(t *testing.T) {
	cabin := BatteryCabin{Branch: BranchMain}
	cabin.SwitchBranch()
	if cabin.Branch != BranchBackup {
		t.Fatalf("expected backup, got %s", cabin.Branch)
	}
	cabin.SwitchBranch()
	if cabin.Branch != BranchMain {
		t.Fatalf("expected main, got %s", cabin.Branch)
	}
}

func TestWorkOrder_Lifecycle(t *testing.T) {
	now := time.Date(2026, 8, 17, 10, 0, 0, 0, time.UTC)
	st := Station{ID: "S1", Voltage: 35, ImpactRank: 5}
	wo := NewWorkOrder("WO-1", "C1", st, WorkOrderTypeAnomaly, "temp high", now, 4*time.Hour, 24*time.Hour)

	if wo.Status != WorkOrderStatusOpen {
		t.Fatalf("expected open, got %s", wo.Status)
	}
	if wo.Priority != 355 {
		t.Fatalf("expected priority 355, got %d", wo.Priority)
	}
	if wo.IsDispatchOverdue(now) {
		t.Fatal("should not be overdue at creation")
	}
	if !wo.IsDispatchOverdue(now.Add(5 * time.Hour)) {
		t.Fatal("should be dispatch overdue after 5h")
	}

	if err := wo.Dispatch(now.Add(30 * time.Minute)); err != nil {
		t.Fatal(err)
	}
	if wo.Status != WorkOrderStatusDispatched {
		t.Fatalf("expected dispatched, got %s", wo.Status)
	}
	if wo.IsDispatchOverdue(now.Add(30 * time.Minute)) {
		t.Fatal("should not be dispatch overdue after dispatch")
	}
	if !wo.IsCloseOverdue(now.Add(25 * time.Hour)) {
		t.Fatal("should be close overdue after 25h")
	}

	if err := wo.Close(now.Add(2 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	if wo.Status != WorkOrderStatusClosed {
		t.Fatalf("expected closed, got %s", wo.Status)
	}
	if wo.IsActive() {
		t.Fatal("closed work order should not be active")
	}
}

func TestWorkOrder_InvalidTransitions(t *testing.T) {
	now := time.Now()
	st := Station{ID: "S1", Voltage: 35, ImpactRank: 1}
	wo := NewWorkOrder("WO-1", "C1", st, WorkOrderTypeAnomaly, "", now, 4*time.Hour, 24*time.Hour)

	if err := wo.Close(now); err == nil {
		t.Fatal("close before dispatch should fail")
	}
	if err := wo.Dispatch(now); err != nil {
		t.Fatal(err)
	}
	if err := wo.Dispatch(now); err == nil {
		t.Fatal("dispatch twice should fail")
	}
}

func TestWorkOrder_PrioritySorting(t *testing.T) {
	now := time.Now()
	stLow := Station{ID: "S1", Voltage: 35, ImpactRank: 3}
	stHigh := Station{ID: "S2", Voltage: 110, ImpactRank: 8}
	stMid := Station{ID: "S3", Voltage: 35, ImpactRank: 5}
	orders := ByPriorityDesc{
		NewWorkOrder("WO-1", "C1", stLow, WorkOrderTypeAnomaly, "", now, 4*time.Hour, 24*time.Hour),
		NewWorkOrder("WO-2", "C2", stHigh, WorkOrderTypeAnomaly, "", now.Add(time.Minute), 4*time.Hour, 24*time.Hour),
		NewWorkOrder("WO-3", "C3", stMid, WorkOrderTypeAnomaly, "", now.Add(2*time.Minute), 4*time.Hour, 24*time.Hour),
	}
	sort.Sort(orders)
	if orders[0].ID != "WO-2" {
		t.Errorf("expected WO-2 first (110kV), got %s", orders[0].ID)
	}
	if orders[1].ID != "WO-3" {
		t.Errorf("expected WO-3 second (rank 5), got %s", orders[1].ID)
	}
}

func TestInspection_DeferAndComplete(t *testing.T) {
	now := time.Date(2026, 8, 17, 10, 0, 0, 0, time.UTC)
	insp := NewInspection("INS-1", "CABIN-01", now, 15*time.Minute)

	start, end := insp.Window()
	if !start.Equal(now) || !end.Equal(now.Add(15*time.Minute)) {
		t.Fatal("window mismatch")
	}
	if insp.OverlapsRepair(now.Add(-20*time.Minute), now.Add(-5*time.Minute)) {
		t.Fatal("should not overlap a repair before the inspection")
	}
	if !insp.OverlapsRepair(now.Add(5*time.Minute), now.Add(30*time.Minute)) {
		t.Fatal("should overlap a repair intersecting window")
	}

	if err := insp.Defer(now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if insp.DeferredCount != 1 {
		t.Fatalf("expected deferred count 1, got %d", insp.DeferredCount)
	}
	if err := insp.Start(now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	findings := []Finding{
		{CabinID: "CABIN-01", Temperature: 45, VoltageDiff: 10, Abnormal: true, Note: "temp over 40C"},
		{CabinID: "CABIN-01", Temperature: 38, VoltageDiff: 8, Abnormal: false},
	}
	if err := insp.Complete(now.Add(time.Hour).Add(15*time.Minute), findings); err != nil {
		t.Fatal(err)
	}
	if insp.Status != InspectionStatusCompleted {
		t.Fatalf("expected completed, got %s", insp.Status)
	}
	if !insp.HasAbnormalFinding() {
		t.Fatal("expected abnormal finding")
	}
	if err := insp.Defer(now.Add(2 * time.Hour)); err == nil {
		t.Fatal("defer after completion should fail")
	}
}
