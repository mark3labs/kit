package skilltool

import (
	"context"
	"errors"
	"strings"
	"testing"

	"charm.land/fantasy"

	"github.com/mark3labs/kit/internal/skills"
)

func TestRemoteSkillTools(t *testing.T) {
	s := &skills.Skill{Name: "docs-guide", MCPServer: "docs", MCPVersion: "1", NoHostIO: true, MCPFiles: []string{"ref.md", "../bad", "SKILL.md"}}
	provider := func() []*skills.Skill { return []*skills.Skill{s} }
	active := false
	resolve := func(_ context.Context, selected *skills.Skill) (*skills.Skill, error) {
		active = true
		selected.Content = "Instructions"
		return selected, nil
	}
	reads := 0
	read := func(_ context.Context, _ *skills.Skill, path string) ([]byte, error) {
		reads++
		if !active {
			return nil, errors.New("not active")
		}
		return []byte("text:" + path), nil
	}
	tool := NewRemote(provider, resolve, read, false)
	resources := NewResourceTool(provider, read).(*activateSkillTool).Snapshot()
	run := func(tool fantasy.AgentTool, input, want string) {
		t.Helper()
		r, err := tool.Run(t.Context(), fantasy.ToolCall{Input: input})
		if err != nil || !strings.Contains(r.Content, want) {
			t.Fatalf("expected %q, got %q, %v", want, r.Content, err)
		}
	}
	const activate = `{"name":"docs-guide"}`
	const resource = `{"name":"docs-guide","path":"ref.md"}`
	run(resources, resource, "not active")
	run(tool, activate, "Instructions")
	run(tool, activate, "already loaded")
	run(resources, resource, "text:ref.md")
	for _, path := range []string{"../bad", "SKILL.md", "missing"} {
		run(resources, strings.Replace(resource, "ref.md", path, 1), "listed")
	}
	s.DisableModelInvocation = true
	if tool.(*activateSkillTool).Snapshot() != nil {
		t.Fatal("disabled activation exposed")
	}
	run(NewResourceTool(provider, read), resource, "text:ref.md")
	s.DisableModelInvocation = false
	s.MCPVersion = "2"
	run(resources, resource, "fresh request")
	run(tool, activate, "Instructions")
	if reads != 3 || s.Content != "" {
		t.Fatalf("reads=%d, content=%s", reads, s.Content)
	}
}
