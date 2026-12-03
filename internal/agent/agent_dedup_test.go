package agent

import (
	"context"
	"slices"
	"testing"

	"charm.land/fantasy"

	"github.com/mark3labs/kit/internal/models"
)

// TestDedupeToolsByName verifies duplicate tool names are collapsed to the
// first occurrence while order is otherwise preserved.
func TestDedupeToolsByName(t *testing.T) {
	in := []fantasy.AgentTool{
		newTestTool("read"),
		newTestTool("echo__greet"),
		newTestTool("write"),
		newTestTool("echo__greet"), // duplicate (e.g. re-loaded MCP tool)
		newTestTool("read"),        // duplicate
	}

	out := dedupeToolsByName(in)

	if len(out) != 3 {
		t.Fatalf("expected 3 unique tools, got %d", len(out))
	}
	want := []string{"read", "echo__greet", "write"}
	for i, name := range want {
		if out[i].Info().Name != name {
			t.Errorf("position %d: expected %q, got %q", i, name, out[i].Info().Name)
		}
	}
}

// TestComposeAllTools_DedupesInheritedMCPTools reproduces the subagent
// scenario: a child agent inherits the parent's already-prefixed MCP tools as
// coreTools AND re-loads the same MCP tools (here modeled via extraTools).
// Without dedup the composed list would carry duplicate names and providers
// like Anthropic reject the turn ("every tool name must be unique").
func TestComposeAllTools_DedupesInheritedMCPTools(t *testing.T) {
	a := &Agent{
		// Inherited from parent: core tools + a prefixed MCP tool.
		coreTools: []fantasy.AgentTool{
			newTestTool("read"),
			newTestTool("echo__greet"),
		},
		// Re-loaded duplicate of the same prefixed MCP tool.
		extraTools: []fantasy.AgentTool{
			newTestTool("echo__greet"),
		},
	}

	tools := a.composeAllTools()

	seen := make(map[string]int)
	for _, tool := range tools {
		seen[tool.Info().Name]++
	}
	for name, n := range seen {
		if n > 1 {
			t.Errorf("tool %q appears %d times; expected unique", name, n)
		}
	}
	if seen["echo__greet"] != 1 {
		t.Errorf("expected echo__greet exactly once, got %d", seen["echo__greet"])
	}
}

// TestComposeAllTools_CoreToolWinsOverUserTool verifies the core tool precedence rule:
// when a built-in core tool is enabled, it takes precedence over an extra tool with the
// same name (the user tool is ignored). When the core tool is disabled (not in coreTools),
// the user tool is used.
func TestComposeAllTools_CoreToolWinsOverUserTool(t *testing.T) {
	coreTodo := newTestTool("todo")
	userTodo := fantasy.NewAgentTool("todo", "user custom todo description", func(ctx context.Context, _ struct{}, _ fantasy.ToolCall) (fantasy.ToolResponse, error) {
		return fantasy.NewTextResponse("user tool called"), nil
	})

	// 1. Core tool is enabled: core tool wins, user tool is ignored.
	a := &Agent{
		coreTools: []fantasy.AgentTool{
			newTestTool("read"),
			coreTodo,
			newTestTool("write"),
		},
		extraTools: []fantasy.AgentTool{
			userTodo,
		},
	}

	tools := a.composeAllTools()

	var foundTodo fantasy.AgentTool
	for _, tool := range tools {
		if tool.Info().Name == "todo" {
			foundTodo = tool
			break
		}
	}
	if foundTodo == nil {
		t.Fatal("expected todo tool in composed tools")
	}
	if foundTodo != coreTodo {
		t.Errorf("expected core todo tool to take precedence over user tool, got: %q", foundTodo.Info().Description)
	}

	// Also verify GetTools exhibits the same behavior
	getTools := a.GetTools()
	foundInGet := false
	for _, tool := range getTools {
		if tool.Info().Name == "todo" {
			foundInGet = true
			if tool != coreTodo {
				t.Errorf("GetTools: expected core todo tool to take precedence, got: %q", tool.Info().Description)
			}
		}
	}
	if !foundInGet {
		t.Fatal("GetTools: expected todo tool to be present")
	}

	// 2. Core tool is disabled (not in coreTools): user tool is used.
	aDisabled := &Agent{
		coreTools: []fantasy.AgentTool{
			newTestTool("read"),
			newTestTool("write"),
		},
		extraTools: []fantasy.AgentTool{
			userTodo,
		},
	}

	toolsDisabled := aDisabled.composeAllTools()
	foundUserTodo := false
	for _, tool := range toolsDisabled {
		if tool.Info().Name == "todo" {
			foundUserTodo = true
			if tool.Info().Description != "user custom todo description" {
				t.Errorf("expected user todo tool when core tool disabled, got: %q", tool.Info().Description)
			}
		}
	}
	if !foundUserTodo {
		t.Fatal("expected user todo tool to be present when core tool is disabled")
	}
}

// builtinNames is the set that NewAgent keeps for the built-in core tools.
func builtinNames(names ...string) map[string]struct{} {
	set := make(map[string]struct{}, len(names))
	for _, n := range names {
		set[n] = struct{}{}
	}
	return set
}

// TestNewCoreToolCollisions verifies which extra tools are reported as
// hidden by an enabled built-in core tool.
func TestNewCoreToolCollisions(t *testing.T) {
	t.Run("an extra tool with the name of an enabled built-in tool", func(t *testing.T) {
		a := &Agent{builtinCoreNames: builtinNames("read", "write")}
		got := a.newCoreToolCollisions([]fantasy.AgentTool{
			newTestTool("my_ext"),
			newTestTool("read"),
			nil,
			newTestTool("read"), // the same name two times in one list
		})
		if !slices.Equal(got, []string{"read"}) {
			t.Errorf("expected [read], got %v", got)
		}
	})

	t.Run("each name is reported one time for an agent", func(t *testing.T) {
		a := &Agent{builtinCoreNames: builtinNames("read", "write")}
		extra := []fantasy.AgentTool{newTestTool("read")}
		if got := a.newCoreToolCollisions(extra); !slices.Equal(got, []string{"read"}) {
			t.Fatalf("first call: expected [read], got %v", got)
		}
		// AddTools, an extension reload and a prompt with ExtraTools each
		// register the full list again.
		if got := a.newCoreToolCollisions(extra); len(got) != 0 {
			t.Errorf("second call: expected no names, got %v", got)
		}
		// A name that was not reported before is still reported.
		extra = append(extra, newTestTool("write"))
		if got := a.newCoreToolCollisions(extra); !slices.Equal(got, []string{"write"}) {
			t.Errorf("third call: expected [write], got %v", got)
		}
	})

	t.Run("a disabled built-in tool", func(t *testing.T) {
		// todo is off: it is not in the set, and the user tool is used.
		a := &Agent{builtinCoreNames: builtinNames("read")}
		if got := a.newCoreToolCollisions([]fantasy.AgentTool{newTestTool("todo")}); len(got) != 0 {
			t.Errorf("expected no names, got %v", got)
		}
	})

	t.Run("a core set from the caller", func(t *testing.T) {
		// A subagent gets the tools of its parent as its core set, then
		// loads the extensions again. The user tool "todo" is thus in the
		// two lists, and no built-in tool hides it.
		userTodo := newTestTool("todo")
		a := &Agent{coreTools: []fantasy.AgentTool{newTestTool("read"), userTodo}}
		if got := a.newCoreToolCollisions([]fantasy.AgentTool{userTodo, newTestTool("read")}); len(got) != 0 {
			t.Errorf("expected no names, got %v", got)
		}
	})

	t.Run("names are compared as written", func(t *testing.T) {
		// "bash" is the earlier name of the shell tool, but a user tool with
		// that name is a different tool: the two stay in the tool set.
		a := &Agent{
			coreTools:        []fantasy.AgentTool{newTestTool("shell")},
			builtinCoreNames: builtinNames("shell"),
			extraTools:       []fantasy.AgentTool{newTestTool("bash")},
		}
		if got := a.newCoreToolCollisions(a.extraTools); len(got) != 0 {
			t.Errorf("expected no names, got %v", got)
		}
		if got := len(a.composeAllTools()); got != 2 {
			t.Errorf("expected shell and bash in the tool set, got %d tools", got)
		}
	})
}

// TestNewAgent_CoreToolCollisionScope verifies that NewAgent reports a
// collision only when it built the core tools from the CoreToolList.
func TestNewAgent_CoreToolCollisionScope(t *testing.T) {
	// The test sends no prompt, so a placeholder key is sufficient.
	t.Setenv("OPENAI_API_KEY", "sk-test")
	model := &models.ProviderConfig{ModelString: "openai/gpt-4o-mini"}

	t.Run("built-in core tools", func(t *testing.T) {
		a, err := NewAgent(context.Background(), &AgentConfig{
			ModelConfig:  model,
			CoreToolList: []string{"read", "write"},
			ExtraTools:   []fantasy.AgentTool{newTestTool("read"), newTestTool("todo")},
		})
		if err != nil {
			t.Fatalf("NewAgent: %v", err)
		}
		defer func() { _ = a.Close() }()

		if _, ok := a.warnedCollisions["read"]; !ok || len(a.warnedCollisions) != 1 {
			t.Errorf("expected only read to be reported, got %v", a.warnedCollisions)
		}
	})

	t.Run("core set from the caller", func(t *testing.T) {
		userTodo := newTestTool("todo")
		a, err := NewAgent(context.Background(), &AgentConfig{
			ModelConfig: model,
			CoreTools:   []fantasy.AgentTool{newTestTool("read"), userTodo},
			ExtraTools:  []fantasy.AgentTool{userTodo, newTestTool("read")},
		})
		if err != nil {
			t.Fatalf("NewAgent: %v", err)
		}
		defer func() { _ = a.Close() }()

		if len(a.warnedCollisions) != 0 {
			t.Errorf("expected nothing to be reported, got %v", a.warnedCollisions)
		}
	})
}
