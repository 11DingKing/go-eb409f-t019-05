package config

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"time"
)

// Config holds runtime configuration for the microgrid dispatch service.
// Values are loaded from a JSON file and may be overridden by environment
// variables, which is useful for containerised deployments.
type Config struct {
	Port                    int           `json:"port"`
	DataFile                string        `json:"data_file"`
	StorageThresholdPercent float64       `json:"storage_threshold_percent"`
	MaxTemperatureCelsius   float64       `json:"max_temperature_celsius"`
	MaxVoltageDiffVolts     float64       `json:"max_voltage_diff_volts"`
	AnomalyReportWindow     time.Duration `json:"anomaly_report_window"`
	WorkOrderDispatchWindow time.Duration `json:"work_order_dispatch_window"`
	WorkOrderCloseWindow    time.Duration `json:"work_order_close_window"`
	InspectionInterval      time.Duration `json:"inspection_interval"`
	InspectionDuration      time.Duration `json:"inspection_duration"`
	BlackStartMaxRetries    int           `json:"black_start_max_retries"`
	WorkerTickInterval      time.Duration `json:"worker_tick_interval"`
}

// durationStr is an unmarshal-only helper that accepts both human-friendly
// duration strings ("10m", "4h") and raw nanosecond integers. It allows the
// JSON config file to use readable values while keeping time.Duration fields
// in the Config struct.
type durationStr time.Duration

func (d *durationStr) UnmarshalJSON(b []byte) error {
	if len(b) == 0 || string(b) == "null" {
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		parsed, err := time.ParseDuration(s)
		if err != nil {
			return fmt.Errorf("invalid duration %q: %w", s, err)
		}
		*d = durationStr(parsed)
		return nil
	}
	var n int64
	if err := json.Unmarshal(b, &n); err != nil {
		return fmt.Errorf("duration must be a string or number: %w", err)
	}
	*d = durationStr(n)
	return nil
}

// UnmarshalJSON implements custom decoding so that duration fields expressed
// as strings in the config file are parsed into time.Duration values.
func (c *Config) UnmarshalJSON(data []byte) error {
	type alias Config // prevents recursion
	type rawConfig struct {
		*alias
		AnomalyReportWindow     durationStr `json:"anomaly_report_window"`
		WorkOrderDispatchWindow durationStr `json:"work_order_dispatch_window"`
		WorkOrderCloseWindow    durationStr `json:"work_order_close_window"`
		InspectionInterval      durationStr `json:"inspection_interval"`
		InspectionDuration      durationStr `json:"inspection_duration"`
		WorkerTickInterval      durationStr `json:"worker_tick_interval"`
	}
	raw := rawConfig{alias: (*alias)(c)}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	c.AnomalyReportWindow = time.Duration(raw.AnomalyReportWindow)
	c.WorkOrderDispatchWindow = time.Duration(raw.WorkOrderDispatchWindow)
	c.WorkOrderCloseWindow = time.Duration(raw.WorkOrderCloseWindow)
	c.InspectionInterval = time.Duration(raw.InspectionInterval)
	c.InspectionDuration = time.Duration(raw.InspectionDuration)
	c.WorkerTickInterval = time.Duration(raw.WorkerTickInterval)
	return nil
}

// Default returns a production-ready configuration with sensible defaults
// matching the operational rules (20% SOC floor, 40C temperature ceiling,
// 10-minute anomaly report window, 4h dispatch / 24h closure deadlines).
func Default() Config {
	return Config{
		Port:                    47711,
		DataFile:                "var/microgrid-state.json",
		StorageThresholdPercent: 20.0,
		MaxTemperatureCelsius:   40.0,
		MaxVoltageDiffVolts:     50.0,
		AnomalyReportWindow:     10 * time.Minute,
		WorkOrderDispatchWindow: 4 * time.Hour,
		WorkOrderCloseWindow:    24 * time.Hour,
		InspectionInterval:      time.Hour,
		InspectionDuration:      15 * time.Minute,
		BlackStartMaxRetries:    3,
		WorkerTickInterval:      30 * time.Second,
	}
}

// Load reads configuration from the given JSON file path. If the file is
// missing the default configuration is returned, which keeps the binary
// self-contained in fresh containers.
func Load(path string) (Config, error) {
	cfg := Default()
	if path == "" {
		return applyEnv(cfg), nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return applyEnv(cfg), nil
		}
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return applyEnv(cfg), nil
}

func (c Config) validate() error {
	if c.Port <= 0 || c.Port > 65535 {
		return fmt.Errorf("invalid port %d", c.Port)
	}
	if c.StorageThresholdPercent < 0 || c.StorageThresholdPercent > 100 {
		return fmt.Errorf("invalid storage threshold %.2f", c.StorageThresholdPercent)
	}
	if c.BlackStartMaxRetries < 1 {
		return fmt.Errorf("black_start_max_retries must be >= 1")
	}
	return nil
}

// applyEnv overlays environment variables on top of file configuration so that
// operators can change single values without editing the shipped config file.
func applyEnv(cfg Config) Config {
	if v := os.Getenv("MG_PORT"); v != "" {
		if p, err := strconv.Atoi(v); err == nil && p > 0 && p <= 65535 {
			cfg.Port = p
		}
	}
	if v := os.Getenv("MG_DATA_FILE"); v != "" {
		cfg.DataFile = v
	}
	if v := os.Getenv("MG_STORAGE_THRESHOLD"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			cfg.StorageThresholdPercent = f
		}
	}
	if v := os.Getenv("MG_MAX_TEMPERATURE"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			cfg.MaxTemperatureCelsius = f
		}
	}
	if v := os.Getenv("MG_MAX_VOLTAGE_DIFF"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			cfg.MaxVoltageDiffVolts = f
		}
	}
	if v := os.Getenv("MG_ANOMALY_WINDOW"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			cfg.AnomalyReportWindow = d
		}
	}
	if v := os.Getenv("MG_DISPATCH_WINDOW"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			cfg.WorkOrderDispatchWindow = d
		}
	}
	if v := os.Getenv("MG_CLOSE_WINDOW"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			cfg.WorkOrderCloseWindow = d
		}
	}
	return cfg
}
