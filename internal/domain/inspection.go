package domain

import (
	"fmt"
	"time"
)

// InspectionStatus is the lifecycle state of a cabin inspection.
type InspectionStatus string

const (
	InspectionStatusPending    InspectionStatus = "pending"
	InspectionStatusInProgress InspectionStatus = "in_progress"
	InspectionStatusCompleted  InspectionStatus = "completed"
	InspectionStatusDeferred   InspectionStatus = "deferred"
)

// Finding records the telemetry captured for a cabin during an inspection.
type Finding struct {
	CabinID     string  `json:"cabin_id"`
	Temperature float64 `json:"temperature_celsius"`
	VoltageDiff float64 `json:"voltage_diff_volts"`
	Abnormal    bool    `json:"abnormal"`
	Note        string  `json:"note"`
}

// Inspection models a routine battery-cabin inspection. When a repair crew is
// busy during the inspection window the inspection is automatically deferred
// ("抢修与例行巡检时间重叠时巡检自动顺延").
type Inspection struct {
	ID            string           `json:"id"`
	CabinID       string           `json:"cabin_id"`
	ScheduledAt   time.Time        `json:"scheduled_at"`
	Duration      time.Duration    `json:"duration"`
	StartedAt     *time.Time       `json:"started_at,omitempty"`
	CompletedAt   *time.Time       `json:"completed_at,omitempty"`
	Status        InspectionStatus `json:"status"`
	Findings      []Finding        `json:"findings"`
	DeferredCount int              `json:"deferred_count"`
}

// NewInspection constructs a pending inspection.
func NewInspection(id, cabinID string, at time.Time, duration time.Duration) Inspection {
	return Inspection{
		ID:          id,
		CabinID:     cabinID,
		ScheduledAt: at,
		Duration:    duration,
		Status:      InspectionStatusPending,
	}
}

// Window returns the [start, end) interval the inspection occupies.
func (i *Inspection) Window() (time.Time, time.Time) {
	return i.ScheduledAt, i.ScheduledAt.Add(i.Duration)
}

// OverlapsRepair reports whether the inspection window intersects the given
// repair interval.
func (i *Inspection) OverlapsRepair(repairStart, repairEnd time.Time) bool {
	start, end := i.Window()
	return start.Before(repairEnd) && repairStart.Before(end)
}

// Defer reschedules a pending inspection to a later time and records that it
// was deferred because of a repair conflict.
func (i *Inspection) Defer(newTime time.Time) error {
	if i.Status != InspectionStatusPending {
		return fmt.Errorf("inspection %s is %s, cannot defer", i.ID, i.Status)
	}
	i.ScheduledAt = newTime
	i.DeferredCount++
	return nil
}

// Start transitions a pending inspection to in-progress.
func (i *Inspection) Start(now time.Time) error {
	if i.Status != InspectionStatusPending {
		return fmt.Errorf("inspection %s is %s, cannot start", i.ID, i.Status)
	}
	i.Status = InspectionStatusInProgress
	i.StartedAt = &now
	return nil
}

// Complete records findings and marks the inspection done.
func (i *Inspection) Complete(now time.Time, findings []Finding) error {
	if i.Status != InspectionStatusInProgress && i.Status != InspectionStatusPending {
		return fmt.Errorf("inspection %s is %s, cannot complete", i.ID, i.Status)
	}
	i.Status = InspectionStatusCompleted
	i.CompletedAt = &now
	i.Findings = findings
	return nil
}

// HasAbnormalFinding reports whether any captured finding is abnormal, which
// drives the ten-minute anomaly-report escalation rule.
func (i *Inspection) HasAbnormalFinding() bool {
	for _, f := range i.Findings {
		if f.Abnormal {
			return true
		}
	}
	return false
}
