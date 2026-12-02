package agent

import (
	"context"
	"testing"

	"charm.land/fantasy"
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

// TestComposeAllTools_UserToolOverridesCoreTool verifies the core tool precedence rule:
// when a built-in core tool is enabled, it takes precedence over an extra tool with the
// same name (the user tool is ignored). When the core tool is disabled (not in coreTools),
// the user tool is used.
func TestComposeAllTools_UserToolOverridesCoreTool(t *testing.T) {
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

func TestWarnCoreToolCollisions(t *testing.T) {
	// Should not panic on empty lists
	warnCoreToolCollisions(nil, nil)

	// Collides with enabled core tool (e.g. read)
	warnCoreToolCollisions([]fantasy.AgentTool{newTestTool("read")}, []fantasy.AgentTool{newTestTool("read")})

	// Does not collide when core tool is not enabled
	warnCoreToolCollisions([]fantasy.AgentTool{newTestTool("write")}, []fantasy.AgentTool{newTestTool("read")})

	// Non-core tool collision (e.g. extension loaded twice in subagent) does not warn
	warnCoreToolCollisions([]fantasy.AgentTool{newTestTool("my_custom_ext")}, []fantasy.AgentTool{newTestTool("my_custom_ext")})
}
