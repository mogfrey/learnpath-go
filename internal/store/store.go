// Package store persists the single-learner app state as a JSON file.
// Writes go to a temp file that is renamed into place, so a crash never
// leaves a half-written file.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"learnpath/internal/learning"
)

// AI modes selectable in the UI. None of them calls a real model.
const (
	AIOff         = "off"
	AIFixture     = "fixture"
	AIOutage      = "outage"
	AITimeout     = "timeout"
	DefaultAIMode = AIFixture
)

// State is everything the app persists.
type State struct {
	Profile learning.Profile `json:"profile"`
	AIMode  string           `json:"ai_mode"`
	// LastReplan explains the most recent change to the path, if any.
	LastReplan *learning.Replan `json:"last_replan,omitempty"`
}

// Store is a file-backed State guarded by a mutex.
type Store struct {
	path string
	mu   sync.Mutex
}

// New returns a store that reads and writes path.
func New(path string) *Store { return &Store{path: path} }

// Load returns the saved state, or the synthetic sample state if no file
// exists yet.
func (s *Store) Load() (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()
}

// Update loads the state, applies fn and saves the result. If fn returns an
// error nothing is saved.
func (s *Store) Update(fn func(*State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load()
	if err != nil {
		return err
	}
	if err := fn(&st); err != nil {
		return err
	}
	return s.save(st)
}

// Sample is the state used on first run and by the demo reset.
func Sample() State {
	return State{Profile: learning.SampleProfile(), AIMode: DefaultAIMode}
}

func (s *Store) load() (State, error) {
	b, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return Sample(), nil
	}
	if err != nil {
		return State{}, fmt.Errorf("read state: %w", err)
	}
	var st State
	if err := json.Unmarshal(b, &st); err != nil {
		return State{}, fmt.Errorf("decode state %s: %w", s.path, err)
	}
	if st.AIMode == "" {
		st.AIMode = DefaultAIMode
	}
	return st, nil
}

func (s *Store) save(st State) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("encode state: %w", err)
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".state-*.json")
	if err != nil {
		return fmt.Errorf("save state: %w", err)
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return fmt.Errorf("save state: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("save state: %w", err)
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		return fmt.Errorf("save state: %w", err)
	}
	return nil
}
