package domain

// CabinStatus describes the operational health of a battery cabin.
type CabinStatus string

const (
	CabinStatusNormal   CabinStatus = "normal"
	CabinStatusAbnormal CabinStatus = "abnormal"
	CabinStatusOffline  CabinStatus = "offline"
)

// BatteryBranch identifies which converter branch of a cabin is active.
type BatteryBranch string

const (
	BranchMain   BatteryBranch = "main"
	BranchBackup BatteryBranch = "backup"
)

// BatteryCabin models a storage battery cabin. A cabin carries state needed
// by the black-start and inspection processes: charge level, thermal and
// cell-balance telemetry, plus branch fault flags used to exercise the
// failure-recovery path (main branch fails -> switch to backup branch).
type BatteryCabin struct {
	ID                 string        `json:"id"`
	StationID          string        `json:"station_id"`
	Name               string        `json:"name"`
	SOC                float64       `json:"soc_percent"`
	Temperature        float64       `json:"temperature_celsius"`
	VoltageDiff        float64       `json:"voltage_diff_volts"`
	Branch             BatteryBranch `json:"branch"`
	Active             bool          `json:"active"`
	Status             CabinStatus   `json:"status"`
	MainBranchFaulty   bool          `json:"main_branch_faulty"`
	BackupBranchFaulty bool          `json:"backup_branch_faulty"`
	SyncFaulty         bool          `json:"sync_faulty"`
}

// CanBlackStart reports whether the cabin may lead a black start, which
// requires it to be online and above the configured state-of-charge floor.
func (b *BatteryCabin) CanBlackStart(thresholdPercent float64) bool {
	if b == nil {
		return false
	}
	if b.Status == CabinStatusOffline {
		return false
	}
	return b.SOC >= thresholdPercent
}

// IsAbnormal reports inspection-level thermal or cell-balance violations:
// temperature above the ceiling or inter-cell voltage difference over limit.
func (b *BatteryCabin) IsAbnormal(maxTemperatureCelsius, maxVoltageDiffVolts float64) bool {
	if b == nil {
		return false
	}
	return b.Temperature > maxTemperatureCelsius || b.VoltageDiff > maxVoltageDiffVolts
}

// SwitchBranch toggles the active converter branch. It is used during black
// start failure recovery to move from a faulty main branch to the backup.
func (b *BatteryCabin) SwitchBranch() {
	if b.Branch == BranchMain {
		b.Branch = BranchBackup
	} else {
		b.Branch = BranchMain
	}
}

// Activate marks the cabin as the leading grid-forming unit and records which
// branch is now energising the island.
func (b *BatteryCabin) Activate(branch BatteryBranch) {
	b.Active = true
	b.Branch = branch
}
