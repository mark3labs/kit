// Package skilltool provides snapshot-backed skill activation.
package skilltool

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"charm.land/fantasy"

	"github.com/mark3labs/kit/internal/skills"
)

type SkillProvider func() []*skills.Skill

type activationState struct {
	mu        sync.Mutex
	activated map[string][32]byte
}

type activateSkillTool struct {
	info            fantasy.ToolInfo
	provider        SkillProvider
	providerOptions fantasy.ProviderOptions
	state           *activationState
	selected        map[string]*skills.Skill
	keepEmpty       bool
	resolve         func(context.Context, *skills.Skill) (*skills.Skill, error)
	read            func(context.Context, *skills.Skill, string) ([]byte, error)
	resource        bool
}

func (t *activateSkillTool) Info() fantasy.ToolInfo                   { return t.info }
func (t *activateSkillTool) ProviderOptions() fantasy.ProviderOptions { return t.providerOptions }
func (t *activateSkillTool) SetProviderOptions(opts fantasy.ProviderOptions) {
	t.providerOptions = opts
}

// New retains activation state even when the catalogue is empty. The agent
// calls Snapshot before wrapping tools for each model request.
func New(_ []string, provider SkillProvider, keepEmpty ...bool) fantasy.AgentTool {
	return NewRemote(provider, nil, nil, len(keepEmpty) > 0 && keepEmpty[0])
}

// NewRemote adds lazy MCP resolution to the activation tool.
func NewRemote(provider SkillProvider, resolve func(context.Context, *skills.Skill) (*skills.Skill, error), read func(context.Context, *skills.Skill, string) ([]byte, error), keepEmpty bool) fantasy.AgentTool {
	if provider == nil {
		return nil
	}
	return &activateSkillTool{info: fantasy.ToolInfo{Name: "activate_skill"}, provider: provider, resolve: resolve, read: read, keepEmpty: keepEmpty, state: &activationState{activated: make(map[string][32]byte)}}
}

// NewResourceTool reads listed MCP files. The callback checks activation.
func NewResourceTool(provider SkillProvider, read func(context.Context, *skills.Skill, string) ([]byte, error)) fantasy.AgentTool {
	if provider == nil || read == nil {
		return nil
	}
	return &activateSkillTool{info: fantasy.ToolInfo{Name: "read_skill_resource"}, provider: provider, read: read, resource: true}
}

// Snapshot returns an immutable definition. If no names are eligible it
// returns nil unless keepEmpty was enabled; the empty definition has no enum.
func (t *activateSkillTool) Snapshot() fantasy.AgentTool {
	selected := make(map[string]*skills.Skill)
	for _, s := range t.provider() {
		if s != nil && t.eligible(s) {
			selected[s.Name] = skills.Clone(s)
		}
	}
	if len(selected) == 0 && !t.keepEmpty {
		return nil
	}
	names := make([]string, 0, len(selected))
	for name := range selected {
		names = append(names, name)
	}
	sort.Strings(names)
	enum := make([]any, len(names))
	for i, name := range names {
		enum[i] = name
	}
	parameter := map[string]any{"type": "string", "description": "The exact name of the skill to activate."}
	if len(enum) > 0 {
		parameter["enum"] = enum
	}
	snapshot := *t
	snapshot.selected = selected
	snapshot.info = fantasy.ToolInfo{Name: "activate_skill", Description: "Activate a skill listed in <available_skills> to load its full instructions and bundled resource list.", Parameters: map[string]any{"name": parameter}, Required: []string{"name"}}
	if t.resource {
		parameter["description"] = "The exact name of the activated MCP skill."
		snapshot.info = fantasy.ToolInfo{Name: "read_skill_resource", Description: "Read a listed text file from an activated MCP skill.", Parameters: map[string]any{"name": parameter, "path": map[string]any{"type": "string", "description": "Relative path from <skill_resources>."}}, Required: []string{"name", "path"}}
	}
	return &snapshot
}

func (t *activateSkillTool) eligible(s *skills.Skill) bool {
	if t.resource {
		return s.IsRemote() && len(s.MCPFiles) > 0
	}
	return !s.DisableModelInvocation
}

func fingerprint(s *skills.Skill) [32]byte {
	b, _ := json.Marshal(s)
	return sha256.Sum256(b)
}

func (t *activateSkillTool) Run(ctx context.Context, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
	if err := ctx.Err(); err != nil {
		return fantasy.ToolResponse{}, err
	}
	var args struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(call.Input), &args); err != nil {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("invalid arguments: %v", err)), nil
	}
	name := strings.TrimSpace(args.Name)
	if name == "" {
		return fantasy.NewTextErrorResponse("name is required"), nil
	}
	if t.selected == nil {
		snapshot := t.Snapshot()
		if snapshot == nil {
			return fantasy.NewTextErrorResponse(fmt.Sprintf("unknown skill %q", name)), nil
		}
		return snapshot.Run(ctx, call)
	}
	selected := t.selected[name]
	var current *skills.Skill
	for _, s := range t.provider() {
		if s != nil && s.Name == name && t.eligible(s) {
			current = s
			break
		}
	}
	if current == nil || selected == nil {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("unknown skill %q; prepare a fresh request", name)), nil
	}
	version := fingerprint(selected)
	if fingerprint(current) != version {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("skill %q changed; prepare a fresh request", name)), nil
	}
	if err := ctx.Err(); err != nil {
		return fantasy.ToolResponse{}, err
	}
	if t.resource {
		return t.readResource(ctx, selected, args.Path)
	}
	t.state.mu.Lock()
	alreadyActive := t.state.activated[name] == version
	t.state.mu.Unlock()
	if alreadyActive {
		return fantasy.NewTextResponse(fmt.Sprintf("Skill %q was already loaded earlier in this session.", name)), nil
	}
	// Workspace content is authoritative. Ordinary file-backed skills keep
	// the historical activation-time reread, without changing the registered
	// catalogue or the version selected for workspace entries.
	activation := selected
	if selected.IsRemote() {
		if t.resolve == nil {
			return fantasy.NewTextErrorResponse("MCP skill resolver unavailable"), nil
		}
		loaded, err := t.resolve(ctx, skills.Clone(selected))
		if ctx.Err() != nil {
			return fantasy.ToolResponse{}, ctx.Err()
		}
		if err != nil {
			return fantasy.NewTextErrorResponse(fmt.Sprintf("failed to load skill %q: %v", name, err)), nil
		}
		if loaded == nil || loaded.DisableModelInvocation {
			return fantasy.NewTextErrorResponse("MCP skill unavailable"), nil
		}
		activation = skills.Clone(selected)
		activation.Content = loaded.Content
	} else if !selected.NoHostIO && selected.Path != "" {
		loaded, err := skills.LoadSkill(selected.Path)
		if err != nil {
			return fantasy.NewTextErrorResponse(fmt.Sprintf("failed to load skill %q: %v", name, err)), nil
		}
		activation = loaded
	}
	content := skills.FormatActivation(activation)
	if err := ctx.Err(); err != nil {
		return fantasy.ToolResponse{}, err
	}
	t.state.mu.Lock()
	defer t.state.mu.Unlock()
	if t.state.activated[name] == version {
		return fantasy.NewTextResponse(fmt.Sprintf("Skill %q was already loaded earlier in this session.", name)), nil
	}
	t.state.activated[name] = version
	return fantasy.NewTextResponse(content), nil
}

func (t *activateSkillTool) readResource(ctx context.Context, s *skills.Skill, path string) (fantasy.ToolResponse, error) {
	if !fs.ValidPath(path) || path == "." || path == "SKILL.md" || strings.ContainsAny(path, "\\:\x00") || !slices.Contains(s.MCPFiles, path) {
		return fantasy.NewTextErrorResponse("path must be a listed relative skill resource"), nil
	}
	data, err := t.read(ctx, skills.Clone(s), path)
	if ctx.Err() != nil {
		return fantasy.ToolResponse{}, ctx.Err()
	}
	if err != nil {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("read skill resource: %v", err)), nil
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return fantasy.NewTextErrorResponse("skill resource is not text"), nil
	}
	return fantasy.NewTextResponse(string(data)), nil
}
