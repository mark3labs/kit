package tools

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/mark3labs/kit/internal/config"
	"github.com/mark3labs/kit/internal/skills"
)

// remoteSkill keeps the trusted routing table separate from catalog copies.
type remoteSkill struct {
	skill skills.Skill
	files map[string]mcp.SkillFile
}

func (c *MCPConnection) supportsSkills() bool {
	init := c.InitializeResult()
	if init == nil {
		return false
	}
	_, ok := init.Capabilities.Extensions[mcp.ExtensionSkills]
	return ok
}

func (c *MCPConnection) skillsOnly() bool {
	return c.supportsSkills() && c.InitializeResult().Capabilities.Tools == nil
}

type skillLister interface {
	ListSkills(context.Context, mcp.ListSkillsRequest) (*mcp.ListSkillsResult, error)
}

func discoverSkills(ctx context.Context, server string, cfg config.MCPServerConfig, conn *MCPConnection) (map[string]*remoteSkill, error) {
	if cfg.DisableSkills || !conn.supportsSkills() {
		return nil, nil
	}
	c, ok := conn.client.(skillLister)
	if !ok {
		return nil, fmt.Errorf("client does not support skills/list")
	}
	list, err := c.ListSkills(ctx, mcp.ListSkillsRequest{})
	if err != nil {
		return nil, fmt.Errorf("skills/list: %w", err)
	}
	result := make(map[string]*remoteSkill)
	for _, entry := range list.Skills {
		name := entry.Name()
		if (len(cfg.AllowedSkills) > 0 && !slices.Contains(cfg.AllowedSkills, name)) || slices.Contains(cfg.ExcludedSkills, name) {
			continue
		}
		r := catalogSkill(server, entry)
		if r != nil {
			if _, exists := result[r.skill.Name]; !exists {
				result[r.skill.Name] = r
			}
		}
	}
	return result, nil
}

// Keep the public alias within the skill name limit. Preserve a hash when
// truncation is necessary so long names stay distinct.
func skillAlias(server, name string) string {
	prefix := strings.Join(strings.FieldsFunc(strings.ToLower(server), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }), "-")
	if prefix == "" {
		prefix = "mcp"
	}
	alias := []rune(prefix + "-" + name)
	if len(alias) <= 64 {
		return string(alias)
	}
	digest := sha256.Sum256([]byte(string(alias)))
	return fmt.Sprintf("%s-%x", strings.TrimRight(string(alias[:51]), "-"), digest[:6])
}

const maxSkillFileSize = 1 << 20

func catalogSkill(server string, entry mcp.Skill) *remoteSkill {
	if entry.Validate() != nil {
		return nil
	}
	root, err := url.Parse(entry.URI)
	if err != nil || !strings.HasSuffix(root.Path, "/SKILL.md") {
		return nil
	}
	prefix := strings.TrimSuffix(root.Path, "SKILL.md")
	version, err := json.Marshal(entry)
	if err != nil {
		return nil
	}
	r := &remoteSkill{
		skill: skills.Skill{
			Name:        skillAlias(server, entry.Name()),
			Description: entry.Description(),
			MCPServer:   server,
			MCPURI:      entry.URI,
			MCPVersion:  fmt.Sprintf("%x-%s", sha256.Sum256(version), rand.Text()),
			NoHostIO:    true,
		},
		files: make(map[string]mcp.SkillFile),
	}
	fm := entry.Frontmatter
	r.skill.DisableModelInvocation, _ = fm["disable-model-invocation"].(bool)
	r.skill.License, _ = fm["license"].(string)
	r.skill.Compatibility, _ = fm["compatibility"].(string)
	r.skill.AllowedTools, _ = fm["allowed-tools"].(string)
	if md, ok := fm["metadata"].(map[string]any); ok {
		r.skill.Metadata = make(map[string]string)
		for k, v := range md {
			if value, ok := v.(string); ok {
				r.skill.Metadata[k] = value
			}
		}
	}
	// Dynamic entries have no integrity metadata or supporting file allowlist.
	if entry.Resources.Dynamic {
		r.files["SKILL.md"] = mcp.SkillFile{URI: entry.URI}
		return r
	}
	for _, file := range entry.Resources.Files {
		u, err := url.Parse(file.URI)
		if err != nil || u.Host != root.Host || u.Scheme != root.Scheme || !strings.HasPrefix(u.Path, prefix) {
			return nil
		}
		path := strings.TrimPrefix(u.Path, prefix)
		if !fs.ValidPath(path) || path == "." || strings.ContainsAny(path, "\\:%?#") || strings.IndexFunc(path, unicode.IsControl) >= 0 {
			return nil
		}
		if _, exists := r.files[path]; exists {
			return nil
		}
		r.files[path] = file
		if path != "SKILL.md" {
			r.skill.MCPFiles = append(r.skill.MCPFiles, path)
		}
	}
	if f := r.files["SKILL.md"]; f.URI != entry.URI || f.Size > maxSkillFileSize {
		return nil
	}
	slices.Sort(r.skill.MCPFiles)
	return r
}

// GetSkills returns a stable snapshot without fetching any file contents.
func (m *MCPToolManager) GetSkills() []*skills.Skill {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*skills.Skill, 0, len(m.skills))
	for _, name := range slices.Sorted(maps.Keys(m.skills)) {
		out = append(out, skills.Clone(&m.skills[name].skill))
	}
	return out
}

// ReadSkillFile reads only an exact path from the current discovery snapshot.
func (m *MCPToolManager) ReadSkillFile(ctx context.Context, s *skills.Skill, path string) ([]byte, error) {
	if s == nil {
		return nil, fmt.Errorf("missing MCP skill")
	}
	m.mu.Lock()
	entry := m.skills[s.Name]
	pool := m.connectionPool
	m.mu.Unlock()
	if entry == nil || entry.skill.MCPServer != s.MCPServer || entry.skill.MCPURI != s.MCPURI || entry.skill.MCPVersion != s.MCPVersion {
		return nil, fmt.Errorf("unknown or stale MCP skill %q", s.Name)
	}
	f, ok := entry.files[path]
	if !ok {
		return nil, fmt.Errorf("unlisted skill file %q", path)
	}
	if f.Size > maxSkillFileSize {
		return nil, fmt.Errorf("skill file %q exceeds size limit", path)
	}
	c, ok := pool.GetClients()[entry.skill.MCPServer]
	if !ok {
		return nil, fmt.Errorf("MCP server %q not found", entry.skill.MCPServer)
	}
	req := mcp.ReadResourceRequest{}
	req.Params.URI = f.URI
	res, err := c.ReadResource(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("read skill file %q: %w", path, err)
	}
	if res == nil || len(res.Contents) != 1 {
		return nil, fmt.Errorf("expected one resource for %q", path)
	}
	content, err := decodeResource(f.URI, res.Contents[0])
	if err != nil {
		return nil, err
	}
	if content.URI != f.URI {
		return nil, fmt.Errorf("unexpected resource URI for %q", path)
	}
	data := content.BlobData
	if !content.IsBlob {
		data = []byte(content.Text)
	}
	if len(data) > maxSkillFileSize {
		return nil, fmt.Errorf("skill file %q exceeds size limit", path)
	}
	if f.Digest != "" {
		if int64(len(data)) != f.Size {
			return nil, fmt.Errorf("size mismatch for %q", path)
		}
		if fmt.Sprintf("sha256:%x", sha256.Sum256(data)) != f.Digest {
			return nil, fmt.Errorf("digest mismatch for %q", path)
		}
	}
	m.mu.Lock()
	current := m.skills[entry.skill.Name] == entry
	m.mu.Unlock()
	if !current {
		return nil, fmt.Errorf("skill %q changed during read", entry.skill.Name)
	}
	return data, nil
}
