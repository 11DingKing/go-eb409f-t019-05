package domain

import (
	"fmt"
	"time"
)

// WorkOrderType categorises repair work orders.
type WorkOrderType string

const (
	WorkOrderTypeAnomaly    WorkOrderType = "anomaly"
	WorkOrderTypeInspection WorkOrderType = "inspection"
)

// WorkOrderStatus is the lifecycle state of a repair work order.
type WorkOrderStatus string

const (
	WorkOrderStatusOpen       WorkOrderStatus = "open"
	WorkOrderStatusDispatched WorkOrderStatus = "dispatched"
	WorkOrderStatusClosed     WorkOrderStatus = "closed"
)

// WorkOrder models an equipment anomaly repair ticket. Every order carries two
// hard deadlines derived from the operating rules: dispatch within four hours
// and closure within twenty-four hours of creation.
type WorkOrder struct {
	ID               string          `json:"id"`
	CabinID          string          `json:"cabin_id"`
	StationID        string          `json:"station_id"`
	Type             WorkOrderType   `json:"type"`
	Priority         int             `json:"priority"`
	Status           WorkOrderStatus `json:"status"`
	Reason           string          `json:"reason"`
	CreatedAt        time.Time       `json:"created_at"`
	DispatchDeadline time.Time       `json:"dispatch_deadline"`
	CloseDeadline    time.Time       `json:"close_deadline"`
	DispatchedAt     *time.Time      `json:"dispatched_at,omitempty"`
	ClosedAt         *time.Time      `json:"closed_at,omitempty"`
}

// PriorityFor computes a triage priority from station voltage (kV) and outage
// impact rank. Higher voltage and larger impact sort earlier in the queue so
// that simultaneous anomalies across multiple cabins are resolved in order of
// grid influence.
func PriorityFor(station Station) int {
	return station.Voltage*10 + station.ImpactRank
}

// NewWorkOrder constructs a work order with deadlines anchored at the given
// creation time.
func NewWorkOrder(id, cabinID string, station Station, typ WorkOrderType, reason string, now time.Time, dispatchWindow, closeWindow time.Duration) WorkOrder {
	return WorkOrder{
		ID:               id,
		CabinID:          cabinID,
		StationID:        station.ID,
		Type:             typ,
		Priority:         PriorityFor(station),
		Status:           WorkOrderStatusOpen,
		Reason:           reason,
		CreatedAt:        now,
		DispatchDeadline: now.Add(dispatchWindow),
		CloseDeadline:    now.Add(closeWindow),
	}
}

// IsDispatchOverdue reports whether an open order has missed its four-hour
// dispatch window.
func (w *WorkOrder) IsDispatchOverdue(now time.Time) bool {
	return w.Status == WorkOrderStatusOpen && now.After(w.DispatchDeadline)
}

// IsCloseOverdue reports whether a dispatched order has missed its twenty-four
// hour closure window.
func (w *WorkOrder) IsCloseOverdue(now time.Time) bool {
	return w.Status == WorkOrderStatusDispatched && now.After(w.CloseDeadline)
}

// Dispatch transitions the order from open to dispatched.
func (w *WorkOrder) Dispatch(now time.Time) error {
	if w.Status != WorkOrderStatusOpen {
		return fmt.Errorf("work order %s is %s, cannot dispatch", w.ID, w.Status)
	}
	w.Status = WorkOrderStatusDispatched
	w.DispatchedAt = &now
	return nil
}

// Close transitions the order from dispatched to closed.
func (w *WorkOrder) Close(now time.Time) error {
	if w.Status != WorkOrderStatusDispatched {
		return fmt.Errorf("work order %s is %s, cannot close", w.ID, w.Status)
	}
	w.Status = WorkOrderStatusClosed
	w.ClosedAt = &now
	return nil
}

// IsOpen reports whether the order is still accepting dispatch.
func (w *WorkOrder) IsOpen() bool { return w.Status == WorkOrderStatusOpen }

// IsActive reports whether the order occupies a repair crew.
func (w *WorkOrder) IsActive() bool {
	return w.Status == WorkOrderStatusOpen || w.Status == WorkOrderStatusDispatched
}

// ByPriorityDesc sorts work orders by descending priority then by earliest
// creation (FIFO within the same priority), implementing the queue rule for
// concurrent anomalies.
type ByPriorityDesc []WorkOrder

func (s ByPriorityDesc) Len() int { return len(s) }
func (s ByPriorityDesc) Less(i, j int) bool {
	if s[i].Priority != s[j].Priority {
		return s[i].Priority > s[j].Priority
	}
	return s[i].CreatedAt.Before(s[j].CreatedAt)
}
func (s ByPriorityDesc) Swap(i, j int) { s[i], s[j] = s[j], s[i] }
