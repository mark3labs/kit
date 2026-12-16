package kit

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
)

func TestMCPSkillLifecycle(t *testing.T) {
	for _, root := range []string{"skill://review/", "skill://example/review/"} {
		t.Run(root, func(t *testing.T) { testMCPSkillLifecycle(t, root) })
	}
}

func TestIndependentSkillOverrides(t *testing.T) {
	for _, name := range []string{"activate_skill", "read_skill_resource"} {
		override := NewTool(name, "override", func(context.Context, struct{}) (ToolOutput, error) { return ToolOutput{}, nil })
		got := withSkillTool([]Tool{override}, nil, func() *Kit { return nil }, false, true)
		if len(got) != 2 || got[0] != override || got[1].Info().Name == name {
			t.Fatalf("wrong tools for %s: %v", name, got)
		}
	}
}

func testMCPSkillLifecycle(t *testing.T, root string) {
	const body = "---\nname: review\ndescription: Review changes\n---\nCheck tests first."
	const file = "references/check.md"
	contents := map[string]string{root + "SKILL.md": body, root + file: "Run the suite."}
	entry := mcp.Skill{URI: root + "SKILL.md", Frontmatter: map[string]any{"name": "review", "description": "Review changes"}}
	for uri, data := range contents {
		entry.Resources.Files = append(entry.Resources.Files, mcp.SkillFile{URI: uri, Size: int64(len(data)), Digest: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(data)))})
	}
	if err := entry.Validate(); err != nil {
		t.Fatal(err)
	}
	var reads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			ID     json.RawMessage
			Method string
			Params struct{ URI string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if len(req.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any = map[string]any{}
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{"extensions": map[string]any{mcp.ExtensionSkills: map[string]any{}}, "resources": map[string]any{}}, "serverInfo": map[string]string{"name": "docs", "version": "1"}}
		case "skills/list":
			result = map[string]any{"skills": []mcp.Skill{entry}}
		case "resources/list":
			result = map[string]any{"resources": []any{}}
		case "prompts/list":
			result = map[string]any{"prompts": []any{}}
		case "resources/read":
			reads.Add(1)
			result = map[string]any{"contents": []any{map[string]string{"uri": req.Params.URI, "text": contents[req.Params.URI]}}}
		case "tools/list":
			t.Error("unexpected tools/list")
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	cfg := MCPServerConfig{Type: "remote", URL: server.URL, NoOAuth: true}
	ctx := t.Context()
	host, err := NewAgent(ctx, Isolated(), WithModel("offline/test"), WithSkills(t.TempDir()), func(o *Options) {
		o.MCPConfig = &Config{MCPServers: map[string]MCPServerConfig{"docs": cfg}}
		o.Providers = map[string]ProviderFactory{"offline": func(context.Context, *ProviderConfig, string) (*ProviderResult, error) {
			return &ProviderResult{Model: &echoModel{provider: "offline", model: "test"}}, nil
		}}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := host.Close(); err != nil {
			t.Errorf("close host: %v", err)
		}
	}()
	if err := host.WaitForMCPTools(); err != nil {
		t.Fatal(err)
	}
	const name = "docs-review-8a631612e0fb"
	if !strings.Contains(host.GetSystemPrompt(), name) || reads.Load() != 0 {
		t.Fatalf("discovery: %v, reads: %d", host.GetSkills(), reads.Load())
	}
	if _, err := host.ReadSkillResource(ctx, name, file); err == nil {
		t.Fatal("read before activation")
	}
	if !host.DisableSkill(name) || strings.Contains(host.GetSystemPrompt(), name) {
		t.Fatal("disable")
	}
	expanded, err := host.expandSkillCommand(ctx, "/"+name+" main")
	if err != nil || !strings.Contains(expanded, "Check tests first.") || !strings.HasSuffix(expanded, "main") {
		t.Fatalf("slash command: %s %v", expanded, err)
	}
	data, err := host.ReadSkillResource(ctx, name, file)
	if err != nil || string(data) != contents[root+file] {
		t.Fatalf("resource: %s %v", data, err)
	}
	if !host.EnableSkill(name) {
		t.Fatal("enable")
	}
	if err := host.RemoveMCPServer("docs"); err != nil {
		t.Fatal(err)
	}
	if host.findSkill(name) != nil || strings.Contains(host.GetSystemPrompt(), name) {
		t.Fatal("stale catalogue")
	}
	if _, err := host.AddMCPServer(ctx, "docs", cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := host.ReadSkillResource(ctx, name, file); err == nil {
		t.Fatal("stale activation")
	}
	if _, err := host.ResolveSkill(ctx, name); err != nil {
		t.Fatal(err)
	}
}
