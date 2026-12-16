package tools

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/mark3labs/kit/internal/config"
)

type skillsClient struct {
	lifecycleClient
	entry        mcp.Skill
	lists, reads int
	text         string
}

func (c *skillsClient) ListTools(context.Context, mcp.ListToolsRequest) (*mcp.ListToolsResult, error) {
	panic("skills-only server received tools/list")
}
func (c *skillsClient) ListSkills(context.Context, mcp.ListSkillsRequest) (*mcp.ListSkillsResult, error) {
	c.lists++
	return mcp.NewListSkillsResult([]mcp.Skill{c.entry}, ""), nil
}
func (c *skillsClient) ReadResource(_ context.Context, req mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	c.reads++
	return &mcp.ReadResourceResult{Contents: []mcp.ResourceContents{mcp.TextResourceContents{URI: req.Params.URI, Text: c.text}}}, nil
}
func seedSkills(t *testing.T, m *MCPToolManager) *skillsClient {
	t.Helper()
	const base = "skill://collection/guide/"
	file := func(path, body string) mcp.SkillFile {
		return mcp.SkillFile{URI: base + path, Size: int64(len(body)), Digest: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(body)))}
	}
	c := &skillsClient{entry: mcp.Skill{URI: base + "SKILL.md", Frontmatter: map[string]any{"name": "guide", "description": "Example"}, Resources: mcp.SkillResources{Files: []mcp.SkillFile{file("SKILL.md", "instructions"), file("references/help.md", "help")}}}}
	if err := c.entry.Validate(); err != nil {
		t.Fatal(err)
	}
	init := &mcp.InitializeResult{}
	init.Capabilities.Extensions = map[string]any{mcp.ExtensionSkills: map[string]any{}}
	m.connectionPool.connections["docs"] = &MCPConnection{client: c, serverName: "docs", isHealthy: true, lastUsed: time.Now(), initResult: init}
	return c
}
func TestMCPSkillsLifecycle(t *testing.T) {
	ctx := t.Context()
	m := lifecycleManager(t)
	c := seedSkills(t, m)
	if n, err := m.loadServerTools(ctx, "docs", config.MCPServerConfig{AllowedSkills: []string{"guide"}}); err != nil || n != 0 {
		t.Fatalf("load: %d, %v", n, err)
	}
	got := m.GetSkills()
	if len(got) != 1 || c.reads != 0 {
		t.Fatalf("catalog: %v, reads: %d", got, c.reads)
	}
	s := got[0]
	if s.Name != skillAlias("docs", "guide") || s.MCPServer != "docs" || s.MCPURI != c.entry.URI || s.MCPVersion == "" || s.Path != "" || !s.NoHostIO || !slices.Equal(s.MCPFiles, []string{"references/help.md"}) {
		t.Fatalf("skill: %+v", s)
	}
	s.MCPFiles[0] = "other"
	for _, path := range []string{"other", "../SKILL.md", "/SKILL.md", "references/../SKILL.md", "references%2fhelp.md", s.MCPURI, ""} {
		if _, err := m.ReadSkillFile(ctx, s, path); err == nil {
			t.Errorf("allowed %q", path)
		}
	}
	if c.reads != 0 {
		t.Fatal("invalid path reached server")
	}
	for path, text := range map[string]string{"SKILL.md": "instructions", "references/help.md": "help"} {
		c.text = text
		if data, err := m.ReadSkillFile(ctx, s, path); err != nil || string(data) != text {
			t.Fatalf("read %q: %s %v", path, data, err)
		}
	}
	for _, text := range []string{"helo", "help!"} {
		c.text = text
		if _, err := m.ReadSkillFile(ctx, s, "references/help.md"); err == nil {
			t.Errorf("accepted %q", text)
		}
	}
	if err := m.RemoveServer("docs"); err != nil {
		t.Fatal(err)
	}
	if len(m.GetSkills()) != 0 {
		t.Fatal("stale catalog")
	}
	if _, err := m.ReadSkillFile(ctx, s, "SKILL.md"); err == nil {
		t.Fatal("read after removal")
	}
}
func TestSkillAliasDistinctPairs(t *testing.T) {
	seen := map[string]bool{}
	for _, pair := range [][2]string{{"docs", "guide"}, {"docs!", "guide"}, {"a-b", "c"}, {"a", "b-c"}, {strings.Repeat("長", 65), "guide"}} {
		alias := skillAlias(pair[0], pair[1])
		if seen[alias] || len([]rune(alias)) > 64 {
			t.Fatalf("invalid or duplicate alias %q", alias)
		}
		seen[alias] = true
	}
}

func TestMCPSkillsFilters(t *testing.T) {
	for _, cfg := range []config.MCPServerConfig{{DisableSkills: true}, {AllowedSkills: []string{"other"}}, {ExcludedSkills: []string{"guide"}}} {
		m := lifecycleManager(t)
		c := seedSkills(t, m)
		if _, err := m.loadServerTools(t.Context(), "docs", cfg); err != nil {
			t.Fatal(err)
		}
		if len(m.GetSkills()) != 0 || (c.lists == 0) != cfg.DisableSkills {
			t.Fatalf("filter %+v, calls %d", cfg, c.lists)
		}
	}
}

func TestMCPSkillManifest(t *testing.T) {
	m := lifecycleManager(t)
	c := seedSkills(t, m)
	for _, uri := range []string{"skill://other/guide/help", "skill://collection/guide/../private", "skill://collection/guide/%2e%2e/private", "skill://collection/guide/C:private", c.entry.URI} {
		c.entry.Resources.Files[1].URI = uri
		if catalogSkill("docs", c.entry) != nil {
			t.Errorf("accepted %q", uri)
		}
	}
	c.entry.Resources = mcp.SkillResources{Dynamic: true}
	if _, err := m.loadServerTools(t.Context(), "docs", config.MCPServerConfig{}); err != nil {
		t.Fatal(err)
	}
	s := m.GetSkills()[0]
	if _, err := m.ReadSkillFile(t.Context(), s, "help"); err == nil {
		t.Fatal("dynamic resource accepted")
	}
	c.text = "body"
	if _, err := m.ReadSkillFile(t.Context(), s, "SKILL.md"); err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if len(m.GetSkills()) != 0 {
		t.Fatal("catalog survived close")
	}
}
