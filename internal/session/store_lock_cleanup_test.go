package session

import (
	"os"
	"testing"

	"github.com/mark3labs/kit/internal/message"
)

func TestListSessionsDoesNotDeleteActiveEmptySession(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cwd := t.TempDir()

	// Create a new persisted session (0 messages) and keep it open, just like
	// ACP `session/new` followed by `session/list`.
	tm, err := CreateTreeSession(cwd)
	if err != nil {
		t.Fatalf("CreateTreeSession: %v", err)
	}
	filePath := tm.GetFilePath()

	sessions, err := ListSessions(cwd)
	if err != nil {
		t.Fatalf("ListSessions while empty: %v", err)
	}
	if len(sessions) != 0 {
		t.Fatalf("expected 0 listed sessions while empty, got %d", len(sessions))
	}

	// The active session file must NOT have been deleted by ListSessions.
	if _, err := os.Stat(filePath); err != nil {
		t.Fatalf("active empty session file was deleted: %v", err)
	}

	// Subsequent writes must persist to the file on disk and appear in ListSessions.
	if _, err := tm.AppendMessage(message.Message{
		Role:  message.RoleUser,
		Parts: []message.ContentPart{message.TextContent{Text: "hello"}},
	}); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	if err := tm.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	sessions, err = ListSessions(cwd)
	if err != nil {
		t.Fatalf("ListSessions after message: %v", err)
	}
	if len(sessions) != 1 || sessions[0].ID != tm.GetSessionID() {
		t.Fatalf("expected persisted session %s, got %+v", tm.GetSessionID(), sessions)
	}
}

func TestListSessionsCleansUpClosedEmptySession(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cwd := t.TempDir()

	tm, err := CreateTreeSession(cwd)
	if err != nil {
		t.Fatalf("CreateTreeSession: %v", err)
	}
	filePath := tm.GetFilePath()
	if err := tm.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	sessions, err := ListSessions(cwd)
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(sessions) != 0 {
		t.Fatalf("expected 0 sessions, got %d", len(sessions))
	}
	if _, err := os.Stat(filePath); !os.IsNotExist(err) {
		t.Fatalf("expected closed empty session file to be removed, stat err = %v", err)
	}
}
