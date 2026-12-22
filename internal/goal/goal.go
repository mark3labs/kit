// Package goal implements the /goal feature: a per-session objective the
// agent keeps working toward until a reviewer judges it met, blocked, or
// stalled.
//
// The package holds the pure pieces — state, persistence, prompt templates,
// and verdict parsing. The continuation loop itself lives in the app layer
// (internal/app), which owns the session tree, the job queue, and the LLM.
package goal

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync"
	"time"
)

// Limits and timings shared by the goal loop. They mirror the values the
// feature is tuned around; changing one changes behavior for every session.
const (
	// MaxObjective bounds the objective text a user may set.
	MaxObjective = 4_000
	// MaxRounds is the backstop for loops that stall detection misses.
	MaxRounds = 50
	// MaxStalls is how many rounds in a row without progress pause a goal.
	MaxStalls = 3
	// WaitLimit is how long an active goal may sit idle, waiting on
	// background work that never reports, before it pauses.
	WaitLimit = 30 * time.Minute
)

// Status is the goal lifecycle state.
type Status string

const (
	StatusActive   Status = "active"
	StatusPaused   Status = "paused"
	StatusComplete Status = "complete"
)

// Source kinds for goal-injected session entries. The value is stored on the
// session entry so the transcript and the goal loop can tell goal messages
// apart from user-typed input after a restart.
const (
	// SourceKickoff marks the message that started a goal round. It shows
	// in the transcript as one notice row.
	SourceKickoff = "goal-kickoff"
	// SourceContinue marks a continuation or resume prompt. It stays in the
	// model context but is hidden from the transcript.
	SourceContinue = "goal-continue"
	// SourceReminder marks the durable objective reminder. It stays in the
	// model context but is hidden from the transcript.
	SourceReminder = "goal-reminder"
)

// State is one session's goal. It is persisted as JSON in a sidecar file
// next to the session's JSONL, and is its own: children and forks start
// without one.
type State struct {
	ID        string `json:"id"`
	Objective string `json:"objective"`
	Status    Status `json:"status"`
	// Reason is why the goal last changed: the reviewer's reason, or what
	// paused it.
	Reason string `json:"reason,omitempty"`
	// Rounds counts continuations sent since the goal was set or last
	// resumed.
	Rounds int `json:"rounds"`
	// MaxRounds backs off loops that stall detection misses.
	MaxRounds int `json:"max_rounds"`
	// Stalls counts rounds in a row without progress: no tool calls, or the
	// same reason as the round before.
	Stalls int `json:"stalls,omitempty"`
	// Boot identifies the process that armed the goal. A goal armed by an
	// earlier process comes back paused instead of resuming on its own.
	Boot string `json:"boot"`
	// UpdatedAt is a monotonically increasing revision: pause and resume in
	// the same instant still produce different values.
	UpdatedAt time.Time `json:"updated_at"`
}

// Clone returns a deep copy so callers can hand state out without sharing
// the live value.
func (s *State) Clone() *State {
	if s == nil {
		return nil
	}
	c := *s
	return &c
}

// SameRevision reports whether current is the same revision of expected:
// same goal, same status, same update time. The loop uses it to detect that
// a pause, resume, or clear landed while it was working.
func SameRevision(current, expected *State) bool {
	if current == nil || expected == nil {
		return current == nil && expected == nil
	}
	return current.ID == expected.ID &&
		current.Status == expected.Status &&
		current.UpdatedAt.Equal(expected.UpdatedAt)
}

// BumpUpdatedAt returns now, but never older than prev+1ns, so the stored
// revision keeps increasing even when changes happen in the same millisecond.
func BumpUpdatedAt(prev time.Time, now time.Time) time.Time {
	if now.Before(prev.Add(time.Nanosecond)) {
		return prev.Add(time.Nanosecond)
	}
	return now
}

// SameReason reports whether two reviewer reasons say the same thing, so a
// loop repeating itself is caught as a stall. Comparison normalizes case and
// whitespace.
func SameReason(previous, next string) bool {
	normalize := func(text string) string {
		return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(text))), " ")
	}
	return previous != "" && normalize(previous) == normalize(next)
}

var (
	bootOnce sync.Once
	bootID   string
)

// NewID returns a new goal identifier: 16 random bytes, hex-encoded.
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand does not fail on supported platforms; fall back to a
		// clock-derived value rather than panicking.
		return "goal-" + time.Now().UTC().Format("20060102150405.000000000")
	}
	return hex.EncodeToString(b[:])
}

// Boot returns the identifier of this process. It is created on first use so
// packages may call it during initialization.
func Boot() string {
	bootOnce.Do(func() {
		var b [16]byte
		if _, err := rand.Read(b[:]); err != nil {
			// crypto/rand does not fail on supported platforms; fall back to
			// the nanosecond clock rather than panicking.
			bootID = hex.EncodeToString([]byte(time.Now().UTC().Format(time.RFC3339Nano)))
			return
		}
		bootID = hex.EncodeToString(b[:])
	})
	return bootID
}
