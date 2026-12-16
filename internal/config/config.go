package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"
)

// MCPServerConfig represents configuration for an MCP server, supporting both
// local (stdio) and remote (StreamableHTTP/SSE) server types.
// It maintains backward compatibility with legacy configuration formats.
type MCPServerConfig struct {
	Type           string            `json:"type"`
	Command        []string          `json:"command,omitempty"`
	Environment    map[string]string `json:"environment,omitempty"`
	URL            string            `json:"url,omitempty"`
	AllowedTools   []string          `json:"allowedTools,omitempty" yaml:"allowedTools,omitempty"`
	ExcludedTools  []string          `json:"excludedTools,omitempty" yaml:"excludedTools,omitempty"`
	DisableSkills  bool              `json:"disableSkills,omitempty" yaml:"disableSkills,omitempty"`
	AllowedSkills  []string          `json:"allowedSkills,omitempty" yaml:"allowedSkills,omitempty"`
	ExcludedSkills []string          `json:"excludedSkills,omitempty" yaml:"excludedSkills,omitempty"`

	// OAuth configuration for remote servers that don't support dynamic
	// client registration (e.g. GitHub). When OAuthClientID is set, it is
	// passed directly to the transport's OAuthConfig instead of relying on
	// dynamic registration.
	OAuthClientID     string   `json:"oauthClientId,omitempty" yaml:"oauthClientId,omitempty"`
	OAuthClientSecret string   `json:"oauthClientSecret,omitempty" yaml:"oauthClientSecret,omitempty"`
	OAuthScopes       []string `json:"oauthScopes,omitempty" yaml:"oauthScopes,omitempty"`

	// NoOAuth disables OAuth transport configuration for this server, even
	// when the connection pool has an auth handler. Use this for public MCP
	// servers (e.g. PubMed) that don't require authentication. Without this
	// flag, the pool would attach OAuth transport to every remote server,
	// causing proactive dynamic-client-registration attempts that fail on
	// servers that don't support it.
	NoOAuth bool `json:"noOAuth,omitempty" yaml:"noOAuth,omitempty"`

	// TasksMode controls when this server's tools/call requests are augmented
	// with MCP task metadata (turning a synchronous call into an asynchronous,
	// pollable job — see https://modelcontextprotocol.io/specification/2025-11-25/basic/utilities/tasks).
	//
	// Valid values:
	//   - "" or "auto": (default) augment requests with task metadata only
	//     when the server advertises tasks/toolCalls capability during initialize.
	//   - "never":      never augment — every tool call is synchronous, regardless
	//     of server capability.
	//   - "always":     always augment, even when the server didn't advertise
	//     task support. The server may still respond synchronously; this just
	//     opts in unconditionally on the client side.
	//
	// In all modes, when the server returns a CreateTaskResult the client polls
	// tasks/get / tasks/result until the task reaches a terminal state.
	TasksMode string `json:"tasksMode,omitempty" yaml:"tasksMode,omitempty"`

	// InProcessServer holds a live *server.MCPServer for in-process transport.
	// When set (and Type is "inprocess"), the connection pool creates an
	// in-process client instead of spawning a subprocess or making HTTP calls.
	// This field is never serialized — it is only used programmatically via the SDK.
	InProcessServer any `json:"-" yaml:"-"`

	// Legacy fields for backward compatibility
	Transport string         `json:"transport,omitempty"`
	Args      []string       `json:"args,omitempty"`
	Env       map[string]any `json:"env,omitempty"`
	Headers   []string       `json:"headers,omitempty"`
}

// UnmarshalJSON handles both new and legacy config formats for backward compatibility.
// New format uses "type" field with "local", "remote", or "builtin" values.
// Legacy format uses "transport", "command", "args", and "env" fields.
func (s *MCPServerConfig) UnmarshalJSON(data []byte) error {
	// First try to unmarshal as the new format
	type newFormat struct {
		Type              string            `json:"type"`
		Command           []string          `json:"command,omitempty"`
		Environment       map[string]string `json:"environment,omitempty"`
		URL               string            `json:"url,omitempty"`
		Headers           []string          `json:"headers,omitempty"`
		AllowedTools      []string          `json:"allowedTools,omitempty" yaml:"allowedTools,omitempty"`
		ExcludedTools     []string          `json:"excludedTools,omitempty" yaml:"excludedTools,omitempty"`
		DisableSkills     bool              `json:"disableSkills,omitempty" yaml:"disableSkills,omitempty"`
		AllowedSkills     []string          `json:"allowedSkills,omitempty" yaml:"allowedSkills,omitempty"`
		ExcludedSkills    []string          `json:"excludedSkills,omitempty" yaml:"excludedSkills,omitempty"`
		OAuthClientID     string            `json:"oauthClientId,omitempty" yaml:"oauthClientId,omitempty"`
		OAuthClientSecret string            `json:"oauthClientSecret,omitempty" yaml:"oauthClientSecret,omitempty"`
		OAuthScopes       []string          `json:"oauthScopes,omitempty" yaml:"oauthScopes,omitempty"`
		NoOAuth           bool              `json:"noOAuth,omitempty" yaml:"noOAuth,omitempty"`
		TasksMode         string            `json:"tasksMode,omitempty" yaml:"tasksMode,omitempty"`
	}

	// Also try legacy format
	type legacyFormat struct {
		Transport      string         `json:"transport,omitempty"`
		Command        string         `json:"command,omitempty"`
		Args           []string       `json:"args,omitempty"`
		Env            map[string]any `json:"env,omitempty"`
		URL            string         `json:"url,omitempty"`
		Headers        []string       `json:"headers,omitempty"`
		AllowedTools   []string       `json:"allowedTools,omitempty" yaml:"allowedTools,omitempty"`
		ExcludedTools  []string       `json:"excludedTools,omitempty" yaml:"excludedTools,omitempty"`
		DisableSkills  bool           `json:"disableSkills,omitempty" yaml:"disableSkills,omitempty"`
		AllowedSkills  []string       `json:"allowedSkills,omitempty" yaml:"allowedSkills,omitempty"`
		ExcludedSkills []string       `json:"excludedSkills,omitempty" yaml:"excludedSkills,omitempty"`
		TasksMode      string         `json:"tasksMode,omitempty" yaml:"tasksMode,omitempty"`
	}

	// Try new format first
	var newConfig newFormat
	if err := json.Unmarshal(data, &newConfig); err == nil && newConfig.Type != "" {
		s.Type = newConfig.Type
		s.Command = newConfig.Command
		s.Environment = newConfig.Environment
		s.URL = newConfig.URL
		s.Headers = newConfig.Headers
		s.AllowedTools = newConfig.AllowedTools
		s.ExcludedTools = newConfig.ExcludedTools
		s.AllowedSkills = newConfig.AllowedSkills
		s.ExcludedSkills = newConfig.ExcludedSkills
		s.DisableSkills = newConfig.DisableSkills
		s.OAuthClientID = newConfig.OAuthClientID
		s.OAuthClientSecret = newConfig.OAuthClientSecret
		s.OAuthScopes = newConfig.OAuthScopes
		s.NoOAuth = newConfig.NoOAuth
		s.TasksMode = newConfig.TasksMode
		return nil
	}

	// Fall back to legacy format
	var legacyConfig legacyFormat
	if err := json.Unmarshal(data, &legacyConfig); err != nil {
		return err
	}

	// Convert legacy format to new format
	s.Transport = legacyConfig.Transport
	if legacyConfig.Command != "" {
		s.Command = append([]string{legacyConfig.Command}, legacyConfig.Args...)
	}
	s.Args = legacyConfig.Args
	s.Env = legacyConfig.Env
	s.URL = legacyConfig.URL
	s.Headers = legacyConfig.Headers
	s.AllowedTools = legacyConfig.AllowedTools
	s.ExcludedTools = legacyConfig.ExcludedTools
	s.AllowedSkills = legacyConfig.AllowedSkills
	s.ExcludedSkills = legacyConfig.ExcludedSkills
	s.DisableSkills = legacyConfig.DisableSkills
	s.TasksMode = legacyConfig.TasksMode

	// Infer type from legacy format for better compatibility
	// Only set Type when it doesn't change existing transport behavior
	if legacyConfig.Command != "" {
		s.Type = "local" // This maps to "stdio" which matches legacy behavior
	}
	// Don't set Type for URL-only configs to preserve legacy "sse" behavior
	// The URL will be handled by the legacy fallback logic in GetTransportType()

	return nil
}

// AdaptiveColor represents a color that adapts to light and dark themes.
// Either light or dark can be specified, or both for theme-aware coloring.
type AdaptiveColor struct {
	Light string `json:"light,omitempty" yaml:"light,omitempty"`
	Dark  string `json:"dark,omitempty" yaml:"dark,omitempty"`
}

// MarkdownThemeConfig defines color overrides for markdown rendering and
// syntax highlighting.
type MarkdownThemeConfig struct {
	Text    AdaptiveColor `json:"text,omitzero" yaml:"text,omitempty"`
	Muted   AdaptiveColor `json:"muted,omitzero" yaml:"muted,omitempty"`
	Heading AdaptiveColor `json:"heading,omitzero" yaml:"heading,omitempty"`
	Emph    AdaptiveColor `json:"emph,omitzero" yaml:"emph,omitempty"`
	Strong  AdaptiveColor `json:"strong,omitzero" yaml:"strong,omitempty"`
	Link    AdaptiveColor `json:"link,omitzero" yaml:"link,omitempty"`
	Code    AdaptiveColor `json:"code,omitzero" yaml:"code,omitempty"`
	Error   AdaptiveColor `json:"error,omitzero" yaml:"error,omitempty"`
	Keyword AdaptiveColor `json:"keyword,omitzero" yaml:"keyword,omitempty"`
	String  AdaptiveColor `json:"string,omitzero" yaml:"string,omitempty"`
	Number  AdaptiveColor `json:"number,omitzero" yaml:"number,omitempty"`
	Comment AdaptiveColor `json:"comment,omitzero" yaml:"comment,omitempty"`
}

// Theme defines the color scheme for the application UI with adaptive colors
// that support both light and dark modes.
type Theme struct {
	Primary     AdaptiveColor `json:"primary,omitzero" yaml:"primary,omitempty"`
	Secondary   AdaptiveColor `json:"secondary,omitzero" yaml:"secondary,omitempty"`
	Success     AdaptiveColor `json:"success,omitzero" yaml:"success,omitempty"`
	Warning     AdaptiveColor `json:"warning,omitzero" yaml:"warning,omitempty"`
	Error       AdaptiveColor `json:"error,omitzero" yaml:"error,omitempty"`
	Info        AdaptiveColor `json:"info,omitzero" yaml:"info,omitempty"`
	Text        AdaptiveColor `json:"text,omitzero" yaml:"text,omitempty"`
	Muted       AdaptiveColor `json:"muted,omitzero" yaml:"muted,omitempty"`
	VeryMuted   AdaptiveColor `json:"very-muted,omitzero" yaml:"very-muted,omitempty"`
	Background  AdaptiveColor `json:"background,omitzero" yaml:"background,omitempty"`
	Border      AdaptiveColor `json:"border,omitzero" yaml:"border,omitempty"`
	MutedBorder AdaptiveColor `json:"muted-border,omitzero" yaml:"muted-border,omitempty"`
	System      AdaptiveColor `json:"system,omitzero" yaml:"system,omitempty"`
	Tool        AdaptiveColor `json:"tool,omitzero" yaml:"tool,omitempty"`
	Accent      AdaptiveColor `json:"accent,omitzero" yaml:"accent,omitempty"`
	Highlight   AdaptiveColor `json:"highlight,omitzero" yaml:"highlight,omitempty"`

	// Diff block backgrounds
	DiffInsertBg  AdaptiveColor `json:"diff-insert-bg,omitzero" yaml:"diff-insert-bg,omitempty"`
	DiffDeleteBg  AdaptiveColor `json:"diff-delete-bg,omitzero" yaml:"diff-delete-bg,omitempty"`
	DiffEqualBg   AdaptiveColor `json:"diff-equal-bg,omitzero" yaml:"diff-equal-bg,omitempty"`
	DiffMissingBg AdaptiveColor `json:"diff-missing-bg,omitzero" yaml:"diff-missing-bg,omitempty"`

	// Code/output block backgrounds
	CodeBg   AdaptiveColor `json:"code-bg,omitzero" yaml:"code-bg,omitempty"`
	GutterBg AdaptiveColor `json:"gutter-bg,omitzero" yaml:"gutter-bg,omitempty"`
	WriteBg  AdaptiveColor `json:"write-bg,omitzero" yaml:"write-bg,omitempty"`

	// Markdown rendering and syntax highlighting
	Markdown MarkdownThemeConfig `json:"markdown,omitzero" yaml:"markdown,omitempty"`
}

// GenerationParams defines generation parameter defaults that can be attached
// to individual models. These act as model-level defaults — CLI flags and
// global config values take precedence when explicitly set.
type GenerationParams struct {
	MaxTokens        *int     `json:"maxTokens,omitempty" yaml:"maxTokens,omitempty"`
	Temperature      *float32 `json:"temperature,omitempty" yaml:"temperature,omitempty"`
	TopP             *float32 `json:"topP,omitempty" yaml:"topP,omitempty"`
	TopK             *int32   `json:"topK,omitempty" yaml:"topK,omitempty"`
	FrequencyPenalty *float32 `json:"frequencyPenalty,omitempty" yaml:"frequencyPenalty,omitempty"`
	PresencePenalty  *float32 `json:"presencePenalty,omitempty" yaml:"presencePenalty,omitempty"`
	StopSequences    []string `json:"stopSequences,omitempty" yaml:"stopSequences,omitempty"`
	ThinkingLevel    string   `json:"thinkingLevel,omitempty" yaml:"thinkingLevel,omitempty"`
	SystemPrompt     string   `json:"systemPrompt,omitempty" yaml:"systemPrompt,omitempty"`
}

// CustomModelConfig defines a custom model that can be used with custom/custom
// or other custom/ prefixed models. These models are loaded from the config file
// and merged into the custom provider in the model registry.
type CustomModelConfig struct {
	Name            string   `json:"name" yaml:"name"`
	BaseURL         string   `json:"baseUrl,omitempty" yaml:"baseUrl,omitempty"`
	APIKey          string   `json:"apiKey,omitempty" yaml:"apiKey,omitempty"`
	APIModelName    string   `json:"apiModelName,omitempty" yaml:"apiModelName,omitempty"`
	Family          string   `json:"family,omitempty" yaml:"family,omitempty"`
	Attachment      bool     `json:"attachment,omitempty" yaml:"attachment,omitempty"`
	Reasoning       bool     `json:"reasoning,omitempty" yaml:"reasoning,omitempty"`
	ReasoningLevels []string `json:"reasoningLevels,omitempty" yaml:"reasoningLevels,omitempty"`
	Temperature     bool     `json:"temperature,omitempty" yaml:"temperature,omitempty"`
	Knowledge       string   `json:"knowledge,omitempty" yaml:"knowledge,omitempty"`
	// Cost is a pointer so an omitted "cost" block (pricing unknown) stays
	// distinguishable from an explicitly configured zero rate (a free model).
	// Must match models.CustomModelConfig, which is what actually decodes
	// this section.
	Cost  *CostConfig `json:"cost,omitempty" yaml:"cost,omitempty"`
	Limit LimitConfig `json:"limit" yaml:"limit"`

	// Generation parameter defaults for this model.
	// These are applied when the user hasn't explicitly set the corresponding
	// CLI flag or global config value.
	Params GenerationParams `json:"params,omitzero" yaml:"params,omitempty"`
}

// CostConfig defines the pricing for a custom model.
type CostConfig struct {
	Input  float64 `json:"input" yaml:"input"`
	Output float64 `json:"output" yaml:"output"`
}

// LimitConfig defines context and output limits for a custom model.
type LimitConfig struct {
	Context int `json:"context" yaml:"context"`
	Output  int `json:"output" yaml:"output"`
}

// Config represents the complete application configuration including MCP servers,
// model settings, UI preferences, and API credentials. It supports both command-line
// flags and configuration file settings.
type Config struct {
	MCPServers         map[string]MCPServerConfig `json:"mcpServers" yaml:"mcpServers"`
	Model              string                     `json:"model,omitempty" yaml:"model,omitempty"`
	MaxSteps           int                        `json:"max-steps,omitempty" yaml:"max-steps,omitempty"`
	MaxSubagents       int                        `json:"max-subagents,omitempty" yaml:"max-subagents,omitempty"`
	MaxNestedSubagents int                        `json:"max-nested-subagents,omitempty" yaml:"max-nested-subagents,omitempty"`
	Debug              bool                       `json:"debug,omitempty" yaml:"debug,omitempty"`
	SystemPrompt       string                     `json:"system-prompt,omitempty" yaml:"system-prompt,omitempty"`
	ProviderAPIKey     string                     `json:"provider-api-key,omitempty" yaml:"provider-api-key,omitempty"`
	ProviderURL        string                     `json:"provider-url,omitempty" yaml:"provider-url,omitempty"`
	Stream             *bool                      `json:"stream,omitempty" yaml:"stream,omitempty"`
	Theme              any                        `json:"theme" yaml:"theme"`
	// Model generation parameters
	MaxTokens        int      `json:"max-tokens,omitempty" yaml:"max-tokens,omitempty"`
	Temperature      *float32 `json:"temperature,omitempty" yaml:"temperature,omitempty"`
	TopP             *float32 `json:"top-p,omitempty" yaml:"top-p,omitempty"`
	TopK             *int32   `json:"top-k,omitempty" yaml:"top-k,omitempty"`
	FrequencyPenalty *float32 `json:"frequency-penalty,omitempty" yaml:"frequency-penalty,omitempty"`
	PresencePenalty  *float32 `json:"presence-penalty,omitempty" yaml:"presence-penalty,omitempty"`
	StopSequences    []string `json:"stop-sequences,omitempty" yaml:"stop-sequences,omitempty"`

	// Thinking / extended reasoning
	ThinkingLevel string `json:"thinking-level,omitempty" yaml:"thinking-level,omitempty"`

	// TLS configuration
	TLSSkipVerify bool `json:"tls-skip-verify,omitempty" yaml:"tls-skip-verify,omitempty"`

	// Prompt templates configuration
	Prompts           []string `json:"prompts,omitempty" yaml:"prompts,omitempty"`
	NoPromptTemplates bool     `json:"no-prompt-templates,omitempty" yaml:"no-prompt-templates,omitempty"`

	// Custom model definitions (under custom/ provider)
	CustomModels map[string]CustomModelConfig `json:"customModels,omitempty" yaml:"customModels,omitempty"`

	// Shell tool timeouts (in seconds). ShellTimeout sets the default
	// per-call timeout applied when the model does not specify one (built-in
	// default 120s). ShellMaxTimeout caps the maximum timeout a shell tool
	// call may request via its timeout argument (built-in default 600s). Zero
	// values preserve the built-in defaults.
	//
	// BashTimeout and BashMaxTimeout are the keys these settings had before
	// the tool's shell became configurable. They are still read, so existing
	// configuration keeps working; the shell-named key wins when both are
	// present.
	ShellTimeout    int `json:"shell-timeout,omitempty" yaml:"shell-timeout,omitempty"`
	ShellMaxTimeout int `json:"shell-max-timeout,omitempty" yaml:"shell-max-timeout,omitempty"`
	BashTimeout     int `json:"bash-timeout,omitempty" yaml:"bash-timeout,omitempty"`
	BashMaxTimeout  int `json:"bash-max-timeout,omitempty" yaml:"bash-max-timeout,omitempty"`

	// Shell is the shell the shell tool runs a command string through, plus
	// its own leading arguments, e.g. ["bash"] or ["busybox", "ash"]. Empty
	// uses the built-in default ["bash"]. Set this on images that do not
	// ship bash.
	Shell []string `json:"shell,omitempty" yaml:"shell,omitempty"`

	// CodeMode configures the code mode tool, which runs model-written
	// JavaScript that calls the other tools. Off unless Enabled is true.
	CodeMode *CodeModeConfig `json:"codemode,omitempty" yaml:"codemode,omitempty"`

	// Image budget for the read tool. ImageMaxEdge caps the width and height
	// in pixels (built-in default 1568). ImageMaxBytes caps the encoded
	// payload in bytes (built-in default 3500000). An image above either
	// limit is scaled down, and re-encoded as JPEG when lossless encoding
	// cannot meet the byte budget. Set ImageNoResize to reject an oversized
	// image instead of scaling it. Zero values preserve the built-in
	// defaults.
	ImageMaxEdge  int  `json:"image-max-edge,omitempty" yaml:"image-max-edge,omitempty"`
	ImageMaxBytes int  `json:"image-max-bytes,omitempty" yaml:"image-max-bytes,omitempty"`
	ImageNoResize bool `json:"image-no-resize,omitempty" yaml:"image-no-resize,omitempty"`

	// Per-model generation parameter overrides. Keys are "provider/model" strings
	// (e.g. "anthropic/claude-sonnet-4-5-20250929", "openai/gpt-4o"). These
	// settings act as model-level defaults — CLI flags and global config values
	// take precedence when explicitly set.
	ModelSettings map[string]GenerationParams `json:"modelSettings,omitempty" yaml:"modelSettings,omitempty"`
}

// GetTransportType returns the transport type for the server config, mapping
// simplified type names to actual transport protocols. Supports legacy format
// detection and automatic type inference from configuration.
func (s *MCPServerConfig) GetTransportType() string {
	// Legacy format support - check explicit transport first
	if s.Transport != "" {
		return s.Transport
	}

	// New simplified format
	if s.Type != "" {
		switch s.Type {
		case "local":
			return "stdio"
		case "remote":
			return "streamable"
		case "inprocess":
			return "inprocess"
		default:
			return s.Type
		}
	}

	// Programmatic in-process server detection.
	if s.InProcessServer != nil {
		return "inprocess"
	}

	// Backward compatibility: infer transport type
	if len(s.Command) > 0 {
		return "stdio"
	}
	if s.URL != "" {
		return "sse"
	}
	return "stdio" // default
}

// Validate checks the filters, task mode and transport of each MCP server.
func (c *Config) Validate() error {
	for name, server := range c.MCPServers {
		if err := server.validateOptions(name); err != nil {
			return err
		}
		if err := server.validateTransport(name); err != nil {
			return err
		}
	}
	return nil
}

func (serverConfig MCPServerConfig) validateOptions(serverName string) error {
	if len(serverConfig.AllowedSkills) > 0 && len(serverConfig.ExcludedSkills) > 0 {
		return fmt.Errorf("server %s: allowedSkills and excludedSkills are mutually exclusive", serverName)
	}
	if len(serverConfig.AllowedTools) > 0 && len(serverConfig.ExcludedTools) > 0 {
		return fmt.Errorf("server %s: allowedTools and excludedTools are mutually exclusive", serverName)
	}

	// Reject unknown tasksMode values up front so a typo (e.g. "alwasy")
	// fails loud here instead of being silently downgraded to "auto" by
	// the runtime parser. Comparison is case-insensitive to match
	// tools.ParseTaskMode.
	switch strings.ToLower(strings.TrimSpace(serverConfig.TasksMode)) {
	case "", "auto", "never", "always":
		// ok
	default:
		return fmt.Errorf("server %s: invalid tasksMode %q (expected one of: auto, never, always)", serverName, serverConfig.TasksMode)
	}
	return nil
}

func (serverConfig MCPServerConfig) validateTransport(serverName string) error {
	transport := serverConfig.GetTransportType()
	switch transport {
	case "stdio":
		// Check both new and legacy command formats
		if len(serverConfig.Command) == 0 && serverConfig.Transport == "" {
			return fmt.Errorf("server %s: command is required for stdio transport", serverName)
		}
	case "sse", "streamable":
		if serverConfig.URL == "" {
			return fmt.Errorf("server %s: url is required for %s transport", serverName, transport)
		}
	case "inprocess":
		if serverConfig.InProcessServer == nil {
			return fmt.Errorf("server %s: InProcessServer is required for inprocess transport", serverName)
		}
	default:
		return fmt.Errorf("server %s: unsupported transport type '%s'. Supported types: stdio, sse, streamable, inprocess", serverName, transport)
	}
	return nil
}

// LoadSystemPrompt loads system prompt from file or returns the string directly.
// If input is a path to an existing file, its contents are read and returned.
// Otherwise, the input string is returned as-is.
func LoadSystemPrompt(input string) (string, error) {
	if input == "" {
		return "", nil
	}

	// Check if input is a file that exists
	if _, err := os.Stat(input); err == nil {
		// Read the entire file as plain text
		content, err := os.ReadFile(input)
		if err != nil {
			return "", fmt.Errorf("error reading system prompt file: %v", err)
		}
		return strings.TrimSpace(string(content)), nil
	}

	// Treat as direct string
	return input, nil
}

// EnsureConfigExists checks if a config file exists and creates a default one if not.
// It searches for .kit.{yml,yaml,json} files in the user's home directory.
// If none exist, creates a default .kit.yml with examples.
func EnsureConfigExists() error {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("error getting home directory: %v", err)
	}

	// Check for existing config files
	configNames := []string{".kit"}
	configTypes := []string{"yml", "yaml", "json"}

	for _, configName := range configNames {
		for _, configType := range configTypes {
			configPath := filepath.Join(homeDir, configName+"."+configType)
			if _, err := os.Stat(configPath); err == nil {
				// Config file exists, no need to create
				return nil
			}
		}
	}

	// No config file found, create default
	return createDefaultConfig(homeDir)
}

// createDefaultConfig creates a default .kit.yml file in the user's home directory
func createDefaultConfig(homeDir string) error {
	configPath := filepath.Join(homeDir, ".kit.yml")

	// O_EXCL rather than os.Create: two kit processes starting on first run
	// can both see no config, and os.Create would truncate whatever the
	// other one (or the user) had just written. Losing the race is fine.
	file, err := os.OpenFile(configPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("error creating config file: %v", err)
	}

	// Write a comprehensive YAML template with examples
	content := `# KIT Configuration File
# All command-line flags can be configured here

# MCP Servers configuration (for external tool servers)
# Core tools (bash, read, write, edit, grep, find, ls) are built-in and always available.
# Add external MCP servers here for additional tools:
# mcpServers:
#   # Local MCP servers - run commands locally via stdio transport
#   filesystem:
#     type: "local"
#     command: ["npx", "@modelcontextprotocol/server-filesystem", "/tmp"]
#     environment:
#       DEBUG: "true"
#   
#   # Remote MCP servers - connect via StreamableHTTP transport
#   websearch:
#     type: "remote"
#     url: "https://api.example.com/mcp"

mcpServers:

# Application settings (all optional)
# model: "anthropic/claude-sonnet-5-5"           # Default model to use
# decision-model: "openrouter/typesafe/jev-1.14" # Default model for extension Decide calls
# max-steps: 10                                # Maximum agent steps (0 for unlimited)
# max-subagents: 10                            # Maximum concurrent subagents the agent can run (0 for unlimited, -1 to disable)
# max-nested-subagents: 3                      # Maximum concurrent nested subagents a subagent can run (0 for unlimited, -1 to disable)
# debug: false                                 # Enable debug logging
# system-prompt: "/path/to/system-prompt.txt" # System prompt text file

# Model generation parameters (all optional, apply globally to all models)
# max-tokens: 4096                             # Maximum tokens in response
# temperature: 0.7                             # Randomness (0.0-1.0)
# top-p: 0.95                                  # Nucleus sampling (0.0-1.0)
# top-k: 40                                    # Top K sampling
# frequency-penalty: 0.0                        # Penalize frequent tokens (0.0-2.0)
# presence-penalty: 0.0                         # Penalize present tokens (0.0-2.0)
# stop-sequences: ["Human:", "Assistant:"]     # Custom stop sequences

# Per-model generation parameter overrides (apply to specific models)
# These act as model-level defaults — CLI flags and global settings above take precedence.
# Keys are "provider/model" strings matching the model you use.
# modelSettings:
#   anthropic/claude-sonnet-4-5-20250929:
#     temperature: 0.3
#     maxTokens: 8192
#   openai/gpt-4o:
#     temperature: 0.7
#     topP: 0.95
#     topK: 40
#     frequencyPenalty: 0.1
#     presencePenalty: 0.1
#   anthropic/claude-opus-4-6:
#     thinkingLevel: "high"
#     maxTokens: 16384
#     systemPrompt: "You are a deep reasoning assistant."  # or a file path

# Skills configuration (all optional)
# no-skills: false                          # Set to true to disable all skill loading
# skill:                                    # Explicit skill files/dirs (disables auto-discovery)
#   - "/path/to/skill.md"
# skills-dir: "/path/to/skills"            # Scan this directory directly for skills (overrides auto-discovery)
# skill-disable:                            # Hide skills from the model catalog by name (still usable via /<name>)
#   - "some-skill"
#
# Skill files follow the agentskills.io spec. A SKILL.md frontmatter block
# supports these fields:
#   name: my-skill                          # required
#   description: Use when ...               # required (basis for model discovery)
#   license: MIT                            # optional SPDX identifier
#   compatibility: claude-code, cursor      # optional targeted-environment note
#   allowed-tools: read, bash               # optional (experimental) tool restriction
#   disable-model-invocation: false         # optional; true hides from the catalog
#   metadata:                               # optional arbitrary key/value pairs
#     author: you
#   tags: [example]                         # Kit extension
#   when: on-demand                         # Kit extension

# Internal Core tools
# no-core-tools: false                     # true: disable all core tools
# include-core-tools:                      # list of core tool names to include
# exclude-core-tools:                      # list of core tool name to exclude
                                           # include-/exclude-core-tools are mutually exclusive
                                           # no-core-tools has precedence

# Code mode: one "codemode" tool that runs a JavaScript program which calls
# the other tools, so intermediate results do not fill the context
# codemode:
#   enabled: true                          # set false or use --codemode=false to disable
#   timeout: 30                            # seconds per script
#   max-tool-calls: 50                     # tool calls per script
#   max-output-bytes: 100000               # result size the model receives (rest goes to a temp file)
#   max-concurrency: 8                     # parallel tool calls per script
#   memory-limit-mb: 256                   # approximate heap growth limit; -1 disables
#   catalog-budget: 12000                  # bytes of tool list in the tool description
#   mcp-exposure: direct                   # default for MCP tools: direct | codemode | deferred | model-only
#   exposure:                              # per-tool glob rules (most specific wins)
#     "github__*": codemode                # scripts only; full signature in the catalog
#     "linear__*": deferred                # scripts only; found with searchTools()
#     subagent: model-only                 # model only; scripts cannot call it

# Shell tool
# shell: "bash"                            # shell the shell tool runs commands through
                                           # plus its own leading arguments: "busybox ash"
                                           # set this on images without bash
# shell-timeout: 120                       # default per-call timeout in seconds
# shell-max-timeout: 600                   # ceiling a single call may request
                                           # bash-timeout and bash-max-timeout
                                           # are the earlier names and still work

# API Configuration (can also use environment variables)
# provider-api-key: "your-api-key"         # API key for OpenAI, Anthropic, or Google
# provider-url: "https://api.openai.com/v1" # Base URL for OpenAI, Anthropic, or Ollama

# Custom model definitions (under custom/ provider)
# customModels:
#   my-local-llama:
#     name: "Local Llama 3"
#     baseUrl: "http://localhost:8080/v1"
#     family: "llama"
#     temperature: true
#     cost:
#       input: 0.0
#       output: 0.0
#     limit:
#       context: 131072
#       output: 8192
#     params:                              # Generation parameter defaults for this model
#       temperature: 0.8
#       topP: 0.95
#       topK: 40
#       systemPrompt: "You are a helpful local assistant."
`

	if _, err := file.WriteString(content); err != nil {
		_ = file.Close() // the write error is the one worth reporting
		return fmt.Errorf("error writing config content: %v", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("error writing config content: %v", err)
	}

	return nil
}

// FilepathOr reads a configuration value that can be either a direct value or a
// filepath to a JSON/YAML file containing the value. If the value is a string
// starting with "~/" or a relative path, it's expanded to an absolute path.
// The contents of the file are then unmarshaled into the provided value pointer.
func FilepathOr[T any](key string, value *T) error {
	var field any
	err := viper.UnmarshalKey(key, &field)
	if err != nil {
		return err
	}
	switch f := field.(type) {
	case string:
		{
			absPath := f
			if strings.HasPrefix(absPath, "~/") {
				home, err := os.UserHomeDir()
				if err != nil {
					return err
				}
				absPath = filepath.Join(home, absPath[2:])
			}
			if !filepath.IsAbs(absPath) {
				// Resolve against the file that set this key, so a value
				// inherited from a merged config keeps its own base
				// directory. Fall back to the process-wide config path.
				base := ConfigPathForKey(key)
				if base == "" {
					fmt.Fprintf(os.Stderr, "unable to build relative path to config.")
					os.Exit(1)
				}
				absPath = filepath.Join(filepath.Dir(base), absPath)
			}
			b, err := os.ReadFile(absPath)
			if err != nil {
				fmt.Fprintf(os.Stderr, "%q", err)
				os.Exit(1)
			}
			switch filepath.Ext(absPath) {
			case ".json":
				return json.Unmarshal(b, value)
			case ".yaml", ".yml":
				return yaml.Unmarshal(b, value)
			}
		}
	case map[string]any:
		return viper.UnmarshalKey(key, value)
	default:
		return fmt.Errorf("invalid type for field %q", key)
	}
	return nil
}

var (
	configPathMu   sync.RWMutex
	configPath     string
	keyConfigPaths map[string]string
)

// SetConfigPath sets the configuration file path for resolving relative paths
// in configuration values. This should be called when the configuration file
// location is known. It clears any per-key paths recorded with
// SetConfigPathForKey. It is safe for concurrent use.
func SetConfigPath(path string) {
	configPathMu.Lock()
	defer configPathMu.Unlock()
	configPath = path
	keyConfigPaths = nil
}

// GetConfigPath returns the configuration file path previously set via
// SetConfigPath. It is safe for concurrent use.
func GetConfigPath() string {
	configPathMu.RLock()
	defer configPathMu.RUnlock()
	return configPath
}

// SetConfigPathForKey records the config file that set a configuration key,
// so relative paths in that key's value resolve against its directory even
// when a merged config loaded several files. Keys are matched
// case-insensitively, like Viper keys. It is safe for concurrent use.
func SetConfigPathForKey(key, path string) {
	configPathMu.Lock()
	defer configPathMu.Unlock()
	if keyConfigPaths == nil {
		keyConfigPaths = make(map[string]string)
	}
	keyConfigPaths[strings.ToLower(key)] = path
}

// ConfigPathForKey returns the config file recorded for key via
// SetConfigPathForKey, falling back to the process-wide path set with
// SetConfigPath. It is safe for concurrent use.
func ConfigPathForKey(key string) string {
	configPathMu.RLock()
	defer configPathMu.RUnlock()
	if p, ok := keyConfigPaths[strings.ToLower(key)]; ok {
		return p
	}
	return configPath
}

// CodeModeConfig is the "codemode" configuration section. Zero values use
// the built-in defaults.
type CodeModeConfig struct {
	// Enabled defaults to true when omitted. A pointer preserves explicit false.
	Enabled        *bool             `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	Timeout        int               `json:"timeout,omitempty" yaml:"timeout,omitempty"` // seconds
	MaxToolCalls   int               `json:"max-tool-calls,omitempty" yaml:"max-tool-calls,omitempty"`
	MaxOutputBytes int               `json:"max-output-bytes,omitempty" yaml:"max-output-bytes,omitempty"`
	MaxConcurrency int               `json:"max-concurrency,omitempty" yaml:"max-concurrency,omitempty"`
	MemoryLimitMB  int               `json:"memory-limit-mb,omitempty" yaml:"memory-limit-mb,omitempty"`
	CatalogBudget  int               `json:"catalog-budget,omitempty" yaml:"catalog-budget,omitempty"`
	MCPExposure    string            `json:"mcp-exposure,omitempty" yaml:"mcp-exposure,omitempty"`
	Exposure       map[string]string `json:"exposure,omitempty" yaml:"exposure,omitempty"`
}
