package goal

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
)

// Store persists one session's goal in a sidecar JSON file next to the
// session's JSONL, following the extension-state convention
// (<session>.goal.json beside <session>.jsonl). Sessions without a file
// (in-memory) keep the goal in memory only.
//
// Store is safe for concurrent use.
type Store struct {
	mu    sync.Mutex
	path  string // sidecar file path; empty for in-memory sessions
	state *State
}

// OpenStore loads the goal stored for the session file at sessionPath. An
// empty sessionPath (in-memory session) yields an in-memory store. A file
// that cannot be decoded is treated as no goal: the transcript must not fail
// to load because sidecar state is corrupt.
func OpenStore(sessionPath string) *Store {
	s := &Store{}
	if sessionPath == "" {
		return s
	}
	s.path = SidecarPath(sessionPath)
	if data, err := os.ReadFile(s.path); err == nil {
		var st State
		if json.Unmarshal(data, &st) == nil && st.ID != "" {
			s.state = &st
		}
	}
	return s
}

// SidecarPath returns the goal sidecar path for a session JSONL path. It
// returns "" for an empty path.
func SidecarPath(sessionPath string) string {
	if sessionPath == "" {
		return ""
	}
	if trimmed, ok := strings.CutSuffix(sessionPath, ".jsonl"); ok {
		return trimmed + ".goal.json"
	}
	return sessionPath + ".goal.json"
}

// Path returns the sidecar file path, or "" for in-memory sessions.
func (s *Store) Path() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.path
}

// Get returns a copy of the stored goal, or nil when the session has none.
func (s *Store) Get() *State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.Clone()
}

// Set persists state, or removes the stored goal when state is nil.
func (s *Store) Set(state *State) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = state.Clone()
	if s.path == "" {
		return nil
	}
	if state == nil {
		if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove goal state: %w", err)
		}
		return nil
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("encode goal state: %w", err)
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, os.FileMode(0o644)); err != nil {
		return fmt.Errorf("write goal state: %w", err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return fmt.Errorf("replace goal state: %w", err)
	}
	return nil
}
