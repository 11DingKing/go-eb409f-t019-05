package domain

// StationType identifies the kind of generating/storage asset a station hosts.
type StationType string

const (
	// StationTypeGridFormingStorage is a grid-forming energy storage station
	// capable of energising an islanded network during black start.
	StationTypeGridFormingStorage StationType = "grid_forming_storage"
	StationTypeWind               StationType = "wind"
	StationTypePV                 StationType = "pv"
)

// Station models a physical field station managed by the dispatch centre.
// Voltage (kV) and ImpactRank together drive anomaly triage priority: higher
// voltage stations with larger outage influence are serviced first.
type Station struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Type       StationType `json:"type"`
	Voltage    int         `json:"voltage_kv"`
	ImpactRank int         `json:"impact_rank"`
}

// IsGridForming reports whether the station can lead a black start sequence.
func (s Station) IsGridForming() bool {
	return s.Type == StationTypeGridFormingStorage
}
