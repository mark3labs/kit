package acpserver

import (
	"strings"
	"sync"
	"testing"
	"time"

	acp "github.com/coder/acp-go-sdk"

	kit "github.com/mark3labs/kit/pkg/kit"
)

func TestDeltaCoalescer_BatchesAndPreservesOrder(t *testing.T) {
	t.Parallel()

	var (
		mu      sync.Mutex
		updates []acp.SessionUpdate
	)
	c := newDeltaCoalescer(25*time.Millisecond, func(u acp.SessionUpdate) {
		mu.Lock()
		updates = append(updates, u)
		mu.Unlock()
	})
	// Use a manual scheduler so batching assertions never depend on goroutine
	// scheduling or live timer races.
	var fire func()
	c.schedule = func(_ time.Duration, fn func()) func() {
		fire = fn
		return func() { fire = nil }
	}

	// Rapid consecutive text chunks coalesce into one update.
	c.push(deltaText, "Hello")
	c.push(deltaText, ", ")
	c.push(deltaText, "world!")
	// Switching to thought flushes pending text immediately before buffering thought.
	c.push(deltaThought, "think ")
	c.push(deltaThought, "hard")
	if fire == nil {
		t.Fatal("expected flush callback to be scheduled for buffered thought")
	}
	fire()
	c.closeAndFlush(nil)

	mu.Lock()
	defer mu.Unlock()
	if len(updates) != 2 {
		t.Fatalf("got %d updates, want 2: %+v", len(updates), updates)
	}
	if updates[0].AgentMessageChunk == nil || updates[0].AgentMessageChunk.Content.Text == nil ||
		updates[0].AgentMessageChunk.Content.Text.Text != "Hello, world!" {
		t.Fatalf("update[0] = %+v, want text 'Hello, world!'", updates[0])
	}
	if updates[1].AgentThoughtChunk == nil || updates[1].AgentThoughtChunk.Content.Text == nil ||
		updates[1].AgentThoughtChunk.Content.Text.Text != "think hard" {
		t.Fatalf("update[1] = %+v, want thought 'think hard'", updates[1])
	}
}

func TestDeltaCoalescer_TimerFlushes(t *testing.T) {
	t.Parallel()

	done := make(chan string, 1)
	c := newDeltaCoalescer(10*time.Millisecond, func(u acp.SessionUpdate) {
		if u.AgentMessageChunk != nil && u.AgentMessageChunk.Content.Text != nil {
			done <- u.AgentMessageChunk.Content.Text.Text
		}
	})
	defer c.closeAndFlush(nil)

	// Push once so the assertion checks live timer delivery without depending
	// on scheduling between multiple pushes.
	c.push(deltaText, "ab")

	select {
	case got := <-done:
		if got != "ab" {
			t.Fatalf("got %q, want %q", got, "ab")
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for coalesced delta flush")
	}
}

func TestDeltaCoalescer_CloseAndFlushUsesFinalSend(t *testing.T) {
	t.Parallel()

	var regular, final []string
	c := newDeltaCoalescer(time.Hour, func(u acp.SessionUpdate) {
		if u.AgentMessageChunk != nil && u.AgentMessageChunk.Content.Text != nil {
			regular = append(regular, u.AgentMessageChunk.Content.Text.Text)
		}
	})
	c.schedule = func(_ time.Duration, _ func()) func() { return func() {} }

	c.push(deltaText, "buffered tail")
	c.closeAndFlush(func(u acp.SessionUpdate) {
		if u.AgentMessageChunk != nil && u.AgentMessageChunk.Content.Text != nil {
			final = append(final, u.AgentMessageChunk.Content.Text.Text)
		}
	})

	if len(regular) != 0 {
		t.Fatalf("regular send called %v, want none", regular)
	}
	if len(final) != 1 || final[0] != "buffered tail" {
		t.Fatalf("final send = %v, want [buffered tail]", final)
	}
}

func TestRegisterHistoryToolIDs_MatchesHistoryUpdates(t *testing.T) {
	t.Parallel()

	msgs := []kit.StructuredMessage{
		{
			Role: kit.RoleAssistant,
			Parts: []kit.ContentPart{
				kit.ToolCall{ID: "call_1", Name: "read", Input: `{"path":"a.go"}`},
				kit.ToolCall{ID: "call_1", Name: "read", Input: `{"path":"b.go"}`},
				kit.ToolCall{ID: "", Name: "ls", Input: `{}`},
			},
		},
	}

	m1 := newToolIDMapper()
	_ = historyUpdates(msgs, "/tmp", m1)

	m2 := newToolIDMapper()
	registerHistoryToolIDs(msgs, m2)

	// Next calls with the same IDs must produce identical disambiguated IDs.
	if got1, got2 := m1.start("call_1"), m2.start("call_1"); got1 != got2 || got2 != "call_1~2" {
		t.Fatalf("call_1 next = (%q, %q), want call_1~2", got1, got2)
	}
	if got1, got2 := m1.start(""), m2.start(""); got1 != got2 || got2 != "tool_2" {
		t.Fatalf("anon next = (%q, %q), want tool_2", got1, got2)
	}
}

func TestClientFS_ReadTextFileRangePassesLineAndLimit(t *testing.T) {
	h := newHarness(t, []scriptStep{
		{tool: "read", input: `{"path":"big.txt","offset":3,"limit":2}`},
	}, fullClient)

	var (
		mu       sync.Mutex
		lastReq  acp.ReadTextFileRequest
		gotCalls int
	)
	h.client.files[h.cwd+"/big.txt"] = "L1\nL2\nL3\nL4\nL5\n"
	h.client.readRangeHook = func(p acp.ReadTextFileRequest) {
		mu.Lock()
		lastReq = p
		gotCalls++
		mu.Unlock()
	}

	sid := h.newSession(t)
	h.prompt(t, sid, "read slice")

	mu.Lock()
	defer mu.Unlock()
	if gotCalls != 1 {
		t.Fatalf("ReadTextFile calls = %d, want 1", gotCalls)
	}
	if lastReq.Line == nil || *lastReq.Line != 3 {
		t.Fatalf("Line = %v, want 3", lastReq.Line)
	}
	if lastReq.Limit == nil || *lastReq.Limit != 3 {
		// Read requests limit+1 (2+1=3) for lookahead.
		t.Fatalf("Limit = %v, want 3", lastReq.Limit)
	}
	res := h.model.toolResult()
	if !strings.Contains(res, "3: L3") || !strings.Contains(res, "4: L4") || strings.Contains(res, "5: L5") {
		t.Fatalf("unexpected tool result: %q", res)
	}
	if !strings.Contains(res, "Use offset=5") {
		t.Fatalf("expected continuation hint in tool result: %q", res)
	}
}

func TestSliceLines_PreservesBlankLookaheadAndTrailingNewlines(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		text  string
		line  int
		limit int
		want  string
	}{
		{
			name:  "blank lookahead line",
			text:  "a\n\nb\n",
			line:  1,
			limit: 2,
			want:  "a\n\n",
		},
		{
			name:  "file ending in one newline",
			text:  "a\nb\n",
			line:  1,
			limit: 3,
			want:  "a\nb\n",
		},
		{
			name:  "file ending in two newlines",
			text:  "a\nb\n\n",
			line:  1,
			limit: 3,
			want:  "a\nb\n\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sliceLines(tc.text, tc.line, tc.limit); got != tc.want {
				t.Fatalf("sliceLines(%q, %d, %d) = %q, want %q", tc.text, tc.line, tc.limit, got, tc.want)
			}
		})
	}
}
