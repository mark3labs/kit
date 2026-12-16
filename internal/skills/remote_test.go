package skills

import (
	"strings"
	"testing"
)

func TestRemoteDiscoveryAndActivation(t *testing.T) {
	s := &Skill{Name: "guide", Description: "Help", MCPServer: "docs&more", MCPURI: "skill://docs/guide/SKILL.md", MCPVersion: "v1", MCPFiles: []string{"refs/a.md"}}
	const doc = "---\nname: guide\ndescription: Help\n---\nInstructions"
	for _, bad := range []string{"no header", strings.Replace(doc, "guide", "other", 1), strings.Replace(doc, "Help", "Other", 1), strings.Replace(doc, "Help", "Help\ndisable-model-invocation: true", 1), strings.Replace(doc, "Help", "Help\nmetadata: {x: y}", 1)} {
		if _, err := ParseRemoteSkill(s, []byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	loaded, err := ParseRemoteSkill(s, []byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.NoHostIO || loaded.Path != "" || loaded.Content != "Instructions" || loaded.MCPVersion != "v1" || loaded.MCPURI != s.MCPURI {
		t.Fatalf("loaded: %+v", loaded)
	}
	s.MCPFiles[0] = "changed"
	prompt := FormatForPrompt([]*Skill{loaded})
	if strings.Contains(prompt, "Instructions") || strings.Contains(prompt, "<location>") || !strings.Contains(prompt, "activate_skill") || !strings.Contains(prompt, "docs&amp;more") {
		t.Fatal(prompt)
	}
	activation := FormatActivation(loaded)
	if !strings.Contains(activation, "read_skill_resource") || !strings.Contains(activation, "refs/a.md") || !strings.Contains(activation, "Instructions") {
		t.Fatal(activation)
	}
}
