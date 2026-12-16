package skills

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"unicode/utf8"
)

// IsRemote reports whether the skill comes from MCP.
func (s *Skill) IsRemote() bool { return s.MCPServer != "" || s.MCPURI != "" }

// ParseRemoteSkill checks SKILL.md against discovery without deriving a name
// from a local filename. Only discovery can set the resource identity.
func ParseRemoteSkill(s *Skill, data []byte) (*Skill, error) {
	if s == nil || !s.IsRemote() {
		return nil, errors.New("missing MCP skill discovery data")
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil, errors.New("remote SKILL.md is not text")
	}
	parsed, err := parseSkill(data, "", "")
	if err != nil {
		return nil, fmt.Errorf("parse remote SKILL.md: %w", err)
	}
	if hasError(parsed.Validate()) || parsed.Name != s.Name || parsed.Description != s.Description || parsed.DisableModelInvocation != s.DisableModelInvocation ||
		parsed.Compatibility != s.Compatibility || parsed.License != s.License || parsed.AllowedTools != s.AllowedTools || !maps.Equal(parsed.Metadata, s.Metadata) {
		return nil, fmt.Errorf("SKILL.md metadata does not match discovery for %q", s.Name)
	}
	parsed.NoHostIO = true
	parsed.MCPServer, parsed.MCPURI, parsed.MCPVersion = s.MCPServer, s.MCPURI, s.MCPVersion
	parsed.MCPFiles = append([]string(nil), s.MCPFiles...)
	return parsed, nil
}
