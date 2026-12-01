package kit

import (
	"errors"
	"strings"
	"testing"

	"charm.land/fantasy"

	"github.com/mark3labs/kit/internal/session"
)

// TestErrNoSessionSentinel verifies that every session-dependent entry point
// returns the shared ErrNoSession sentinel when the Kit has no session
// manager, so callers can classify the failure with errors.Is instead of
// matching the message text.
func TestErrNoSessionSentinel(t *testing.T) {
	k := &Kit{}

	if err := k.Branch("x"); !errors.Is(err, ErrNoSession) {
		t.Fatalf("Branch: got %v, want ErrNoSession", err)
	}
	if err := k.NavigateTo("x"); !errors.Is(err, ErrNoSession) {
		t.Fatalf("NavigateTo: got %v, want ErrNoSession", err)
	}
	if _, err := k.SummarizeBranch("a", "b"); !errors.Is(err, ErrNoSession) {
		t.Fatalf("SummarizeBranch: got %v, want ErrNoSession", err)
	}
	if err := k.CollapseBranch("a", "b", "s"); !errors.Is(err, ErrNoSession) {
		t.Fatalf("CollapseBranch: got %v, want ErrNoSession", err)
	}
	if err := k.SetSessionName("n"); !errors.Is(err, ErrNoSession) {
		t.Fatalf("SetSessionName: got %v, want ErrNoSession", err)
	}

	api := &extensionAPI{kit: k}
	if _, err := api.AppendEntry("ext", "{}"); !errors.Is(err, ErrNoSession) {
		t.Fatalf("extensionAPI.AppendEntry: got %v, want ErrNoSession", err)
	}
}

// TestSetTreeSessionDropsStaleTokenCount verifies that replacing the session
// drops the provider-reported token count of the old one. A stale count gave
// the usage of the previous session to GetContextStats (and to the status
// bar) after /resume, until the first turn in the new session completed.
func TestSetTreeSessionDropsStaleTokenCount(t *testing.T) {
	rec := &recordingFactory{}
	k := newProviderTestKit(t, &Options{
		Model:     "local/tiny-1b",
		Providers: map[string]ProviderFactory{"local": rec.factory("local")},
	})

	// A completed turn in the first session reported 22k tokens.
	k.lastInputTokensMu.Lock()
	k.lastInputTokens = 22000
	k.lastInputTokensMu.Unlock()

	// The resumed session holds 4000 characters: about 1000 tokens.
	resumed := session.InMemoryTreeSession(t.TempDir())
	if _, err := resumed.AppendLLMMessage(fantasy.NewUserMessage(strings.Repeat("a", 4000))); err != nil {
		t.Fatalf("AppendLLMMessage: %v", err)
	}
	k.SetTreeSession(resumed)

	stats := k.GetContextStats()
	if stats.MessageCount != 1 {
		t.Fatalf("MessageCount = %d, want 1", stats.MessageCount)
	}
	if stats.EstimatedTokens != 1000 {
		t.Fatalf("EstimatedTokens = %d, want 1000 (the estimate for the resumed session, not the 22000 of the old one)", stats.EstimatedTokens)
	}

	// SetSessionManager replaces the session too, so it drops the count too.
	k.lastInputTokensMu.Lock()
	k.lastInputTokens = 22000
	k.lastInputTokensMu.Unlock()
	k.SetSessionManager(NewTreeManagerAdapter(session.InMemoryTreeSession(t.TempDir())))
	if got := k.GetContextStats().EstimatedTokens; got != 0 {
		t.Fatalf("EstimatedTokens after SetSessionManager = %d, want 0 for an empty session", got)
	}
}
