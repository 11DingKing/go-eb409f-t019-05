package domain

import "time"

// AlarmSeverity classifies how urgent a raised alarm is.
type AlarmSeverity string

const (
	AlarmSeverityWarning  AlarmSeverity = "warning"
	AlarmSeverityCritical AlarmSeverity = "critical"
)

// AlarmSource identifies the subsystem that raised an alarm.
type AlarmSource string

const (
	AlarmSourceBlackStart AlarmSource = "black_start"
	AlarmSourceSync       AlarmSource = "sync"
	AlarmSourceWorkOrder  AlarmSource = "work_order"
)

// Alarm is a persistent operational alert raised when an automated recovery
// path is taken or a service-level deadline is breached. Alarms feed back into
// the dispatch dashboard so operators can acknowledge and investigate.
// RefID links the alarm to the originating entity (work order ID, cabin ID,
// etc.) and is used to deduplicate alarms raised on successive worker ticks.
type Alarm struct {
	ID           string        `json:"id"`
	RefID        string        `json:"ref_id,omitempty"`
	Source       AlarmSource   `json:"source"`
	Severity     AlarmSeverity `json:"severity"`
	Message      string        `json:"message"`
	RaisedAt     time.Time     `json:"raised_at"`
	Acknowledged bool          `json:"acknowledged"`
}

// NewAlarm constructs an unacknowledged alarm anchored at the given time.
func NewAlarm(id, refID string, source AlarmSource, severity AlarmSeverity, message string, at time.Time) Alarm {
	return Alarm{
		ID:       id,
		RefID:    refID,
		Source:   source,
		Severity: severity,
		Message:  message,
		RaisedAt: at,
	}
}

// Acknowledge marks the alarm as seen by an operator.
func (a *Alarm) Acknowledge() {
	a.Acknowledged = true
}
