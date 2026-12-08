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
	"slices"
	"sync"
	"time"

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
	// Alternatives are generated exercises the learner chose to use instead
	// of the built-in one. Each applies to one goal, skill and level only.
	Alternatives []Alternative `json:"alternatives,omitempty"`
	// SampleKept records that the learner chose "Use the sample" on the
	// first-visit callout, so it is not shown again. A reset clears it.
	SampleKept bool `json:"sample_kept,omitempty"`
}

// Alternative is an accepted, generated exercise for one milestone. It is
// display text only: the step, its order and how it is completed are the
// same as with the built-in exercise. A custom goal can be replaced under
// the same ID, so the goal title is part of the key.
type Alternative struct {
	GoalID    string         `json:"goal_id"`
	GoalTitle string         `json:"goal_title"`
	SkillID   int            `json:"skill_id"`
	Level     learning.Level `json:"level"`
	Outcome   string         `json:"outcome"`
	Task      string         `json:"task"`
	PassCheck string         `json:"pass_check"`
	// Deliverable is what the exercise produces, when the draft named it.
	Deliverable string `json:"deliverable,omitempty"`
	// Source names the generator, such as "local Ollama (qwen3:4b)".
	Source string    `json:"source"`
	At     time.Time `json:"at"`
}

// Matches reports whether a applies to a goal's step at a level.
func (a Alternative) Matches(goal learning.Goal, skillID int, lvl learning.Level) bool {
	return a.GoalID == goal.ID && a.GoalTitle == goal.Title && a.SkillID == skillID && a.Level == lvl
}

// AlternativeFor returns the accepted alternative for a goal's step.
func (st State) AlternativeFor(goal learning.Goal, skillID int, lvl learning.Level) (Alternative, bool) {
	for _, a := range st.Alternatives {
		if a.Matches(goal, skillID, lvl) {
			return a, true
		}
	}
	return Alternative{}, false
}

// SetAlternative stores a, replacing any alternative for the same step.
func (st *State) SetAlternative(goal learning.Goal, a Alternative) {
	st.ClearAlternative(goal, a.SkillID, a.Level)
	a.GoalID, a.GoalTitle = goal.ID, goal.Title
	st.Alternatives = append(st.Alternatives, a)
}

// ClearAlternative removes the alternative for a goal's step, if any.
func (st *State) ClearAlternative(goal learning.Goal, skillID int, lvl learning.Level) {
	st.Alternatives = slices.DeleteFunc(st.Alternatives, func(a Alternative) bool { return a.Matches(goal, skillID, lvl) })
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
