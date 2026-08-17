package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoad_DurationStrings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	raw := `{
  "port": 47711,
  "data_file": "var/state.json",
  "storage_threshold_percent": 20.0,
  "max_temperature_celsius": 40.0,
  "max_voltage_diff_volts": 50.0,
  "anomaly_report_window": "10m",
  "work_order_dispatch_window": "4h",
  "work_order_close_window": "24h",
  "inspection_interval": "1h",
  "inspection_duration": "15m",
  "black_start_max_retries": 3,
  "worker_tick_interval": "30s"
}`
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.AnomalyReportWindow != 10*time.Minute {
		t.Errorf("anomaly window = %v, want 10m", cfg.AnomalyReportWindow)
	}
	if cfg.WorkOrderDispatchWindow != 4*time.Hour {
		t.Errorf("dispatch window = %v, want 4h", cfg.WorkOrderDispatchWindow)
	}
	if cfg.WorkOrderCloseWindow != 24*time.Hour {
		t.Errorf("close window = %v, want 24h", cfg.WorkOrderCloseWindow)
	}
	if cfg.InspectionInterval != time.Hour {
		t.Errorf("inspection interval = %v, want 1h", cfg.InspectionInterval)
	}
	if cfg.WorkerTickInterval != 30*time.Second {
		t.Errorf("worker tick = %v, want 30s", cfg.WorkerTickInterval)
	}
	if cfg.Port != 47711 {
		t.Errorf("port = %d, want 47711", cfg.Port)
	}
}

func TestLoad_MissingFileReturnsDefault(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "nope.json"))
	if err != nil {
		t.Fatalf("missing file should not error: %v", err)
	}
	def := Default()
	if cfg.Port != def.Port || cfg.AnomalyReportWindow != def.AnomalyReportWindow {
		t.Fatal("expected default config for missing file")
	}
}

func TestLoad_InvalidPort(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	raw := `{"port": 0, "storage_threshold_percent": 20, "black_start_max_retries": 3}`
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path)
	if err == nil {
		t.Fatal("expected validation error for invalid port")
	}
}

func TestDefault_HasSensibleValues(t *testing.T) {
	cfg := Default()
	if cfg.StorageThresholdPercent != 20.0 {
		t.Errorf("threshold = %.0f, want 20", cfg.StorageThresholdPercent)
	}
	if cfg.MaxTemperatureCelsius != 40.0 {
		t.Errorf("max temp = %.0f, want 40", cfg.MaxTemperatureCelsius)
	}
	if cfg.BlackStartMaxRetries < 1 {
		t.Error("max retries should be >= 1")
	}
}

func TestLoad_EnvOverride(t *testing.T) {
	t.Setenv("MG_PORT", "8080")
	t.Setenv("MG_DATA_FILE", "/tmp/test-state.json")
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 8080 {
		t.Errorf("port = %d, want 8080", cfg.Port)
	}
	if cfg.DataFile != "/tmp/test-state.json" {
		t.Errorf("data file = %s", cfg.DataFile)
	}
}
