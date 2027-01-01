package agent

import (
	"sync/atomic"
	"testing"

	"charm.land/fantasy"
)

func TestComposeModelTools_CachesUntilInvalidated(t *testing.T) {
	t.Parallel()

	var wrapCalls atomic.Int32
	baseTool := newTestTool("read")
	a := &Agent{
		coreTools: []fantasy.AgentTool{baseTool},
		toolWrapper: func(tools []fantasy.AgentTool) []fantasy.AgentTool {
			wrapCalls.Add(1)
			return tools
		},
	}

	// Repeated RequestSnapshot calls without mutation must reuse the cache.
	_, tools1 := a.RequestSnapshot()
	_, tools2 := a.RequestSnapshot()
	_, tools3 := a.RequestSnapshot()
	if len(tools1) != 1 || len(tools2) != 1 || len(tools3) != 1 {
		t.Fatalf("unexpected tool counts: %d, %d, %d", len(tools1), len(tools2), len(tools3))
	}
	if got := wrapCalls.Load(); got != 1 {
		t.Fatalf("toolWrapper called %d times for unchanged tool set, want 1", got)
	}

	// Mutating extra tools invalidates the cache and recomposes once.
	a.SetExtraTools([]fantasy.AgentTool{newTestTool("extra")})
	_, tools4 := a.RequestSnapshot()
	_, tools5 := a.RequestSnapshot()
	if len(tools4) != 2 || len(tools5) != 2 {
		t.Fatalf("unexpected tool counts after SetExtraTools: %d, %d", len(tools4), len(tools5))
	}
	if got := wrapCalls.Load(); got != 2 {
		t.Fatalf("toolWrapper called %d times after SetExtraTools, want 2", got)
	}

	// SetSystemPrompt also invalidates (covers skill/context-driven refreshes).
	a.SetSystemPrompt("new prompt")
	prompt, tools6 := a.RequestSnapshot()
	if prompt != "new prompt" || len(tools6) != 2 {
		t.Fatalf("prompt=%q len=%d", prompt, len(tools6))
	}
	if got := wrapCalls.Load(); got != 3 {
		t.Fatalf("toolWrapper called %d times after SetSystemPrompt, want 3", got)
	}
}
