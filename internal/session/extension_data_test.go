package session

import (
	"testing"

	"github.com/mark3labs/kit/internal/message"
)

func TestTreeManager_ExtensionDataSurvivesCompaction(t *testing.T) {
	tm := InMemoryTreeSession(t.TempDir())

	// Append initial extension data
	extID1, err := tm.AppendExtensionData("todo", `[{"id":"1","content":"task 1","status":"pending"}]`)
	if err != nil {
		t.Fatalf("AppendExtensionData failed: %v", err)
	}

	// Append messages
	msgID1, err := tm.AppendMessage(message.Message{Role: message.RoleUser, Parts: []message.ContentPart{message.TextContent{Text: "hello"}}})
	if err != nil {
		t.Fatalf("AppendMessage failed: %v", err)
	}
	_, err = tm.AppendMessage(message.Message{Role: message.RoleAssistant, Parts: []message.ContentPart{message.TextContent{Text: "hi"}}})
	if err != nil {
		t.Fatalf("AppendMessage failed: %v", err)
	}

	// Verify extension data is readable before compaction
	entries := tm.GetExtensionData("todo")
	if len(entries) != 1 || entries[0].ID != extID1 {
		t.Fatalf("expected 1 entry before compaction, got %d", len(entries))
	}

	// Perform compaction
	compactID, err := tm.AppendCompaction("Compacted conversation", msgID1, 1000, 200, 2, nil, nil)
	if err != nil {
		t.Fatalf("AppendCompaction failed: %v", err)
	}
	if compactID == "" {
		t.Fatal("expected non-empty compaction ID")
	}

	// Verify extension data survives compaction
	entries = tm.GetExtensionData("todo")
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry after compaction, got %d", len(entries))
	}
	if entries[0].ID != extID1 {
		t.Errorf("expected entry %s, got %s", extID1, entries[0].ID)
	}
	if entries[0].Data != `[{"id":"1","content":"task 1","status":"pending"}]` {
		t.Errorf("unexpected data: %s", entries[0].Data)
	}

	// Append a new extension data entry on the compacted branch
	extID2, err := tm.AppendExtensionData("todo", `[{"id":"1","content":"task 1","status":"completed"}]`)
	if err != nil {
		t.Fatalf("AppendExtensionData after compaction failed: %v", err)
	}

	// Both entries should now be returned in chronological order
	entries = tm.GetExtensionData("todo")
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries after second append, got %d", len(entries))
	}
	if entries[0].ID != extID1 || entries[1].ID != extID2 {
		t.Errorf("unexpected entry IDs: %s, %s", entries[0].ID, entries[1].ID)
	}
	if entries[1].Data != `[{"id":"1","content":"task 1","status":"completed"}]` {
		t.Errorf("unexpected latest data: %s", entries[1].Data)
	}
}

func TestTreeManager_ExtensionDataBranchIsolationAcrossCompaction(t *testing.T) {
	tm := InMemoryTreeSession(t.TempDir())

	// Base message
	baseMsgID, err := tm.AppendMessage(message.Message{Role: message.RoleUser, Parts: []message.ContentPart{message.TextContent{Text: "base"}}})
	if err != nil {
		t.Fatalf("AppendMessage failed: %v", err)
	}

	// Branch A: Add extension data, then compact
	_, err = tm.AppendExtensionData("todo", `[{"id":"A","content":"branch A task"}]`)
	if err != nil {
		t.Fatalf("AppendExtensionData branch A failed: %v", err)
	}
	compactIDA, err := tm.AppendCompaction("Compacted branch A", "", 500, 100, 1, nil, nil)
	if err != nil {
		t.Fatalf("AppendCompaction branch A failed: %v", err)
	}

	entriesA := tm.GetExtensionData("todo")
	if len(entriesA) != 1 || entriesA[0].Data != `[{"id":"A","content":"branch A task"}]` {
		t.Fatalf("expected branch A data, got: %+v", entriesA)
	}

	// Branch B: Branch off baseMsgID (before branch A's extension data)
	if err := tm.Branch(baseMsgID); err != nil {
		t.Fatalf("Branch failed: %v", err)
	}

	// Branch B should not see branch A's extension data
	entriesB := tm.GetExtensionData("todo")
	if len(entriesB) != 0 {
		t.Fatalf("expected 0 entries on branch B, got %d", len(entriesB))
	}

	// Add extension data to branch B
	_, err = tm.AppendExtensionData("todo", `[{"id":"B","content":"branch B task"}]`)
	if err != nil {
		t.Fatalf("AppendExtensionData branch B failed: %v", err)
	}

	entriesB = tm.GetExtensionData("todo")
	if len(entriesB) != 1 || entriesB[0].Data != `[{"id":"B","content":"branch B task"}]` {
		t.Fatalf("expected branch B data, got: %+v", entriesB)
	}

	// Verify branch A is still isolated
	if err := tm.Branch(compactIDA); err != nil {
		t.Fatalf("Branch to A failed: %v", err)
	}
	entriesA = tm.GetExtensionData("todo")
	if len(entriesA) != 1 || entriesA[0].Data != `[{"id":"A","content":"branch A task"}]` {
		t.Errorf("unexpected branch A entries (branch B leaked!): %+v", entriesA)
	}
}

func TestTreeManager_ForkCompactedSessionPreservesExtensionData(t *testing.T) {
	origDir := t.TempDir()
	tm, err := CreateTreeSession(origDir)
	if err != nil {
		t.Fatalf("CreateTreeSession failed: %v", err)
	}
	defer func() { _ = tm.Close() }()

	// 1. Append pre-compaction extension data and messages
	_, err = tm.AppendExtensionData("todo", `[{"id":"1","content":"task 1","status":"pending"}]`)
	if err != nil {
		t.Fatalf("AppendExtensionData failed: %v", err)
	}
	_, err = tm.AppendMessage(message.Message{Role: message.RoleUser, Parts: []message.ContentPart{message.TextContent{Text: "hello"}}})
	if err != nil {
		t.Fatalf("AppendMessage failed: %v", err)
	}

	// 2. Perform compaction
	_, err = tm.AppendCompaction("Compacted conversation", "", 1000, 200, 2, nil, nil)
	if err != nil {
		t.Fatalf("AppendCompaction failed: %v", err)
	}

	// 3. Append post-compaction message
	postMsgID, err := tm.AppendMessage(message.Message{Role: message.RoleUser, Parts: []message.ContentPart{message.TextContent{Text: "post-compaction message"}}})
	if err != nil {
		t.Fatalf("AppendMessage failed: %v", err)
	}

	// 4. Fork session from postMsgID into a new directory
	forkDir := t.TempDir()
	forkedTM, err := tm.ForkToNewSession(forkDir, postMsgID)
	if err != nil {
		t.Fatalf("ForkToNewSession failed: %v", err)
	}
	defer func() { _ = forkedTM.Close() }()

	// 5. Verify forked session has pre-compaction extension data
	forkedExt := forkedTM.GetExtensionData("todo")
	if len(forkedExt) != 1 {
		t.Fatalf("expected 1 extension entry in forked session, got %d", len(forkedExt))
	}
	if forkedExt[0].Data != `[{"id":"1","content":"task 1","status":"pending"}]` {
		t.Errorf("unexpected extension data in fork: %s", forkedExt[0].Data)
	}

	// 6. Verify we can append new extension data in fork
	_, err = forkedTM.AppendExtensionData("todo", `[{"id":"1","content":"task 1","status":"completed"}]`)
	if err != nil {
		t.Fatalf("AppendExtensionData in fork failed: %v", err)
	}

	updatedExt := forkedTM.GetExtensionData("todo")
	if len(updatedExt) != 2 {
		t.Fatalf("expected 2 extension entries in forked session after append, got %d", len(updatedExt))
	}
	if updatedExt[len(updatedExt)-1].Data != `[{"id":"1","content":"task 1","status":"completed"}]` {
		t.Errorf("unexpected latest extension data in fork: %s", updatedExt[len(updatedExt)-1].Data)
	}
}

func TestTreeManager_LegacyCompactionDoesNotFallBackToFirstKept(t *testing.T) {
	tm := InMemoryTreeSession(t.TempDir())

	// Append pre-compaction extension data and messages
	_, err := tm.AppendExtensionData("todo", `[{"id":"1","content":"old task"}]`)
	if err != nil {
		t.Fatalf("AppendExtensionData failed: %v", err)
	}
	firstKeptID, err := tm.AppendMessage(message.Message{Role: message.RoleUser, Parts: []message.ContentPart{message.TextContent{Text: "kept message"}}})
	if err != nil {
		t.Fatalf("AppendMessage failed: %v", err)
	}

	// Simulate a legacy CompactionEntry written by an earlier release:
	// PreCompactionLeafID is empty, but FirstKeptEntryID is populated.
	legacyEntry := &CompactionEntry{
		Entry:               NewEntry(EntryTypeCompaction, ""),
		Summary:             "legacy compaction",
		FirstKeptEntryID:    firstKeptID,
		PreCompactionLeafID: "", // empty as written by earlier release
		TokensBefore:        500,
		TokensAfter:         100,
		MessagesRemoved:     1,
	}
	_, err = tm.commitLeafLocked(legacyEntry, legacyEntry.ID, "compaction")
	if err != nil {
		t.Fatalf("commitLeafLocked failed: %v", err)
	}

	// With FirstKeptEntryID fallback removed, GetExtensionData must NOT traverse
	// before the compaction entry, returning 0 entries (matching earlier release behavior).
	entries := tm.GetExtensionData("todo")
	if len(entries) != 0 {
		t.Fatalf("expected 0 entries for legacy compaction without PreCompactionLeafID, got %d", len(entries))
	}
}
