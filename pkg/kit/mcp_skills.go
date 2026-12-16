package kit

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"

	"github.com/mark3labs/kit/internal/config"
	"github.com/mark3labs/kit/internal/skills"
)

func withoutRemoteSkills(cfg *config.Config) *config.Config {
	copyConfig := *cfg
	copyConfig.MCPServers = maps.Clone(cfg.MCPServers)
	for name, s := range copyConfig.MCPServers {
		s.DisableSkills = true
		copyConfig.MCPServers[name] = s
	}
	return &copyConfig
}

// catalogueLocked keeps local registrations authoritative, including when a
// local skill is added after discovery. Caller holds runtimeMu.
func (m *Kit) catalogueLocked() []*Skill {
	out := slices.Clone(m.skills)
	if len(m.remoteSkills) == 0 {
		return out
	}
	seen := make(map[string]bool, len(out))
	for _, s := range out {
		seen[s.Name] = true
	}
	for _, s := range m.remoteSkills {
		if !seen[s.Name] {
			out = append(out, s)
			seen[s.Name] = true
		}
	}
	return out
}

// Publish the discovery snapshot and the prompt together, just like SetSkills.
func (m *Kit) refreshRemoteSkills() {
	if m.noRemoteSkills {
		return
	}
	m.catalogueMu.Lock()
	defer m.catalogueMu.Unlock()
	mgr, err := m.mcpToolManager()
	if err != nil {
		return
	}
	remote := mgr.GetSkills()
	m.runtimeMu.Lock()
	if len(remote) == 0 && len(m.remoteSkills) == 0 {
		m.runtimeMu.Unlock()
		return
	}
	active := make(map[string]string)
	for _, s := range remote {
		if disabled, ok := m.remoteDisabled[s.Name]; ok {
			s.DisableModelInvocation = disabled
		}
		if version, ok := m.remoteActive[s.Name]; ok && version == s.MCPVersion {
			active[s.Name] = version
		}
	}
	m.remoteActive = active
	m.remoteSkills = remote
	m.runtimeMu.Unlock()
	m.applyComposedSystemPrompt()
}

func (m *Kit) findSkill(name string) *Skill {
	for _, s := range m.GetSkills() {
		if s.Name == name {
			return s
		}
	}
	return nil
}

// ResolveSkill loads a registered skill by its catalogue name. It verifies
// remote instructions and enables access to their declared supporting files.
func (m *Kit) ResolveSkill(ctx context.Context, name string) (*Skill, error) {
	s := m.findSkill(name)
	if s == nil {
		return nil, fmt.Errorf("unknown skill %q", name)
	}
	return m.resolveSkill(ctx, s)
}

func (m *Kit) resolveSkill(ctx context.Context, s *Skill) (*Skill, error) {
	if !s.IsRemote() {
		if s.NoHostIO || s.Path == "" {
			return skills.Clone(s), nil
		}
		return skills.LoadSkill(s.Path)
	}
	mgr, err := m.mcpToolManager()
	if err != nil {
		return nil, err
	}
	data, err := mgr.ReadSkillFile(ctx, s, "SKILL.md")
	if err != nil {
		return nil, err
	}
	// Compare the original name and invocation policy, not the Kit prefix
	// or a user override of the invocation policy.
	var original *Skill
	for _, entry := range mgr.GetSkills() {
		if entry.Name == s.Name && entry.MCPVersion == s.MCPVersion && entry.MCPURI == s.MCPURI && entry.MCPServer == s.MCPServer {
			original = entry
			break
		}
	}
	if original == nil {
		return nil, fmt.Errorf("skill %q changed during activation", s.Name)
	}
	uri, err := url.Parse(s.MCPURI)
	if err != nil {
		return nil, fmt.Errorf("parse skill URI: %w", err)
	}
	original.Name = path.Base(path.Dir(uri.Path))
	if original.Name == "/" {
		original.Name = uri.Host
	}
	loaded, err := skills.ParseRemoteSkill(original, data)
	if err != nil {
		return nil, err
	}
	loaded.Name = s.Name
	loaded.DisableModelInvocation = s.DisableModelInvocation
	m.runtimeMu.Lock()
	defer m.runtimeMu.Unlock()
	for _, entry := range m.catalogueLocked() {
		if entry.Name == s.Name && entry.MCPVersion == s.MCPVersion && entry.MCPServer == s.MCPServer && entry.MCPURI == s.MCPURI && entry.DisableModelInvocation == s.DisableModelInvocation {
			m.remoteActive[s.Name] = s.MCPVersion
			return loaded, nil
		}
	}
	return nil, fmt.Errorf("skill %q changed during activation", s.Name)
}

// ReadSkillResource reads a listed supporting file. Remote skills must first
// be activated through ResolveSkill, a slash command, or the activation tool.
func (m *Kit) ReadSkillResource(ctx context.Context, name, file string) ([]byte, error) {
	s := m.findSkill(name)
	if s == nil {
		return nil, fmt.Errorf("unknown skill %q", name)
	}
	if s.IsRemote() {
		return m.readRemoteResource(ctx, s, file)
	}
	if !slices.Contains(s.Resources(), file) {
		return nil, fmt.Errorf("unknown resource %q", file)
	}
	root, err := os.OpenRoot(s.BaseDir())
	if err != nil {
		return nil, fmt.Errorf("open skill directory: %w", err)
	}
	data, readErr := root.ReadFile(filepath.FromSlash(file))
	closeErr := root.Close()
	if readErr != nil {
		return nil, fmt.Errorf("read skill resource: %w", readErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close skill directory: %w", closeErr)
	}
	return data, nil
}

func (m *Kit) readRemoteResource(ctx context.Context, s *Skill, file string) ([]byte, error) {
	m.runtimeMu.RLock()
	version, active := m.remoteActive[s.Name]
	m.runtimeMu.RUnlock()
	if !active || version != s.MCPVersion || !slices.Contains(s.MCPFiles, file) {
		return nil, fmt.Errorf("resource %q not available for skill %q", file, s.Name)
	}
	mgr, err := m.mcpToolManager()
	if err != nil {
		return nil, err
	}
	return mgr.ReadSkillFile(ctx, s, file)
}
