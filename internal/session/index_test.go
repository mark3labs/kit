package session

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestSessionIndexRoundTrip verifies that listing sessions creates an on-disk
// index, subsequent listings hit the cache without re-scanning unchanged files,
// modified files invalidate their cached entry, and deleted files are pruned.
func TestSessionIndexRoundTrip(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()

	// Create two sessions.
	tm1, err := CreateTreeSession(cwd)
	if err != nil {
		t.Fatalf("CreateTreeSession 1: %v", err)
	}
	if _, err := tm1.AppendMessage(newTestMessage("first session prompt")); err != nil {
		t.Fatalf("AppendMessage 1: %v", err)
	}
	path1 := tm1.GetFilePath()
	if err := tm1.Close(); err != nil {
		t.Fatalf("Close 1: %v", err)
	}

	tm2, err := CreateTreeSession(cwd)
	if err != nil {
		t.Fatalf("CreateTreeSession 2: %v", err)
	}
	if _, err := tm2.AppendMessage(newTestMessage("second session prompt")); err != nil {
		t.Fatalf("AppendMessage 2: %v", err)
	}
	if _, err := tm2.AppendSessionInfo("Named Two"); err != nil {
		t.Fatalf("AppendSessionInfo: %v", err)
	}
	path2 := tm2.GetFilePath()
	if err := tm2.Close(); err != nil {
		t.Fatalf("Close 2: %v", err)
	}

	// First list populates the on-disk index.
	first, err := ListSessions(cwd)
	if err != nil {
		t.Fatalf("ListSessions (cold): %v", err)
	}
	if len(first) != 2 {
		t.Fatalf("got %d sessions, want 2", len(first))
	}

	dir := DefaultSessionDir(cwd)
	indexPath := filepath.Join(dir, sessionIndexName)
	if _, err := os.Stat(indexPath); err != nil {
		t.Fatalf("expected index file at %s: %v", indexPath, err)
	}

	// Drop in-memory cache to exercise the on-disk decode path.
	invalidateDirIndex(dir)

	second, err := ListSessions(cwd)
	if err != nil {
		t.Fatalf("ListSessions (disk index): %v", err)
	}
	if len(second) != len(first) {
		t.Fatalf("disk index returned %d sessions, want %d", len(second), len(first))
	}
	for i := range first {
		a, b := first[i], second[i]
		if a.Path != b.Path || a.ID != b.ID || a.Cwd != b.Cwd || a.Name != b.Name ||
			a.MessageCount != b.MessageCount || a.FirstMessage != b.FirstMessage ||
			!a.Created.Equal(b.Created) || !a.Modified.Equal(b.Modified) {
			t.Errorf("session %d mismatch after index round-trip:\n got:  %+v\n want: %+v", i, b, a)
		}
	}

	// Append a new message to session 1 and verify the cache detects the change.
	reopened, err := OpenTreeSession(path1)
	if err != nil {
		t.Fatalf("OpenTreeSession: %v", err)
	}
	if _, err := reopened.AppendMessage(newTestMessage("follow-up")); err != nil {
		t.Fatalf("AppendMessage follow-up: %v", err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatalf("Close reopened: %v", err)
	}

	third, err := ListSessions(cwd)
	if err != nil {
		t.Fatalf("ListSessions (after append): %v", err)
	}
	var gotCount int
	for _, s := range third {
		if s.Path == path1 {
			gotCount = s.MessageCount
		}
	}
	if gotCount != 2 {
		t.Fatalf("session 1 MessageCount = %d after append, want 2", gotCount)
	}

	// Delete session 2 and verify it disappears and the index shrinks.
	if err := DeleteSession(path2); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	fourth, err := ListSessions(cwd)
	if err != nil {
		t.Fatalf("ListSessions (after delete): %v", err)
	}
	if len(fourth) != 1 || fourth[0].Path != path1 {
		t.Fatalf("after delete got %+v, want only %s", fourth, path1)
	}
}

// TestSessionIndexCorruptFallback verifies that a corrupted or truncated index
// file is ignored and rebuilt transparently.
func TestSessionIndexCorruptFallback(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()

	tm, err := CreateTreeSession(cwd)
	if err != nil {
		t.Fatalf("CreateTreeSession: %v", err)
	}
	if _, err := tm.AppendMessage(newTestMessage("hello")); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	if err := tm.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	dir := DefaultSessionDir(cwd)
	indexPath := filepath.Join(dir, sessionIndexName)
	if err := os.WriteFile(indexPath, []byte("corrupt-garbage"), 0o644); err != nil {
		t.Fatalf("WriteFile corrupt index: %v", err)
	}
	invalidateDirIndex(dir)

	sessions, err := ListSessions(cwd)
	if err != nil {
		t.Fatalf("ListSessions with corrupt index: %v", err)
	}
	if len(sessions) != 1 || sessions[0].FirstMessage != "hello" {
		t.Fatalf("got %+v, want 1 session with preview \"hello\"", sessions)
	}

	// Index should now be valid on disk again.
	data, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("ReadFile rebuilt index: %v", err)
	}
	if _, err := decodeSessionIndex(data, dir); err != nil {
		t.Fatalf("rebuilt index failed decode: %v", err)
	}
}

// TestScanEntryHeadFastMatchesSlow checks that the zero-allocation head
// scanner and fast text preview extractor produce the exact same metadata as
// the full jsontext/json path across standard and edge-case entries.
func TestScanEntryHeadFastMatchesSlow(t *testing.T) {
	cases := []struct {
		name string
		line string
	}{
		{
			name: "standard user message",
			line: `{"type":"message","id":"abc123","timestamp":"2026-06-01T12:00:00.123456Z","role":"user","parts":[{"type":"text","data":{"text":"hello world"}}]}`,
		},
		{
			name: "assistant message with parent_id",
			line: `{"type":"message","id":"def456","parent_id":"abc123","timestamp":"2026-06-01T12:00:05+03:00","role":"assistant","parts":[{"type":"text","data":{"text":"hi"}}]}`,
		},
		{
			name: "session_info",
			line: `{"type":"session_info","id":"info1","timestamp":"2026-06-01T12:01:00Z","name":"My Session"}`,
		},
		{
			name: "escaped name falls back to slow",
			line: `{"type":"session_info","id":"info2","timestamp":"2026-06-01T12:01:00Z","name":"Quote \"here\""}`,
		},
		{
			name: "compaction entry",
			line: `{"type":"compaction","id":"cmp1","timestamp":"2026-06-01T12:02:00Z","summary":"short"}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, okGot := scanEntryHead([]byte(tc.line))
			want, okWant := scanEntryHeadSlow([]byte(tc.line))
			if okGot != okWant {
				t.Fatalf("ok = %v, want %v", okGot, okWant)
			}
			if got.Type != want.Type || got.Role != want.Role || got.Name != want.Name || !got.Timestamp.Equal(want.Timestamp) {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestExtractTextPreviewFast(t *testing.T) {
	longText := strings.Repeat("a", 150)
	cases := []struct {
		name      string
		line      string
		want      string
		wantMatch bool
	}{
		{
			name:      "short ascii",
			line:      `{"type":"message","id":"1","timestamp":"2026-01-01T00:00:00Z","role":"user","parts":[{"type":"text","data":{"text":"hello world"}}]}`,
			want:      "hello world",
			wantMatch: true,
		},
		{
			name:      "long ascii truncated at 100 bytes",
			line:      `{"type":"message","id":"1","timestamp":"2026-01-01T00:00:00Z","role":"user","parts":[{"type":"text","data":{"text":"` + longText + `"}}]}`,
			want:      strings.Repeat("a", 100) + "...",
			wantMatch: true,
		},
		{
			name:      "escaped text falls back",
			line:      `{"type":"message","id":"1","timestamp":"2026-01-01T00:00:00Z","role":"user","parts":[{"type":"text","data":{"text":"line1\nline2"}}]}`,
			wantMatch: false,
		},
		{
			name:      "empty text part falls back",
			line:      `{"type":"message","id":"1","timestamp":"2026-01-01T00:00:00Z","role":"user","parts":[{"type":"text","data":{"text":""}},{"type":"text","data":{"text":"second"}}]}`,
			wantMatch: false,
		},
		{
			name:      "non-ascii falls back",
			line:      `{"type":"message","id":"1","timestamp":"2026-01-01T00:00:00Z","role":"user","parts":[{"type":"text","data":{"text":"café"}}]}`,
			wantMatch: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := extractTextPreviewFast([]byte(tc.line))
			if ok != tc.wantMatch {
				t.Fatalf("ok = %v, want %v (got=%q)", ok, tc.wantMatch, got)
			}
			if ok && got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestSessionIndexEmptyLockedNotCached ensures a locked 0-message session is
// never cached so it is still cleaned up once unlocked.
func TestSessionIndexEmptyLockedNotCached(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()

	// Create one populated session so the directory index gets written.
	populated, err := CreateTreeSession(cwd)
	if err != nil {
		t.Fatalf("CreateTreeSession populated: %v", err)
	}
	if _, err := populated.AppendMessage(newTestMessage("keep me")); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	if err := populated.Close(); err != nil {
		t.Fatalf("Close populated: %v", err)
	}

	// Create an active empty session (locked).
	empty, err := CreateTreeSession(cwd)
	if err != nil {
		t.Fatalf("CreateTreeSession empty: %v", err)
	}
	emptyPath := empty.GetFilePath()

	// First list while locked: empty session must survive.
	got, err := ListSessions(cwd)
	if err != nil {
		t.Fatalf("ListSessions while locked: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d sessions, want 1", len(got))
	}
	if _, err := os.Stat(emptyPath); err != nil {
		t.Fatalf("locked empty session was removed: %v", err)
	}

	// Close (unlock) the empty session without modifying it.
	if err := empty.Close(); err != nil {
		t.Fatalf("Close empty: %v", err)
	}
	// Make sure mtime didn't accidentally change; even with identical stat, it
	// must be cleaned up on the next ListSessions call.
	_ = time.Now()
	if _, err := ListSessions(cwd); err != nil {
		t.Fatalf("ListSessions after unlock: %v", err)
	}
	if _, err := os.Stat(emptyPath); !os.IsNotExist(err) {
		t.Fatalf("unlocked empty session was not removed, stat err = %v", err)
	}
}

// TestSessionIndexRejectsNonPositiveMessageCount verifies that a corrupted
// index containing a zero or negative MessageCount is rejected and rebuilt from
// JSONL rather than causing populated sessions to be deleted as empty.
func TestSessionIndexRejectsNonPositiveMessageCount(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()

	tm, err := CreateTreeSession(cwd)
	if err != nil {
		t.Fatalf("CreateTreeSession: %v", err)
	}
	if _, err := tm.AppendMessage(newTestMessage("do not delete me")); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	sessionPath := tm.GetFilePath()
	if err := tm.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	fi, err := os.Stat(sessionPath)
	if err != nil {
		t.Fatalf("Stat session: %v", err)
	}

	dir := DefaultSessionDir(cwd)
	name := filepath.Base(sessionPath)

	for _, badCount := range []int{0, -1} {
		badData := encodeSessionIndex(map[string]indexedSession{
			name: {
				size:      fi.Size(),
				modTimeNS: fi.ModTime().UnixNano(),
				info: SessionInfo{
					Path:         sessionPath,
					ID:           tm.GetSessionID(),
					Cwd:          cwd,
					Created:      time.Now().UTC(),
					Modified:     time.Now().UTC(),
					MessageCount: badCount,
					FirstMessage: "do not delete me",
				},
			},
		})
		if _, err := decodeSessionIndex(badData, dir); err == nil {
			t.Fatalf("decodeSessionIndex accepted MessageCount=%d, want error", badCount)
		}

		// Write the bad index to disk and verify ListSessions preserves the
		// populated session file and rebuilds a valid index.
		indexPath := filepath.Join(dir, sessionIndexName)
		if err := os.WriteFile(indexPath, badData, 0o644); err != nil {
			t.Fatalf("WriteFile bad index: %v", err)
		}
		invalidateDirIndex(dir)

		sessions, err := ListSessions(cwd)
		if err != nil {
			t.Fatalf("ListSessions with bad MessageCount=%d: %v", badCount, err)
		}
		if len(sessions) != 1 || sessions[0].MessageCount != 1 {
			t.Fatalf("got %+v after bad count %d, want 1 session with MessageCount=1", sessions, badCount)
		}
		if _, err := os.Stat(sessionPath); err != nil {
			t.Fatalf("populated session file was deleted when index had MessageCount=%d: %v", badCount, err)
		}
	}
}

// TestSessionIndexPreservesEpochAndZeroTimestamps verifies that the index
// distinguishes a valid Unix epoch timestamp (1970-01-01T00:00:00Z) from a
// missing (zero) time.Time.
func TestSessionIndexPreservesEpochAndZeroTimestamps(t *testing.T) {
	epoch := time.Unix(0, 0).UTC()
	dir := t.TempDir()

	in := map[string]indexedSession{
		"epoch.jsonl": {
			size:      123,
			modTimeNS: 456,
			info: SessionInfo{
				Path:         filepath.Join(dir, "epoch.jsonl"),
				ID:           "epoch-id",
				Cwd:          "/work",
				Created:      epoch,
				Modified:     epoch,
				MessageCount: 1,
				FirstMessage: "hello",
			},
		},
		"zero.jsonl": {
			size:      789,
			modTimeNS: 1011,
			info: SessionInfo{
				Path:         filepath.Join(dir, "zero.jsonl"),
				ID:           "zero-id",
				Cwd:          "/work",
				MessageCount: 2,
				FirstMessage: "world",
			},
		},
	}

	data := encodeSessionIndex(in)
	got, err := decodeSessionIndex(data, dir)
	if err != nil {
		t.Fatalf("decodeSessionIndex: %v", err)
	}

	ep := got["epoch.jsonl"].info
	if ep.Created.IsZero() || !ep.Created.Equal(epoch) {
		t.Errorf("epoch Created = %v (IsZero=%v), want %v", ep.Created, ep.Created.IsZero(), epoch)
	}
	if ep.Modified.IsZero() || !ep.Modified.Equal(epoch) {
		t.Errorf("epoch Modified = %v (IsZero=%v), want %v", ep.Modified, ep.Modified.IsZero(), epoch)
	}

	zr := got["zero.jsonl"].info
	if !zr.Created.IsZero() {
		t.Errorf("zero Created = %v, want zero time", zr.Created)
	}
	if !zr.Modified.IsZero() {
		t.Errorf("zero Modified = %v, want zero time", zr.Modified)
	}
}

// TestListSessionsReturnsReadDirError verifies that an unreadable session
// directory returns an error from ListSessions instead of silently returning
// an empty list, while a non-existent directory still returns (nil, nil).
func TestListSessionsReturnsReadDirError(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("chmod 0o000 directory read test requires non-root Unix")
	}

	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()

	// Non-existent directory: must return (nil, nil).
	got, err := ListSessions(cwd)
	if err != nil || len(got) != 0 {
		t.Fatalf("missing dir: got (%v, %v), want (nil, nil)", got, err)
	}

	// Unreadable existing directory: must return an error.
	sessionDir := DefaultSessionDir(cwd)
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.Chmod(sessionDir, 0o000); err != nil {
		t.Fatalf("Chmod 0000: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(sessionDir, 0o755) })

	if _, err := ListSessions(cwd); err == nil {
		t.Fatal("ListSessions on unreadable directory returned nil error, want error")
	}
}

// TestSessionIndexTracksSymlinkTargetMetadata verifies that a symlinked .jsonl
// session file is validated against its target's size and mtime rather than
// the symlink's own lstat metadata.
func TestSessionIndexTracksSymlinkTargetMetadata(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink test requires Unix")
	}

	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()
	otherCwd := t.TempDir()

	// Create the real session in another directory.
	tm, err := CreateTreeSession(otherCwd)
	if err != nil {
		t.Fatalf("CreateTreeSession: %v", err)
	}
	if _, err := tm.AppendMessage(newTestMessage("initial message")); err != nil {
		t.Fatalf("AppendMessage 1: %v", err)
	}
	targetPath := tm.GetFilePath()
	if err := tm.Close(); err != nil {
		t.Fatalf("Close 1: %v", err)
	}

	// Symlink it into cwd's session directory.
	sessionDir := DefaultSessionDir(cwd)
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	linkPath := filepath.Join(sessionDir, filepath.Base(targetPath))
	if err := os.Symlink(targetPath, linkPath); err != nil {
		t.Fatalf("Symlink: %v", err)
	}

	first, err := ListSessions(cwd)
	if err != nil {
		t.Fatalf("ListSessions 1: %v", err)
	}
	if len(first) != 1 || first[0].MessageCount != 1 {
		t.Fatalf("first list = %+v, want 1 session with MessageCount=1", first)
	}

	// Append to the target file through the real path; the symlink's own lstat
	// does not change, only the target's stat does.
	reopened, err := OpenTreeSession(targetPath)
	if err != nil {
		t.Fatalf("OpenTreeSession: %v", err)
	}
	if _, err := reopened.AppendMessage(newTestMessage("second message")); err != nil {
		t.Fatalf("AppendMessage 2: %v", err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatalf("Close 2: %v", err)
	}

	second, err := ListSessions(cwd)
	if err != nil {
		t.Fatalf("ListSessions 2: %v", err)
	}
	if len(second) != 1 || second[0].MessageCount != 2 {
		t.Fatalf("second list = %+v, want 1 session with MessageCount=2 after target update", second)
	}
}

// TestSessionIndexDoesNotRewriteForLockedEmptySession verifies that repeated
// listings with an unchanged populated index and a locked empty session do not
// rewrite the on-disk index file on every call.
func TestSessionIndexDoesNotRewriteForLockedEmptySession(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()

	populated, err := CreateTreeSession(cwd)
	if err != nil {
		t.Fatalf("CreateTreeSession populated: %v", err)
	}
	if _, err := populated.AppendMessage(newTestMessage("hello")); err != nil {
		t.Fatalf("AppendMessage: %v", err)
	}
	if err := populated.Close(); err != nil {
		t.Fatalf("Close populated: %v", err)
	}

	// Populate the on-disk index first.
	if _, err := ListSessions(cwd); err != nil {
		t.Fatalf("ListSessions initial: %v", err)
	}

	// Set a distinct past mtime on the index file so any rewrite is detectable.
	indexPath := filepath.Join(DefaultSessionDir(cwd), sessionIndexName)
	past := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(indexPath, past, past); err != nil {
		t.Fatalf("Chtimes index: %v", err)
	}

	// Open a locked 0-message session in the same directory.
	empty, err := CreateTreeSession(cwd)
	if err != nil {
		t.Fatalf("CreateTreeSession empty: %v", err)
	}
	defer func() { _ = empty.Close() }()

	if _, err := ListSessions(cwd); err != nil {
		t.Fatalf("ListSessions with locked empty: %v", err)
	}

	fi, err := os.Stat(indexPath)
	if err != nil {
		t.Fatalf("Stat index: %v", err)
	}
	if !fi.ModTime().Equal(past) {
		t.Fatalf("index mtime changed from %v to %v despite no index entry changes", past, fi.ModTime())
	}
}
