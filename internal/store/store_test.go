package store

import (
	"path/filepath"
	"sync"
	"testing"

	"microgrid-dispatch/internal/domain"
)

func TestStore_PersistAndReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	st, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	state := State{
		Stations:   []domain.Station{{ID: "S1", Name: "Test", Voltage: 35}},
		Cabins:     []domain.BatteryCabin{{ID: "C1", SOC: 80}},
		Grid:       domain.GridSnapshot{State: domain.StateOffGridRunning, LoadsShed: true},
		WorkOrders: []domain.WorkOrder{{ID: "WO-1"}},
		Alarms:     []domain.Alarm{{ID: "ALM-1", Message: "test"}},
	}
	if err := st.Commit(state); err != nil {
		t.Fatal(err)
	}

	loaded, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Stations) != 1 || loaded.Stations[0].ID != "S1" {
		t.Fatalf("stations mismatch: %+v", loaded.Stations)
	}
	if loaded.Grid.State != domain.StateOffGridRunning || !loaded.Grid.LoadsShed {
		t.Fatalf("grid mismatch: %+v", loaded.Grid)
	}
	if len(loaded.WorkOrders) != 1 || loaded.WorkOrders[0].ID != "WO-1" {
		t.Fatalf("work orders mismatch: %+v", loaded.WorkOrders)
	}
	if len(loaded.Alarms) != 1 || loaded.Alarms[0].Message != "test" {
		t.Fatalf("alarms mismatch: %+v", loaded.Alarms)
	}
}

func TestStore_MissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nonexistent.json")
	st, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := st.Load()
	if err != nil {
		t.Fatalf("missing file should not error: %v", err)
	}
	if !loaded.IsEmpty() {
		t.Fatal("expected empty state for missing file")
	}
}

func TestStore_EmptyPathIsInMemory(t *testing.T) {
	st, err := New("")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Commit(State{Stations: []domain.Station{{ID: "S1"}}}); err != nil {
		t.Fatal(err)
	}
	loaded, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Stations) != 0 {
		t.Fatal("empty path store should not persist")
	}
}

func TestStore_ConcurrentCommits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	st, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			if err := st.Commit(State{
				Stations: []domain.Station{{ID: "S1", Voltage: n}},
			}); err != nil {
				t.Errorf("commit %d: %v", n, err)
			}
		}(i)
	}
	wg.Wait()
	loaded, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Stations) != 1 {
		t.Fatalf("expected 1 station after concurrent commits, got %d", len(loaded.Stations))
	}
}

func TestStore_CreatesParentDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "deep", "state.json")
	st, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Commit(State{Stations: []domain.Station{{ID: "S1"}}}); err != nil {
		t.Fatalf("commit with nested path should succeed: %v", err)
	}
	loaded, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Stations) != 1 {
		t.Fatal("expected 1 station")
	}
}
