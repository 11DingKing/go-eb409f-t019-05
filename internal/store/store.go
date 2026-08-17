package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"microgrid-dispatch/internal/domain"
)

// State is the complete persisted image of the dispatch system. Every mutation
// produces a fresh State that is atomically written to disk so that a crash
// leaves either the previous or the new snapshot, never a torn write.
type State struct {
	Stations    []domain.Station      `json:"stations"`
	Cabins      []domain.BatteryCabin `json:"cabins"`
	Grid        domain.GridSnapshot   `json:"grid"`
	Inspections []domain.Inspection   `json:"inspections"`
	WorkOrders  []domain.WorkOrder    `json:"work_orders"`
	Alarms      []domain.Alarm        `json:"alarms"`
}

// IsEmpty reports whether the state has never been seeded.
func (s State) IsEmpty() bool {
	return len(s.Stations) == 0 && len(s.Cabins) == 0
}

// Store is a file-backed persistence layer. It serialises all mutations with a
// mutex and writes atomically via a temp-file rename so concurrent readers
// (health checks, monitoring) never observe a partial JSON document.
type Store struct {
	mu   sync.RWMutex
	path string
}

// New opens or creates the store at path. If the file does not exist the store
// starts empty; the caller is expected to seed domain data on first boot.
func New(path string) (*Store, error) {
	if path == "" {
		return &Store{}, nil
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create data dir %s: %w", dir, err)
		}
	}
	return &Store{path: path}, nil
}

// Load reads and returns the persisted state. A missing file is not an error;
// the caller receives an empty State and seeds defaults.
func (s *Store) Load() (State, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.loadLocked()
}

func (s *Store) loadLocked() (State, error) {
	var st State
	if s.path == "" {
		return st, nil
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return st, nil
		}
		return st, err
	}
	if len(raw) == 0 {
		return st, nil
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return st, err
	}
	return st, nil
}

// Commit replaces the persisted state with st, writing atomically.
func (s *Store) Commit(st State) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.commitLocked(st)
}

func (s *Store) commitLocked(st State) error {
	if s.path == "" {
		return nil
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
