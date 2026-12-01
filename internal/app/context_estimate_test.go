package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"charm.land/fantasy"

	"github.com/mark3labs/kit/internal/session"
	kit "github.com/mark3labs/kit/pkg/kit"
)

// usageModel is a local model whose reply reports token usage, so that a
// turn gives the SDK a provider-reported context count.
type usageModel struct {
	kit.LLMLanguageModel
}

// Provider returns the local provider name.
func (usageModel) Provider() string { return "local" }

// Model returns the local model identifier.
func (usageModel) Model() string { return "usage" }

// Stream emits a short reply that reports 5100 tokens of context.
func (usageModel) Stream(context.Context, kit.LLMCall) (kit.LLMStreamResponse, error) {
	return func(yield func(kit.LLMStreamPart) bool) {
		for _, part := range []kit.LLMStreamPart{
			{Type: kit.LLMStreamPartTypeTextStart, ID: "reply"},
			{Type: kit.LLMStreamPartTypeTextDelta, ID: "reply", Delta: "done"},
			{Type: kit.LLMStreamPartTypeTextEnd, ID: "reply"},
			{Type: kit.LLMStreamPartTypeFinish, FinishReason: kit.FinishReasonStop,
				Usage: kit.LLMUsage{InputTokens: 5000, OutputTokens: 100}},
		} {
			if !yield(part) {
				return
			}
		}
	}, nil
}

// newEstimateKit creates an offline Kit with an in-memory session.
func newEstimateKit(t *testing.T) *kit.Kit {
	t.Helper()
	opts := &kit.Options{
		Model: "local/usage",
		Providers: map[string]kit.ProviderFactory{
			"local": func(context.Context, *kit.ProviderConfig, string) (*kit.ProviderResult, error) {
				return &kit.ProviderResult{Model: usageModel{}}, nil
			},
		},
	}
	kit.Isolated()(opts)
	k, err := kit.New(context.Background(), opts)
	if err != nil {
		t.Fatalf("kit.New: %v", err)
	}
	t.Cleanup(func() { _ = k.Close() })
	return k
}

// sessionWithText creates an in-memory session that holds one user message
// of chars characters: chars/4 tokens for the SDK estimate.
func sessionWithText(t *testing.T, chars int) *session.TreeManager {
	t.Helper()
	tm := session.InMemoryTreeSession(t.TempDir())
	if _, err := tm.AppendLLMMessage(fantasy.NewUserMessage(strings.Repeat("a", chars))); err != nil {
		t.Fatalf("AppendLLMMessage: %v", err)
	}
	return tm
}

// contextTokens returns the last context fill that the app gave the tracker.
func (s *usageUpdaterStub) contextTokens() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastContextTokens
}

// TestNewShowsContextOfResumedSession verifies that a session resumed at
// startup (--continue, --session) fills the context monitor immediately. It
// showed 0 until the first turn completed.
func TestNewShowsContextOfResumedSession(t *testing.T) {
	k := newEstimateKit(t)
	// The session of the Kit instance already has history, as it does after
	// kit.New opens a saved session.
	if _, err := k.GetTreeSession().AppendLLMMessage(fantasy.NewUserMessage(strings.Repeat("a", 8000))); err != nil {
		t.Fatalf("AppendLLMMessage: %v", err)
	}

	usage := &usageUpdaterStub{}
	a := New(Options{Kit: k, TreeSession: k.GetTreeSession(), UsageTracker: usage}, k.GetTreeSession().GetLLMMessages())
	defer a.Close()

	if got := usage.contextTokens(); got != 2000 {
		t.Fatalf("context tokens at startup = %d, want 2000", got)
	}
}

// TestNewShowsZeroContextForEmptySession verifies that a new session starts
// with an empty context monitor.
func TestNewShowsZeroContextForEmptySession(t *testing.T) {
	k := newEstimateKit(t)
	usage := &usageUpdaterStub{}
	a := New(Options{Kit: k, TreeSession: k.GetTreeSession(), UsageTracker: usage}, nil)
	defer a.Close()

	if got := usage.contextTokens(); got != 0 {
		t.Fatalf("context tokens for an empty session = %d, want 0", got)
	}
}

// TestSwitchTreeSessionShowsContextOfNewSession verifies the /resume and
// /import path: after the session is replaced, the context monitor shows the
// estimate for the new session. It kept the count of the previous session
// (or 0 at startup with --resume) until the first turn completed.
func TestSwitchTreeSessionShowsContextOfNewSession(t *testing.T) {
	k := newEstimateKit(t)
	usage := &usageUpdaterStub{}
	a := New(Options{Kit: k, TreeSession: k.GetTreeSession(), UsageTracker: usage}, nil)
	defer a.Close()

	// A real turn in the first session: the provider reports 5100 tokens.
	if err := a.RunOnceWithDisplay(context.Background(), "hello", func(Event) {}); err != nil {
		t.Fatalf("RunOnceWithDisplay: %v", err)
	}
	if got := usage.contextTokens(); got != 5100 {
		t.Fatalf("context tokens after the turn = %d, want the reported 5100", got)
	}

	// Resume a session of about 1000 tokens.
	a.SwitchTreeSession(sessionWithText(t, 4000))
	if got := usage.contextTokens(); got != 1000 {
		t.Fatalf("context tokens after the switch = %d, want 1000 (the estimate for the resumed session)", got)
	}

	// A switch to an empty session (/new) empties the monitor.
	a.SwitchTreeSession(session.InMemoryTreeSession(t.TempDir()))
	if got := usage.contextTokens(); got != 0 {
		t.Fatalf("context tokens after the switch to an empty session = %d, want 0", got)
	}
}

// TestForkSessionShowsContextOfFork verifies that a fork, which has the
// history up to the target, shows the context of that history.
func TestForkSessionShowsContextOfFork(t *testing.T) {
	// ForkSession writes the new session below the home directory.
	t.Setenv("HOME", t.TempDir())

	k := newEstimateKit(t)
	tm := k.GetTreeSession()
	firstID, err := tm.AppendLLMMessage(fantasy.NewUserMessage(strings.Repeat("a", 4000)))
	if err != nil {
		t.Fatalf("AppendLLMMessage: %v", err)
	}
	if _, err := tm.AppendLLMMessage(fantasy.NewUserMessage(strings.Repeat("b", 4000))); err != nil {
		t.Fatalf("AppendLLMMessage: %v", err)
	}

	usage := &usageUpdaterStub{}
	a := New(Options{Kit: k, TreeSession: tm, UsageTracker: usage}, tm.GetLLMMessages())
	defer a.Close()
	if got := usage.contextTokens(); got != 2000 {
		t.Fatalf("context tokens before the fork = %d, want 2000", got)
	}

	// Fork at the first message: the new session has one message of two.
	if err := a.ForkSession(t.TempDir(), firstID); err != nil {
		t.Fatalf("ForkSession: %v", err)
	}
	if got := usage.contextTokens(); got != 1000 {
		t.Fatalf("context tokens after the fork = %d, want 1000", got)
	}
}

// TestPopLastUserMessageShowsContextWithoutRemovedTurn verifies the /undo and
// /retry path: when the last turn is removed, the context monitor goes down
// by that turn. It kept the count of the last response until the next one.
func TestPopLastUserMessageShowsContextWithoutRemovedTurn(t *testing.T) {
	k := newEstimateKit(t)
	usage := &usageUpdaterStub{}
	a := New(Options{Kit: k, TreeSession: k.GetTreeSession(), UsageTracker: usage}, nil)
	defer a.Close()

	// Two turns. Each prompt is about 1000 tokens, each reply is 1 token,
	// and the provider reports 5100 tokens of context.
	for _, letter := range []string{"a", "b"} {
		if err := a.RunOnceWithDisplay(context.Background(), strings.Repeat(letter, 4000), func(Event) {}); err != nil {
			t.Fatalf("RunOnceWithDisplay: %v", err)
		}
	}
	if got := usage.contextTokens(); got != 5100 {
		t.Fatalf("context tokens after the turns = %d, want the reported 5100", got)
	}

	// Remove the second turn: its prompt and its reply, 1001 tokens.
	prompt, _, err := a.PopLastUserMessage()
	if err != nil {
		t.Fatalf("PopLastUserMessage: %v", err)
	}
	if prompt != strings.Repeat("b", 4000) {
		t.Fatalf("PopLastUserMessage returned the wrong prompt")
	}
	if got := usage.contextTokens(); got != 4099 {
		t.Fatalf("context tokens after the turn is removed = %d, want 4099 (5100 less the 1001 of the turn)", got)
	}
}

// TestCompactShowsContextOfCompactedConversation verifies the /compact path:
// the context monitor shows the fill of the compacted conversation. It went
// to 0 until the next response.
func TestCompactShowsContextOfCompactedConversation(t *testing.T) {
	opts := &kit.Options{
		Model: "local/usage",
		Providers: map[string]kit.ProviderFactory{
			"local": func(context.Context, *kit.ProviderConfig, string) (*kit.ProviderResult, error) {
				return &kit.ProviderResult{Model: usageModel{}}, nil
			},
		},
		// Keep less than one prompt, so that the compaction has messages to
		// summarise.
		CompactionOptions: &kit.CompactionOptions{KeepRecentTokens: 500},
	}
	kit.Isolated()(opts)
	k, err := kit.New(context.Background(), opts)
	if err != nil {
		t.Fatalf("kit.New: %v", err)
	}
	defer func() { _ = k.Close() }()

	usage := &usageUpdaterStub{}
	a := New(Options{Kit: k, TreeSession: k.GetTreeSession(), UsageTracker: usage}, nil)
	defer a.Close()

	for _, letter := range []string{"a", "b"} {
		if err := a.RunOnceWithDisplay(context.Background(), strings.Repeat(letter, 4000), func(Event) {}); err != nil {
			t.Fatalf("RunOnceWithDisplay: %v", err)
		}
	}
	if got := usage.contextTokens(); got != 5100 {
		t.Fatalf("context tokens before the compaction = %d, want the reported 5100", got)
	}

	var compaction kit.CompactionEvent
	unsub := k.OnCompaction(func(e kit.CompactionEvent) { compaction = e })
	defer unsub()

	done := make(chan string, 1)
	if err := a.CompactAsync("", func() { done <- "" }, func(msg string) { done <- msg }); err != nil {
		t.Fatalf("CompactAsync: %v", err)
	}
	select {
	case msg := <-done:
		if msg != "" {
			t.Fatalf("compaction failed: %s", msg)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("compaction did not complete")
	}

	// A short summary replaced the prompts (about 1000 tokens each). The
	// count goes down by the tokens that the compaction freed, and keeps the
	// overhead that the response reported.
	saved := compaction.OriginalTokens - compaction.CompactedTokens
	if saved < 900 {
		t.Fatalf("compaction freed %d tokens, want 1000 or more: the test did not compact a prompt", saved)
	}
	if got, want := usage.contextTokens(), 5100-saved; got != want {
		t.Fatalf("context tokens after the compaction = %d, want %d (5100 less the %d that the compaction freed)", got, want, saved)
	}
}
