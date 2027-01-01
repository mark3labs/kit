package models

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"charm.land/fantasy"
	"charm.land/fantasy/providers/anthropic"
	"charm.land/fantasy/providers/azure"
	"charm.land/fantasy/providers/bedrock"
	"charm.land/fantasy/providers/google"
	"charm.land/fantasy/providers/openai"
	"charm.land/fantasy/providers/openaicompat"
	"charm.land/fantasy/providers/openrouter"
	"charm.land/fantasy/providers/vercel"
	"github.com/mark3labs/kit/internal/auth"
	"github.com/spf13/viper"

	"github.com/mark3labs/kit/internal/httpclient"
)

const (
	// ClaudeCodePrompt is the required system prompt for OAuth authentication.
	ClaudeCodePrompt = "You are Claude Code, Anthropic's official CLI for Claude."

	// copilotProviderID is the canonical models.dev provider key. The CLI also
	// accepts the shorter "copilot" alias for user-facing model strings.
	copilotProviderID = "github-copilot"
	// copilotAliasProviderID is the short provider prefix accepted by kit.
	copilotAliasProviderID = "copilot"
	// copilotBaseURL is the fallback API URL if the model catalog has no API URL.
	copilotBaseURL = "https://api.githubcopilot.com"

	// GitHub Copilot currently expects VS Code Copilot Chat client identifiers.
	// Keep these centralized so they are easy to audit and update when GitHub
	// changes accepted client metadata.
	copilotIntegrationID       = "vscode-chat"
	copilotEditorVersion       = "vscode/1.104.1"
	copilotEditorPluginVersion = "copilot-chat/0.31.0"
	copilotUserAgent           = "GitHubCopilotChat/0.31.0"
	copilotOpenAIIntent        = "conversation-agent"
	copilotGitHubAPIVersion    = "2026-01-09"
)

// modelAliases maps convenience shorthands to concrete model IDs.
//
// An alias only applies when its target exists for the provider being
// resolved (see resolveModelAlias), so a target missing from one provider's
// catalog is harmless for the others. Entries whose target is no longer
// published by *any* provider in the models.dev catalog are pruned: they can
// never resolve, and keeping them implies a shorthand that does not work.
// TestModelAliasTargetsExist guards against this drift.
var modelAliases = map[string]string{
	// Anthropic aliases
	"claude-opus-latest":     "claude-opus-4-6",
	"claude-sonnet-latest":   "claude-sonnet-4-6",
	"claude-haiku-latest":    "claude-haiku-4-5",
	"claude-4-opus-latest":   "claude-opus-4-6",
	"claude-4-sonnet-latest": "claude-sonnet-4-6",
	"claude-4-haiku-latest":  "claude-haiku-4-5",

	// OpenAI aliases
	"gpt-5-latest":      "gpt-5.4",
	"gpt-5-chat-latest": "gpt-5.4",
	"gpt-4-latest":      "gpt-4o",
	"gpt-4":             "gpt-4o",
	"gpt-3.5":           "gpt-3.5-turbo",
	"gpt-3.5-latest":    "gpt-3.5-turbo",
	"o1-latest":         "o1",
	"o3-latest":         "o3",
	"o4-latest":         "o4-mini",

	// Google Gemini aliases
	"gemini-pro-latest": "gemini-2.5-pro",
	"gemini-flash":      "gemini-2.5-flash",
	"gemini-pro":        "gemini-2.5-pro",
	"gemini-2-pro":      "gemini-2.5-pro",
}

// resolveModelAlias resolves model aliases to their full names using the
// registry. The alias is honoured only when the target is available for the
// given provider; otherwise the original name is returned untouched so the
// caller can surface a normal "unknown model" error.
func resolveModelAlias(provider, modelName string) string {
	resolved, exists := modelAliases[modelName]
	if !exists {
		return modelName
	}
	if GetGlobalRegistry().LookupModel(provider, resolved) == nil {
		return modelName
	}
	return resolved
}

// ThinkingLevel controls extended thinking / reasoning budget for supported models.
type ThinkingLevel string

const (
	ThinkingOff     ThinkingLevel = "off"
	ThinkingNone    ThinkingLevel = "none"
	ThinkingMinimal ThinkingLevel = "minimal"
	ThinkingLow     ThinkingLevel = "low"
	ThinkingMedium  ThinkingLevel = "medium"
	ThinkingHigh    ThinkingLevel = "high"
	ThinkingXHigh   ThinkingLevel = "xhigh"
)

// ThinkingLevels returns the default ladder for models with unknown capabilities.
// Model-specific lists can contain other named efforts.
func ThinkingLevels() []ThinkingLevel {
	return []ThinkingLevel{ThinkingOff, ThinkingNone, ThinkingMinimal, ThinkingLow, ThinkingMedium, ThinkingHigh, ThinkingXHigh}
}

// thinkingBudgetTokens returns the token budget for a thinking level, or 0 for "off" or "none".
func thinkingBudgetTokens(level ThinkingLevel) int64 {
	switch level {
	case ThinkingNone:
		return 1024
	case ThinkingMinimal:
		return 1024
	case ThinkingLow:
		return 4096
	case ThinkingMedium:
		return 10240
	case ThinkingHigh:
		return 20480
	default:
		return 0
	}
}

// ThinkingLevelDescription returns a human-readable description of a thinking level.
func ThinkingLevelDescription(level ThinkingLevel) string {
	switch level {
	case ThinkingOff:
		return "No reasoning"
	case ThinkingNone:
		return "Minimal reasoning (OpenAI 'none')"
	case ThinkingMinimal:
		return "Very brief reasoning (~1k tokens)"
	case ThinkingLow:
		return "Light reasoning (~4k tokens)"
	case ThinkingMedium:
		return "Moderate reasoning (~10k tokens)"
	case ThinkingHigh:
		return "Deep reasoning (~20k tokens)"
	default:
		return "Model-specific reasoning effort"
	}
}

// ParseThinkingLevel preserves named efforts exactly. Empty means omission (off).
// Model-specific validation is separate from parsing.
func ParseThinkingLevel(s string) ThinkingLevel {
	if s == "" {
		return ThinkingOff
	}
	return ThinkingLevel(s)
}

// ProviderConfig holds configuration for creating LLM providers.
type ProviderConfig struct {
	// UserAgent is the effective per-instance HTTP identity. Factories own enforcement.
	UserAgent string
	// HTTPTransport wraps the base transport for built-in provider requests.
	HTTPTransport func(http.RoundTripper) http.RoundTripper

	ModelString string
	// ModelMode selects a catalog-defined model mode. Empty selects the provider default.
	ModelMode      string
	SystemPrompt   string
	ProviderAPIKey string
	ProviderURL    string
	// ProviderWire is an explicit wire protocol override ("openai",
	// "openai-compat", "anthropic", "google") for auto-routed providers.
	// Takes precedence over the registry's Wire declaration and the
	// npm-package heuristic. Set from the --provider-wire flag.
	ProviderWire     string
	MaxTokens        int
	Temperature      *float32
	TopP             *float32
	TopK             *int32
	FrequencyPenalty *float32
	PresencePenalty  *float32
	StopSequences    []string
	NumGPU           *int32
	MainGPU          *int32
	TLSSkipVerify    bool
	ThinkingLevel    ThinkingLevel
	// ThinkingLevelInherited marks a level that was not selected for this
	// model: a restored preference, the carryover of a model switch, or the
	// level of a subagent's parent. If the model or its adapter rejects such
	// a level, CreateProvider uses the model's configured default, or omits
	// the effort when there is none.
	//
	// A model switch does more before it gets here: when the catalog does
	// not list the level for the new model, the caller moves it to the
	// nearest supported level first. For a switch, this fallback thus
	// applies only when the adapter rejects the level after that step.
	ThinkingLevelInherited bool
	DisableCaching         bool // Opt-out: set to true to disable automatic prompt caching

	// ConfigStore is the per-instance configuration store used to resolve
	// "explicitly set" precedence checks (isExplicitlySet), per-model
	// settings, and right-sizing. When nil, the process-global viper store is
	// used. Threading a per-Kit store here keeps generation-parameter
	// precedence isolated between Kit instances in the same process.
	ConfigStore *viper.Viper

	// ProgressReaderFunc, when set, wraps an io.Reader with progress display
	// for long operations like Ollama model pulls. The returned io.ReadCloser
	// must be closed when done. When nil, the raw reader is consumed directly
	// with no progress UI.
	ProgressReaderFunc func(io.Reader) io.ReadCloser

	// SessionIDFunc, when set, returns the identifier of the active
	// conversation session. It is called per HTTP request (not at provider
	// creation), so a session that starts or changes after the provider is
	// built is reflected immediately. Currently used to send the
	// x-opencode-session header to the opencode / opencode-go providers,
	// which use it for request routing and prompt caching. When nil, or when
	// it returns "", a stable per-process fallback ID is sent instead.
	SessionIDFunc func() string

	// ProviderFactories holds per-instance provider factories keyed by
	// provider name (case-insensitive). They take precedence over factories
	// registered with RegisterProviderFactory and over the built-in
	// providers. May be nil.
	ProviderFactories map[string]ProviderFactory

	// StreamingHTTP sets connection, header, and body-idle limits for Codex
	// and Copilot only. Its zero value uses defaults without a total deadline.
	StreamingHTTP StreamingHTTPConfig
}

// ProviderResult contains the result of provider creation.
type ProviderResult struct {
	// IsOAuth reports whether the selected credential uses subscription OAuth.
	IsOAuth bool
	// Model is the created fantasy LanguageModel
	Model fantasy.LanguageModel
	// Message contains optional feedback for the user
	Message string
	// Closer is an optional cleanup function for providers that hold
	// resources (e.g. kronk's loaded models). May be nil.
	Closer io.Closer
	// ProviderOptions contains provider-specific options to be passed to the
	// fantasy agent (e.g. OpenAI Responses API reasoning options).
	ProviderOptions fantasy.ProviderOptions
	// SkipMaxOutputTokens indicates that this provider doesn't support the
	// max_output_tokens parameter (e.g., OpenAI Codex OAuth API).
	SkipMaxOutputTokens bool
	// MessageCacheControl reports that the provider uses Anthropic-style
	// message-level prompt caching (cache_control blocks). Kit adds tool and
	// message breakpoints when this is true and caching is not disabled by
	// KIT_DISABLE_CACHE or ProviderConfig.DisableCaching.
	MessageCacheControl bool
}

// ParseModelString parses a model string in "provider/model" format (e.g. "anthropic/claude-sonnet-4-5").
// It splits on the first "/" to extract the provider and model name.
// For backward compatibility, the legacy "provider:model" format is also accepted with a
// deprecation warning printed to stderr.
// Returns the provider name, model name, and any error.
func ParseModelString(modelString string) (provider, model string, err error) {
	if strings.Contains(modelString, "/") {
		parts := strings.SplitN(modelString, "/", 2)
		if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
			return parts[0], parts[1], nil
		}
		return "", "", fmt.Errorf("invalid model format %q: expected provider/model (e.g. anthropic/claude-sonnet-4-5)", modelString)
	}

	return "", "", fmt.Errorf("invalid model format %q: expected provider/model (e.g. anthropic/claude-sonnet-4-5)", modelString)
}

// isCopilotProvider reports whether provider is the canonical catalog key or
// the user-facing shorthand alias.
func isCopilotProvider(provider string) bool {
	return provider == copilotAliasProviderID || provider == copilotProviderID
}

// catalogProviderID maps supported provider aliases to their models.dev keys.
func catalogProviderID(provider string) string {
	if isCopilotProvider(provider) {
		return copilotProviderID
	}
	// "bedrock" is the documented prefix; the catalog calls it amazon-bedrock.
	if provider == "bedrock" {
		return "amazon-bedrock"
	}
	return provider
}

// CreateProvider creates a fantasy LanguageModel based on the provider configuration.
// Model metadata is looked up from the models.dev database for cost tracking and
// capability detection, but unknown models are passed through to the provider
// API — the database is advisory, not a gatekeeper.
//
// Native providers: anthropic, openai, google, ollama, azure, google-vertex-anthropic,
// openrouter, bedrock, vercel.
// Any other provider in models.dev is auto-routed by wire protocol: its npm
// package (or per-model override) selects the OpenAI, Anthropic, or Google
// transport, using the provider's api URL as the base. Providers with an api
// URL but an unrecognized npm package fall back to the OpenAI-compatible wire.
func CreateProvider(ctx context.Context, config *ProviderConfig) (*ProviderResult, error) {
	result, err := createProvider(ctx, config)
	var unsupported *unsupportedEffortError
	if err == nil || !config.ThinkingLevelInherited || !errors.As(err, &unsupported) {
		return result, err
	}
	// The model cannot take the inherited level. Drop it and give the model
	// what it gets when no level is set: its configured default, then no
	// effort at all. There is no step to the nearest level here, because a
	// higher level costs more and takes longer.
	config.ThinkingLevelInherited = false
	rejected := config.ThinkingLevel
	for _, level := range []ThinkingLevel{configuredThinkingLevel(config), ThinkingOff} {
		if level == "" || level == rejected {
			continue
		}
		rejected = level
		config.ThinkingLevel = level
		if config.ConfigStore != nil {
			config.ConfigStore.Set("thinking-level", string(level))
		}
		result, err = createProvider(ctx, config)
		if err == nil || !errors.As(err, &unsupported) {
			break
		}
	}
	return result, err
}

// configuredThinkingLevel returns the thinking level that the configuration
// gives to the model of config: a modelSettings entry, then the params of a
// custom model definition. It returns "" when there is none.
func configuredThinkingLevel(config *ProviderConfig) ThinkingLevel {
	provider, modelName, err := ParseModelString(config.ModelString)
	if err != nil {
		return ""
	}
	info := GetGlobalRegistry().LookupModel(catalogProviderID(provider), modelName)
	if params := modelLevelParams(config, info); params != nil {
		return params.ThinkingLevel
	}
	return ""
}

// unsupportedEffortError distinguishes capability failures from auth/network
// errors: only inherited preferences may fall back on capability failures.
type unsupportedEffortError struct{ error }

// effortError marks an adapter or metadata capability failure for inherited fallback.
func effortError(format string, args ...any) error {
	return &unsupportedEffortError{fmt.Errorf(format, args...)}
}

// createProvider resolves settings and creates one provider without fallback retries.
func createProvider(ctx context.Context, config *ProviderConfig) (*ProviderResult, error) {
	identity, err := httpclient.ResolveUserAgent(config.UserAgent)
	if err != nil {
		return nil, err
	}
	config.UserAgent = identity
	provider, modelName, err := ParseModelString(config.ModelString)
	if err != nil {
		return nil, err
	}

	// A registered provider factory (per-instance or process-wide) owns this
	// provider name. It takes precedence over the built-in providers and the
	// model database auto-routing.
	factory, hasFactory := lookupProviderFactory(config, provider)

	// Resolve model aliases to full model names
	if !hasFactory && (provider == "anthropic" || provider == "google-vertex-anthropic" || provider == "openai" || provider == "google") {
		modelName = resolveModelAlias(provider, modelName)
	}

	registry := GetGlobalRegistry()
	lookupProvider := catalogProviderID(provider)

	// Look up model metadata (advisory for most providers, strict for Copilot).
	// When the model is known we validate config limits and print
	// suggestions on likely typos; when unknown we let the provider
	// API be the authority except for Copilot, whose non-GPT catalog entries
	// require unsupported wire protocols.
	modelInfo := registry.LookupModel(lookupProvider, modelName)
	if modelInfo == nil && provider == "custom" {
		// Viper lowercases config keys, so a saved or typed mixed-case name
		// (e.g. "custom/Local-Qwen" for a "local-qwen" customModels entry)
		// misses the exact lookup. Resolve the entry once here, with a
		// case-insensitive fallback, so the per-model settings (params,
		// limits, system prompt) and the endpoint resolution in
		// createCustomProvider both see the same entry.
		modelInfo = registry.lookupModelFold("custom", modelName)
	}
	switch {
	case hasFactory:
		// The factory is the authority on which models it serves. Database
		// metadata, when present for the name, is still used below.
	case isCopilotProvider(provider):
		providerInfo := registry.GetProviderInfo(copilotProviderID)
		if providerInfo == nil {
			return nil, fmt.Errorf("unsupported provider: %s (not found in model database)", copilotProviderID)
		}
		if modelInfo == nil {
			if suggestions := registry.SuggestModels(copilotProviderID, modelName); len(suggestions) > 0 {
				return nil, fmt.Errorf("model %q not found for provider %s. Did you mean one of: %s", modelName, copilotProviderID, strings.Join(suggestions, ", "))
			}
			return nil, fmt.Errorf("model %q not found for provider %s", modelName, copilotProviderID)
		}
	case modelInfo == nil && registry.LookupDecisionModel(lookupProvider, modelName) != nil:
		// A decision model answers typed questions; it cannot chat. A
		// custom URL changes only the endpoint, not the model.
		return nil, fmt.Errorf("%w: %s (use Decide instead)", ErrDecisionModelNotChat, config.ModelString)
	case modelInfo == nil && provider != "ollama" && config.ProviderURL == "":
		// Model not in database — warn with suggestions but don't block.
		if suggestions := registry.SuggestModels(lookupProvider, modelName); len(suggestions) > 0 {
			fmt.Fprintf(os.Stderr, "Warning: model %q not found in model database for provider %s. Similar models: %s\n",
				modelName, lookupProvider, strings.Join(suggestions, ", "))
		}
	}

	// NOTE: We intentionally skip registry.ValidateEnvironment() here.
	// Each create*Provider function handles its own auth resolution and
	// produces provider-specific error messages. The early env-var check
	// was too narrow — it didn't account for stored credentials (e.g.
	// OAuth tokens from 'kit auth login') and blocked valid auth paths.

	// A requested mode must be known and safely representable by its provider adapter.
	if config.ModelMode != "" {
		if hasFactory {
			return nil, fmt.Errorf("model mode %q cannot be applied by a custom provider factory", config.ModelMode)
		}
		compatibleWire := (provider == "openai" && config.ProviderWire == "openai") || (provider == "anthropic" && config.ProviderWire == "anthropic")
		if config.ProviderWire != "" && !compatibleWire {
			return nil, fmt.Errorf("model mode %q is unsupported with wire override %q", config.ModelMode, config.ProviderWire)
		}
		if modelInfo == nil {
			return nil, fmt.Errorf("model mode %q is unsupported: model metadata is unavailable", config.ModelMode)
		}
		_, ok := modelInfo.Mode(config.ModelMode)
		if !ok {
			return nil, fmt.Errorf("model %q does not support mode %q", modelName, config.ModelMode)
		}
		if reason := ModeUnsupportedReason(config.ModelString, config.ModelMode, modelInfo); reason != "" {
			return nil, fmt.Errorf("%s", reason)
		}
	}

	// Apply per-model generation parameter defaults. Model-level params are
	// only applied for fields where the user hasn't explicitly set a value
	// via CLI flag or global config.
	ApplyModelSettings(config, modelInfo)

	// Validate config against known model limits when metadata is available.
	// This runs after ApplyModelSettings so per-model settings can't restore
	// sampling parameters the model rejects.
	if modelInfo != nil {
		validateModelConfig(config, modelInfo)
	}
	config.ThinkingLevel = ParseThinkingLevel(string(config.ThinkingLevel))
	if !hasFactory && !IsValidThinkingLevelForModel(config.ThinkingLevel, lookupProvider, modelName) {
		return nil, effortError("model %s/%s does not support thinking level %q; supported: %v", provider, modelName, config.ThinkingLevel, SupportedThinkingLevels(lookupProvider, modelName))
	}

	// Auto-raise MaxTokens toward the model's known output ceiling when the
	// user hasn't explicitly set --max-tokens and no per-model override
	// applied. Runs after ApplyModelSettings so explicit modelSettings win.
	rightSizeMaxTokens(config, modelInfo)

	if !hasFactory && (provider == "anthropic" || provider == "google-vertex-anthropic") && (modelInfo == nil || !modelInfo.ReasoningIsGraded) && config.ThinkingLevel != ThinkingOff && thinkingBudgetTokens(config.ThinkingLevel) == 0 {
		return nil, effortError("anthropic budget adapter cannot encode named effort %q; use off, none, minimal, low, medium, or high", config.ThinkingLevel)
	}

	// Registered factories build the model themselves. Kit does not add
	// automatic prompt-cache options to their result: the factory owns its
	// provider options.
	if hasFactory {
		return createFromFactory(ctx, factory, config, provider, modelName)
	}

	// Create the base provider
	var result *ProviderResult
	var createErr error

	switch provider {
	case "anthropic":
		result, createErr = createAnthropicProvider(ctx, config, modelName)
	case "openai":
		result, createErr = createOpenAIProvider(ctx, config, modelName)
	case "copilot", "github-copilot":
		result, createErr = createCopilotProvider(ctx, config, modelName)
	case "google", "gemini":
		result, createErr = createGoogleProvider(ctx, config, modelName)
	case "ollama":
		result, createErr = createOllamaProvider(ctx, config, modelName)
	case "azure", "azure-cognitive-services":
		result, createErr = createAzureProvider(ctx, config, provider, modelName)
	case "google-vertex-anthropic":
		result, createErr = createVertexAnthropicProvider(ctx, config, modelName)
	case "google-vertex":
		result, createErr = createGoogleVertexProvider(ctx, config, modelName)
	case "openrouter":
		result, createErr = createOpenRouterProvider(ctx, config, modelName)
	case "bedrock", "amazon-bedrock":
		result, createErr = createBedrockProvider(ctx, config, modelName)
	case "vercel":
		result, createErr = createVercelProvider(ctx, config, modelName)
	case "custom":
		result, createErr = createCustomProvider(ctx, config, modelName, modelInfo)
	default:
		result, createErr = autoRouteProvider(ctx, config, provider, modelName, registry)
	}

	if createErr != nil {
		return nil, createErr
	}
	if config.ThinkingLevel != ThinkingOff {
		// Google exposes a native string-valued thinking level. Do not turn
		// arbitrary effort names into invented token budgets.
		if modelInfo != nil && modelInfo.ReasoningIsGraded && result.Model.Provider() == google.Name {
			level := string(config.ThinkingLevel)
			result.ProviderOptions = fantasy.ProviderOptions{google.Name: &google.ProviderOptions{ThinkingConfig: &google.ThinkingConfig{ThinkingLevel: &level}}}
		}
		if len(result.ProviderOptions) == 0 {
			return nil, effortError("provider adapter for %s/%s cannot encode reasoning effort %q; select off or use an effort-capable wire", provider, modelName, config.ThinkingLevel)
		}
		if opts, ok := result.ProviderOptions[openai.Name].(*openai.ResponsesProviderOptions); ok && opts.ReasoningEffort != nil && !openai.IsResponsesReasoningModel(modelName) {
			return nil, effortError("responses adapter cannot encode reasoning effort %q for model %q; use the openai-compat wire if available", config.ThinkingLevel, modelName)
		}
	}

	// Anthropic's pinned SDK exposes ExtraBody, so mode options can be sent
	// without changing the HTTP transport. Other adapters reject these above.
	if config.ModelMode != "" && len(modelInfo.Modes) > 0 {
		mode, _ := modelInfo.Mode(config.ModelMode)
		if len(mode.Options) > 0 && provider == "openai" {
			if err := applyOpenAIModeOptions(result, mode); err != nil {
				return nil, fmt.Errorf("model mode %q: %w", config.ModelMode, err)
			}
		} else if len(mode.Options) > 0 {
			var opts *anthropic.ProviderOptions
			if existing, ok := result.ProviderOptions[anthropic.Name].(*anthropic.ProviderOptions); ok {
				copy := *existing
				opts = &copy
			} else {
				opts = &anthropic.ProviderOptions{}
			}
			opts.ExtraBody = maps.Clone(mode.Options)
			if result.ProviderOptions == nil {
				result.ProviderOptions = fantasy.ProviderOptions{}
			}
			result.ProviderOptions[anthropic.Name] = opts
		}
	}

	// AUTOMATICALLY ENABLE CACHING for supported models (unless disabled).
	// This works for BOTH native and auto-routed providers by detecting
	// the model family from the model metadata.
	if cacheOpts := buildCacheProviderOptions(modelInfo, config); cacheOpts != nil {
		if result.ProviderOptions == nil {
			result.ProviderOptions = cacheOpts
		} else {
			// Merge cache options with existing provider options.
			// Only add cache options for providers that don't already have
			// options set, to avoid type conflicts (e.g., Anthropic has
			// different types for regular options vs cache control options).
			//
			// For OpenAI Responses API models, we skip merging entirely because
			// ResponsesProviderOptions and ProviderOptions are incompatible types
			// under the same options key. Detect this by type rather than by
			// provider name so providers auto-routed to the Responses wire
			// (wire: openai / npm @ai-sdk/openai) are guarded too, not just the
			// native "openai" provider.
			if !hasResponsesProviderOptions(result.ProviderOptions) {
				for k, v := range cacheOpts {
					if _, exists := result.ProviderOptions[k]; !exists {
						result.ProviderOptions[k] = v
					}
				}
			}
		}
	}

	return result, nil
}

// hasResponsesProviderOptions reports whether opts already carries OpenAI
// Responses API options (openai.ResponsesProviderOptions), which are
// type-incompatible with the regular prompt-cache options under the same
// options key. Used to guard the cache-options merge in CreateProvider for
// both the native openai provider and providers auto-routed to the Responses
// wire.
func hasResponsesProviderOptions(opts fantasy.ProviderOptions) bool {
	_, ok := opts[openai.Name].(*openai.ResponsesProviderOptions)
	return ok
}

// autoRouteProvider attempts to create a provider by resolving its wire
// protocol (openai, openai-compat, anthropic, google) and routing through the
// matching fantasy provider. Fantasy implements three native wire protocols
// (the OpenAI one split into Responses API and chat-completions flavors), and
// every other entry in its providers/ tree is a thin wrapper around one of
// them. Using the provider's api URL from the registry as the base URL, any
// proxy that re-flavors one of these protocols (e.g. opencode's Gemini
// routes) Just Works.
//
// Wire resolution precedence:
//  1. config.ProviderWire (--provider-wire flag) — always wins.
//  2. providerInfo.Wire — explicit declaration from the `providers` config
//     section.
//  3. Per-model wire pin (modelWireOverrides) for catalogs that mix wires
//     and publish no npm hint (e.g. opencode's gpt-* and grok-* families,
//     which answer only on the OpenAI Responses API).
//  4. npm-package heuristic (npmToWireProtocol), with per-model npm
//     overrides resolved first (e.g. opencode's claude-* uses
//     @ai-sdk/anthropic and its gemini-* uses @ai-sdk/google).
//  5. Providers with an api URL but no recognizable wire fall back to the
//     OpenAI-compatible wire.
//
// A provider absent from the registry is synthesized on the fly when both
// --provider-url and --provider-wire are given, so ad-hoc proxies work
// without a database entry or config override.
func autoRouteProvider(ctx context.Context, config *ProviderConfig, provider, modelName string, registry *ModelsRegistry) (*ProviderResult, error) {
	if config.ProviderWire != "" {
		if _, ok := parseWire(config.ProviderWire); !ok {
			return nil, fmt.Errorf("unknown wire protocol %q (expected one of: %s)", config.ProviderWire, wireNames())
		}
	}

	providerInfo := registry.GetProviderInfo(provider)
	if providerInfo == nil {
		// Unknown provider: synthesize an entry when the user supplied both
		// an endpoint and a wire — enough to route without a database entry.
		if config.ProviderURL != "" && config.ProviderWire != "" {
			providerInfo = &ProviderInfo{ID: provider, Name: provider}
		} else {
			return nil, fmt.Errorf("unsupported provider: %s (not found in model database; declare it in the `providers` config section or pass --provider-url with --provider-wire)", provider)
		}
	}

	// Resolve per-model metadata: npm and API URL overrides from the catalog.
	modelInfo := registry.LookupModel(provider, modelName)
	npmPackage := providerInfo.NPM
	if modelInfo != nil && modelInfo.ProviderNPM != "" {
		npmPackage = modelInfo.ProviderNPM
	}

	// Wire resolution: explicit flag > config override > per-model pin > npm
	// heuristic.
	wire, known := parseWire(config.ProviderWire)
	if !known {
		wire, known = parseWire(providerInfo.Wire)
	}
	if !known {
		wire, known = lookupModelWire(provider, modelName)
	}
	if !known {
		wire, known = npmToWireProtocol[npmPackage]
	}
	if !known {
		// Unknown npm but the provider or model has an API URL → assume
		// OpenAI-compatible. (Preserves the long-standing "any provider in
		// models.dev with an api URL is auto-routed through openaicompat"
		// behaviour.)
		if providerInfo.API == "" && (modelInfo == nil || modelInfo.ProviderAPI == "") {
			return nil, fmt.Errorf(
				"cannot auto-route provider %s: npm package %q has no known wire protocol "+
					"and the registry has no API URL (use --provider-url to override, or "+
					"declare a wire in the `providers` config section)",
				provider, npmPackage,
			)
		}
		wire = wireOpenAICompat
	}

	// Base URL resolution precedence:
	//  1. Explicit config.ProviderURL (--provider-url flag).
	//  2. User `providers.<id>.baseUrl` config override (apiOverridden).
	//  3. Per-model catalog API URL (modelInfo.ProviderAPI), used by
	//     multi-protocol aggregators whose wires live at distinct paths
	//     (e.g. opencode, opencode-go, ofox, zenmux).
	//  4. Provider default catalog API URL (providerInfo.API).
	//  5. SDK default base URL for the resolved npm package.
	if config.ProviderURL == "" {
		switch {
		case providerInfo.apiOverridden && providerInfo.API != "":
			config.ProviderURL = providerInfo.API
		case modelInfo != nil && modelInfo.ProviderAPI != "":
			config.ProviderURL = modelInfo.ProviderAPI
			providerInfo.API = modelInfo.ProviderAPI
		case providerInfo.API != "":
			config.ProviderURL = providerInfo.API
		default:
			if defaultURL, ok := sdkDefaultBaseURL[npmPackage]; ok {
				config.ProviderURL = defaultURL
				providerInfo.API = defaultURL // for downstream helpers that read info.API
			}
		}
	}

	// Provider templates a runtime account/region/deployment segment into the
	// URL (cloudflare-ai-gateway, databricks, snowflake-cortex, gitlab,
	// sap-ai-core). Resolve via environment variables, or surface a targeted
	// error pointing the user at the right knobs.
	if resolved, err := resolveTemplatedAPIURL(config.ProviderURL, providerInfo); err != nil {
		return nil, err
	} else if resolved != "" {
		config.ProviderURL = resolved
		providerInfo.API = resolved
	}

	switch wire {
	case wireOpenAI:
		// The native OpenAI wire speaks the Responses API; openai-compatible
		// proxies (and unknown-npm fallbacks) use the chat-completions wire
		// via fantasy's openaicompat provider.
		return createAutoRoutedOpenAIProvider(ctx, config, modelName, providerInfo)
	case wireOpenAICompat:
		return createAutoRoutedOpenAICompatProvider(ctx, config, modelName, providerInfo)
	case wireAnthropic:
		return createAutoRoutedAnthropicProvider(ctx, config, modelName, providerInfo)
	case wireGoogle:
		return createAutoRoutedGoogleProvider(ctx, config, modelName, providerInfo)
	default:
		return nil, fmt.Errorf("internal error: unknown wire protocol for provider %s (npm: %s)", provider, npmPackage)
	}
}

// resolveAutoRouteAPIKey looks up the API key for an auto-routed provider,
// returning a MissingCredentialsError when none can be resolved.
func resolveAutoRouteAPIKey(config *ProviderConfig, info *ProviderInfo) (string, error) {
	apiKey := resolveAPIKey(config.ProviderAPIKey, info.ID, info.Env)
	if apiKey == "" {
		return "", missingKeyError(info.ID, info.Name, info.Env)
	}
	return apiKey, nil
}

// missingKeyError builds the typed error every "no API key" path returns so
// callers can recognise the condition with auth.IsMissingCredentials.
func missingKeyError(providerID, providerName string, envVars []string) error {
	return &auth.MissingCredentialsError{
		Provider:     providerID,
		ProviderName: providerName,
		EnvVars:      envVars,
	}
}

// wrapProviderErr produces the uniform "failed to create X provider/model: %w"
// error wrap used by every createXxxProvider path. kind is typically
// "provider" or "model".
func wrapProviderErr(name, kind string, err error) error {
	return fmt.Errorf("failed to create %s %s: %w", name, kind, err)
}

// headerRoundTripper adds default headers to every outgoing request. Headers
// already present on the request are not overwritten.
type headerRoundTripper struct {
	base    http.RoundTripper
	headers map[string]string
}

func (h *headerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	for k, v := range h.headers {
		// Presence-aware check: an explicitly set but empty header (e.g. a
		// deliberately cleared Authorization) must not be replaced with the
		// configured default.
		if _, exists := req.Header[http.CanonicalHeaderKey(k)]; !exists {
			req.Header.Set(k, v)
		}
	}
	return h.base.RoundTrip(req)
}

// withDefaultHeaders wraps client's transport so that headers are added to
// every request. A nil client with non-empty headers produces a fresh
// client; a nil client with no headers stays nil (callers skip the
// WithHTTPClient option in that case).
func withDefaultHeaders(client *http.Client, headers map[string]string) *http.Client {
	if len(headers) == 0 {
		return client
	}
	if client == nil {
		client = &http.Client{}
	}
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	client.Transport = &headerRoundTripper{base: base, headers: headers}
	return client
}

// autoRouteHTTPClient builds the HTTP client for an auto-routed provider,
// combining TLS verification config with the provider's default headers and
// provider-specific dynamic headers (e.g. the opencode session header).
// Always returns an owned client to enforce the instance identity.
func autoRouteHTTPClient(config *ProviderConfig, info *ProviderInfo) *http.Client {
	var client *http.Client
	if config.TLSSkipVerify {
		client = createHTTPClientWithTLSConfig(true)
	}
	client = providerHTTPClient(client, config)
	client = withDefaultHeaders(client, info.Headers)
	return withOpencodeSessionHeader(client, config, info)
}

// createAutoRoutedOpenAICompatProvider creates an openaicompat provider using
// the api URL and env vars from models.dev.
func createAutoRoutedOpenAICompatProvider(ctx context.Context, config *ProviderConfig, modelName string, info *ProviderInfo) (*ProviderResult, error) {
	apiURL := config.ProviderURL
	if apiURL == "" {
		apiURL = info.API
	}
	if apiURL == "" {
		return nil, fmt.Errorf("provider %s requires --provider-url (no API URL in database)", info.ID)
	}

	apiKey, err := resolveAutoRouteAPIKey(config, info)
	if err != nil {
		return nil, err
	}

	var opts []openaicompat.Option
	opts = append(opts, openaicompat.WithUserAgent(config.UserAgent))
	opts = append(opts, openaicompat.WithBaseURL(apiURL))
	opts = append(opts, openaicompat.WithAPIKey(apiKey))
	opts = append(opts, openaicompat.WithName(info.ID))

	if httpClient := autoRouteHTTPClient(config, info); httpClient != nil {
		opts = append(opts, openaicompat.WithHTTPClient(httpClient))
	}

	p, err := openaicompat.New(opts...)
	if err != nil {
		return nil, wrapProviderErr(info.Name, "provider", err)
	}

	model, err := p.LanguageModel(ctx, modelName)
	if err != nil {
		return nil, wrapProviderErr(info.Name, "model", err)
	}

	return &ProviderResult{Model: model, ProviderOptions: chatEffortOptions(config.ThinkingLevel, info.ID)}, nil
}

// chatEffortOptions uses the adapter's typed extra-body facility to preserve
// arbitrary effort names (its ReasoningEffort field has a closed enum check).
func chatEffortOptions(level ThinkingLevel, namespace string) fantasy.ProviderOptions {
	if level == "" || level == ThinkingOff {
		return nil
	}
	return fantasy.ProviderOptions{namespace: &openaicompat.ProviderOptions{
		ExtraBody: map[string]any{"reasoning_effort": string(level)},
	}}
}

// createAutoRoutedAnthropicProvider creates an anthropic provider for
// third-party providers with anthropic-compatible APIs (e.g. minimax).
func createAutoRoutedAnthropicProvider(ctx context.Context, config *ProviderConfig, modelName string, info *ProviderInfo) (*ProviderResult, error) {
	clearConflictingAnthropicSamplingParams(config)

	apiKey, err := resolveAutoRouteAPIKey(config, info)
	if err != nil {
		return nil, err
	}

	var opts []anthropic.Option
	opts = append(opts, anthropic.WithUserAgent(config.UserAgent))
	opts = append(opts, anthropic.WithAPIKey(apiKey))

	if config.ProviderURL != "" {
		// The anthropic client appends "/v1/messages" to the base URL.
		// If the provider URL ends with "/v1", strip it to avoid double "/v1/v1" paths.
		baseURL := strings.TrimSuffix(config.ProviderURL, "/v1")
		opts = append(opts, anthropic.WithBaseURL(baseURL))
	}

	if httpClient := autoRouteHTTPClient(config, info); httpClient != nil {
		opts = append(opts, anthropic.WithHTTPClient(httpClient))
	}

	p, err := anthropic.New(opts...)
	if err != nil {
		return nil, wrapProviderErr(info.Name, "provider", err)
	}

	model, err := p.LanguageModel(ctx, modelName)
	if err != nil {
		return nil, wrapProviderErr(info.Name, "model", err)
	}

	var providerOpts fantasy.ProviderOptions
	if metadata := GetGlobalRegistry().LookupModel(info.ID, modelName); metadata != nil && metadata.ReasoningIsGraded {
		if effort, ok := anthropicEffortForLevel(config.ThinkingLevel); ok {
			providerOpts = anthropic.NewProviderOptions(&anthropic.ProviderOptions{Effort: &effort})
		}
	}
	return &ProviderResult{Model: model, ProviderOptions: providerOpts, MessageCacheControl: true}, nil
}

// createAutoRoutedOpenAIProvider creates an openai provider for
// third-party providers whose wire protocol is the OpenAI Responses API.
//
// The SDK only upgrades a model to the Responses API when its ID passes an
// OpenAI-shaped name test (gpt-4*, gpt-5*, or a fixed list). Third-party
// proxies serve Responses-only models under vendor names that fail that test
// (e.g. opencode's grok-4.5 / grok-4.6), so the request silently downgrades to
// /chat/completions and the proxy rejects it. Selecting this wire is an
// explicit statement about the transport, thus force the Responses API for
// every model ID here.
func createAutoRoutedOpenAIProvider(ctx context.Context, config *ProviderConfig, modelName string, info *ProviderInfo) (*ProviderResult, error) {
	apiKey, err := resolveAutoRouteAPIKey(config, info)
	if err != nil {
		return nil, err
	}

	var opts []openai.Option
	opts = append(opts, openai.WithUserAgent(config.UserAgent))
	opts = append(opts, openai.WithAPIKey(apiKey))
	opts = append(opts, openai.WithUseResponsesAPI())
	opts = append(opts, openai.WithResponsesAPIFunc(func(string) bool { return true }))

	if config.ProviderURL != "" {
		opts = append(opts, openai.WithBaseURL(config.ProviderURL))
	}

	if httpClient := autoRouteHTTPClient(config, info); httpClient != nil {
		opts = append(opts, openai.WithHTTPClient(httpClient))
	}

	p, err := openai.New(opts...)
	if err != nil {
		return nil, wrapProviderErr(info.Name, "provider", err)
	}

	model, err := p.LanguageModel(ctx, modelName)
	if err != nil {
		return nil, wrapProviderErr(info.Name, "model", err)
	}

	if config.ThinkingLevel != "" && config.ThinkingLevel != ThinkingOff && !openai.IsResponsesReasoningModel(modelName) {
		return nil, effortError("responses adapter cannot encode reasoning effort %q for model %q; use the openai-compat wire if available", config.ThinkingLevel, modelName)
	}
	providerOpts := buildOpenAIProviderOptions(config, modelName)

	return &ProviderResult{Model: model, ProviderOptions: providerOpts}, nil
}

// createAutoRoutedGoogleProvider creates a Google (Gemini) provider for
// third-party providers that expose a Gemini-compatible API (e.g. opencode's
// Gemini routes, which carry an @ai-sdk/google per-model override).
//
// The underlying genai SDK always injects its own API version segment
// ("v1" by default) between the base URL and the resource path. When the proxy's
// base URL from models.dev already carries a version segment (e.g. opencode's
// https://opencode.ai/zen/v1), that produces a doubled ".../v1/v1beta/..."
// path that the proxy rejects. In that case we install a transport that
// strips the injected segment so the proxy's own version is used.
func createAutoRoutedGoogleProvider(ctx context.Context, config *ProviderConfig, modelName string, info *ProviderInfo) (*ProviderResult, error) {
	apiKey, err := resolveAutoRouteAPIKey(config, info)
	if err != nil {
		return nil, err
	}

	opts := []google.Option{
		google.WithGeminiAPIKey(apiKey),
		google.WithUserAgent(config.UserAgent),
		google.WithName(info.ID),
	}

	if config.ProviderURL != "" {
		opts = append(opts, google.WithBaseURL(config.ProviderURL))
	}

	httpClient := geminiHTTPClient(config, config.ProviderURL)
	httpClient = withDefaultHeaders(httpClient, info.Headers)
	httpClient = withOpencodeSessionHeader(httpClient, config, info)
	if httpClient != nil {
		opts = append(opts, google.WithHTTPClient(httpClient))
	}

	p, err := google.New(opts...)
	if err != nil {
		return nil, wrapProviderErr(info.Name, "provider", err)
	}

	model, err := p.LanguageModel(ctx, modelName)
	if err != nil {
		return nil, wrapProviderErr(info.Name, "model", err)
	}

	var providerOpts fantasy.ProviderOptions
	if metadata := GetGlobalRegistry().LookupModel(info.ID, modelName); metadata != nil && metadata.ReasoningIsGraded && config.ThinkingLevel != "" && config.ThinkingLevel != ThinkingOff {
		level := string(config.ThinkingLevel)
		providerOpts = fantasy.ProviderOptions{google.Name: &google.ProviderOptions{ThinkingConfig: &google.ThinkingConfig{ThinkingLevel: &level}}}
	}
	return &ProviderResult{Model: model, ProviderOptions: providerOpts}, nil
}

// versionSegmentRe matches a trailing API version segment in a URL path,
// e.g. "/v1", "/v1beta", "/v1beta1", "/v2alpha".
var versionSegmentRe = regexp.MustCompile(`/v\d+(?:beta\d*|alpha\d*)?$`)

// versionedBasePath returns the path component of rawURL when that path ends
// with an API version segment (e.g. opencode's ".../zen/v1" → "/zen/v1").
// It returns "" when rawURL is empty, unparseable, or has no version suffix
// — in which case the genai SDK's default version injection is correct and
// no rewriting is needed.
func versionedBasePath(rawURL string) string {
	if rawURL == "" {
		return ""
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	path := strings.TrimSuffix(u.Path, "/")
	if versionSegmentRe.MatchString(path) {
		return path
	}
	return ""
}

// geminiHTTPClient keeps Gemini aliases and preview features on v1beta.
// Fantasy does not expose genai.HTTPOptions.APIVersion. Apply the policy at
// the transport boundary, before the caller's transport sees the request.
// A versioned proxy URL instead keeps its own version.
func geminiHTTPClient(config *ProviderConfig, baseURL string) *http.Client {
	client := createHTTPClientWithTLSConfig(config.TLSSkipVerify)
	if client == nil {
		client = &http.Client{}
	}
	base := wrapProviderTransport(client.Transport, config)
	if basePath := versionedBasePath(baseURL); basePath != "" {
		client.Transport = &geminiProxyTransport{base: base, basePath: basePath}
	} else {
		basePath := ""
		if u, err := url.Parse(baseURL); err == nil {
			basePath = strings.TrimSuffix(u.Path, "/")
		}
		client.Transport = &geminiBetaTransport{base: base, basePath: basePath}
	}
	return httpclient.WithUserAgent(client, config.UserAgent)
}

type geminiBetaTransport struct {
	base     http.RoundTripper
	basePath string
}

func (t *geminiBetaTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	prefix := t.basePath + "/v1/"
	if strings.HasPrefix(req.URL.Path, prefix) {
		rewritten := req.Clone(req.Context())
		rewritten.URL.Path = t.basePath + "/v1beta/" + strings.TrimPrefix(req.URL.Path, prefix)
		return t.base.RoundTrip(rewritten)
	}
	return t.base.RoundTrip(req)
}

// geminiProxyTransport removes the redundant API version segment
// ("v1"/"v1beta"/"v1beta1") that the genai SDK injects after a proxy base URL
// that already carries its own version segment, collapsing
// "{basePath}/v1beta/..." back to "{basePath}/...".
type geminiProxyTransport struct {
	base     http.RoundTripper
	basePath string
}

func (t *geminiProxyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	for _, injected := range []string{"/v1beta1", "/v1beta", "/v1"} {
		prefix := t.basePath + injected + "/"
		if strings.HasPrefix(req.URL.Path, prefix) {
			newReq := req.Clone(req.Context())
			newReq.URL.Path = t.basePath + strings.TrimPrefix(req.URL.Path, t.basePath+injected)
			return t.base.RoundTrip(newReq)
		}
	}
	return t.base.RoundTrip(req)
}

// resolveAPIKey returns the first non-empty API key, in priority order:
// the explicit key (--provider-api-key), a key stored in the credentials
// file for providerID, then the environment variables.
func resolveAPIKey(explicitKey, providerID string, envVars []string) string {
	if explicitKey != "" {
		return explicitKey
	}
	if providerID != "" {
		if stored := auth.LookupStoredAPIKey(providerID); stored != "" {
			return stored
		}
	}
	for _, envVar := range envVars {
		if v := os.Getenv(envVar); v != "" {
			return v
		}
	}
	return ""
}

// validateModelConfig adjusts configuration parameters against known model capabilities.
// It clears temperature for models that don't support it, and also top_p and
// top_k when the model metadata explicitly marks sampling as unsupported
// (ModelInfo.SamplingUnsupported). It warns (but does not block) when max_tokens
// exceeds the model's known output limit.
//
// The catalog has no separate top_p/top_k flag. Models whose catalog entry
// says "temperature": false, such as Claude 4.7 and later and OpenAI's
// reasoning models, reject top_p and top_k as well, so all three are cleared
// together. Clearing top_p here also keeps --temperature plus --top-p from
// sending top_p alone after temperature has been cleared. A custom model, or a
// catalog entry without a "temperature" key, keeps top_p and top_k.
//
// A value that the user set (CLI flag, environment, global config, or a
// per-model modelSettings / custom model params entry) is reported on stderr
// when it is cleared. Built-in defaults are cleared without a warning.
func validateModelConfig(config *ProviderConfig, modelInfo *ModelInfo) {
	if dropped := clearUnsupportedSampling(config, modelInfo); len(dropped) > 0 {
		fmt.Fprintf(os.Stderr, "Warning: %s does not support %s; ignoring the configured value\n",
			config.ModelString, strings.Join(dropped, ", "))
	}

	if modelInfo.Limit.Output > 0 && config.MaxTokens > modelInfo.Limit.Output {
		fmt.Fprintf(os.Stderr, "Warning: max_tokens (%d) exceeds model's known output limit (%d) for %s\n",
			config.MaxTokens, modelInfo.Limit.Output, modelInfo.ID)
	}
}

// clearUnsupportedSampling clears the sampling parameters that modelInfo
// rejects (see validateModelConfig) and returns the API names of the cleared
// values that the user set, so that the caller can report them.
func clearUnsupportedSampling(config *ProviderConfig, modelInfo *ModelInfo) []string {
	var dropped []string
	var params *GenerationParams
	if !modelInfo.Temperature || modelInfo.SamplingUnsupported {
		params = modelLevelParams(config, modelInfo)
	}
	userSet := func(key string, fromModel bool) bool {
		return fromModel || isExplicitlySet(config.ConfigStore, key)
	}

	if !modelInfo.Temperature && config.Temperature != nil {
		if userSet("temperature", params != nil && params.Temperature != nil) {
			dropped = append(dropped, "temperature")
		}
		config.Temperature = nil
	}
	if modelInfo.SamplingUnsupported {
		if config.TopP != nil {
			if userSet("top-p", params != nil && params.TopP != nil) {
				dropped = append(dropped, "top_p")
			}
			config.TopP = nil
		}
		if config.TopK != nil {
			if userSet("top-k", params != nil && params.TopK != nil) {
				dropped = append(dropped, "top_k")
			}
			config.TopK = nil
		}
	}
	return dropped
}

// defaultRightSizeCap bounds auto-raised MaxTokens so that we don't silently
// allocate enormous output budgets for models with very high ceilings (e.g.
// Devstral at 262144, Mistral at 128000). Users who genuinely want more can
// pass --max-tokens explicitly or set modelSettings[...].maxTokens in config.
const defaultRightSizeCap = 32768

// rightSizeMaxTokens raises config.MaxTokens toward the model's known output
// ceiling when:
//   - the user has not explicitly set --max-tokens (or the KIT_MAX_TOKENS env
//     var, or the top-level max-tokens key in config.yaml), AND
//   - no per-model override already bumped MaxTokens (ApplyModelSettings runs
//     before this function), AND
//   - modelInfo.Limit.Output is known and larger than the current MaxTokens.
//
// The raised value is capped at defaultRightSizeCap to keep accidental
// allocations reasonable on very-large-output models. This prevents the
// common "ghost" where the agent's reply is silently truncated at the 8192
// default even though the selected model supports 64k or 262k output tokens.
func rightSizeMaxTokens(config *ProviderConfig, modelInfo *ModelInfo) {
	if modelInfo == nil || modelInfo.Limit.Output <= 0 {
		return
	}
	if isExplicitlySet(config.ConfigStore, "max-tokens") {
		return
	}
	// The "no per-model override already bumped MaxTokens" clause above:
	// a model-level maxTokens (modelSettings or customModels params, applied
	// by ApplyModelSettings just before this call) is an explicit choice for
	// the model. Right-sizing must not replace it with the catalog ceiling.
	if params := modelLevelParams(config, modelInfo); params != nil && params.MaxTokens != nil {
		return
	}
	target := min(modelInfo.Limit.Output, defaultRightSizeCap)
	if config.MaxTokens < target {
		config.MaxTokens = target
	}
}

// clearConflictingAnthropicSamplingParams ensures that temperature and top_p are
// not both sent to the Anthropic API, which rejects requests containing both.
// When both are set (typically from defaults), top_p is cleared so that
// temperature takes precedence.
func clearConflictingAnthropicSamplingParams(config *ProviderConfig) {
	if config.Temperature != nil && config.TopP != nil {
		config.TopP = nil
	}
}

// buildOpenAIProviderOptions returns fantasy.ProviderOptions configured for
// OpenAI Responses API models. For reasoning models it sets reasoning_summary
// to "auto", includes encrypted reasoning content, and maps the ThinkingLevel
// to an OpenAI ReasoningEffort. For non-responses or non-reasoning models the
// returned map is nil (no extra options needed).
func buildOpenAIProviderOptions(config *ProviderConfig, modelName string) fantasy.ProviderOptions {
	if !openai.IsResponsesModel(modelName) {
		if effort := thinkingLevelToReasoningEffort(config.ThinkingLevel); effort != nil {
			return fantasy.ProviderOptions{openai.Name: &openai.ProviderOptions{ReasoningEffort: effort}}
		}
		return nil
	}
	if openai.IsResponsesReasoningModel(modelName) {
		reasoningSummary := "auto"
		opts := &openai.ResponsesProviderOptions{
			ReasoningSummary: &reasoningSummary,
			Include: []openai.IncludeType{
				openai.IncludeReasoningEncryptedContent,
			},
		}

		// Map ThinkingLevel to OpenAI ReasoningEffort.
		if effort := thinkingLevelToReasoningEffort(config.ThinkingLevel); effort != nil {
			opts.ReasoningEffort = effort
		}

		return fantasy.ProviderOptions{
			openai.Name: opts,
		}
	}

	return nil
}

// thinkingLevelToReasoningEffort maps a ThinkingLevel to an OpenAI ReasoningEffort.
// Returns nil for ThinkingOff (use the model's default).
func thinkingLevelToReasoningEffort(level ThinkingLevel) *openai.ReasoningEffort {
	if level == "" || level == ThinkingOff {
		return nil
	}
	return new(openai.ReasoningEffort(level))
}

// catalogReasoningLevel maps a Kit ThinkingLevel onto the effort name used by
// the models.dev catalog. ThinkingOff has no catalog equivalent: it means "do
// not ask for reasoning at all" rather than an effort setting.
func catalogReasoningLevel(level ThinkingLevel) (string, bool) {
	return string(level), level != "" && level != ThinkingOff
}

// isAnthropicBudgetProvider reports whether Kit sends the thinking options
// of a provider's Claude models through its Anthropic adapter: the native
// provider, Vertex and Bedrock. A reasoning model there without an effort
// scale takes a token budget, so it accepts only the levels with a budget.
func isAnthropicBudgetProvider(provider string) bool {
	switch provider {
	case "anthropic", "google-vertex-anthropic", "amazon-bedrock", "bedrock":
		return true
	}
	return false
}

// SupportedThinkingLevels returns off followed by the model's published efforts
// in catalog order. Without graded metadata it returns the default ladder.
//
// The list is derived from the catalog's reasoning metadata. When the catalog
// has nothing usable for the model — an unknown model, or one that takes a
// reasoning toggle or raw token budget rather than named levels — every level
// is returned, since there is no evidence any of them is unsupported.
//
// ThinkingOff is always included: it means "don't ask for reasoning", which
// every model honours.
func SupportedThinkingLevels(provider, modelName string) []ThinkingLevel {
	all := ThinkingLevels()
	info := lookupModelThinking(provider, modelName)
	if info == nil || !info.ReasoningIsGraded {
		// Classic Anthropic thinking has numeric budgets, not arbitrary
		// named efforts. Keep its existing finite controls.
		if info != nil && info.Reasoning && isAnthropicBudgetProvider(provider) {
			return all[:len(all)-1]
		}
		return all
	}
	out := []ThinkingLevel{ThinkingOff}
	for _, value := range info.ReasoningLevels {
		l := ThinkingLevel(value)
		if value != "" && !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	return out
}

// IsValidThinkingLevelForModel reports whether a thinking level is valid for
// the given provider/model.
//
// The answer comes from the model's published reasoning metadata: OpenAI's
// gpt-5.x line accepts "none" but not "minimal", the o-series accepts neither,
// and Anthropic's budget-based models accept any level. Models the catalog
// says nothing about are permitted every level, so a model missing from the
// catalog is never blocked on the strength of absent data.
//
// Pass an empty provider when it isn't known; the model is then looked up
// across every provider and accepted if any of them grades it as supported.
func IsValidThinkingLevelForModel(level ThinkingLevel, provider, modelName string) bool {
	// "off" disables reasoning rather than selecting an effort, so it is
	// always available.
	if level == ThinkingOff {
		return true
	}
	catalogLevel, ok := catalogReasoningLevel(level)
	if !ok {
		return true
	}

	if provider != "" {
		info := lookupModelThinking(provider, modelName)
		if info == nil {
			return true
		}
		if !info.ReasoningIsGraded && info.Reasoning && isAnthropicBudgetProvider(provider) {
			return thinkingBudgetTokens(level) > 0
		}
		return info.SupportsReasoningLevel(catalogLevel)
	}

	// No provider given: accept the level when any provider publishing this
	// model accepts it. Being permissive here keeps the fallback advisory —
	// the alternative would reject a level the user's actual provider allows.
	registry := GetGlobalRegistry()
	found := false
	for _, p := range registry.GetSupportedProviders() {
		info := registry.LookupModel(p, modelName)
		if info == nil {
			continue
		}
		found = true
		if info.SupportsReasoningLevel(catalogLevel) {
			return true
		}
	}
	return !found
}

// SuggestThinkingLevelFallback returns a recommended fallback level when the
// requested level is not valid for the model.
//
// It prefers the nearest supported level of similar cost: "minimal" and
// "none" substitute for each other, and otherwise the closest supported level
// on the effort scale is chosen. Returns ThinkingOff when the model supports
// no level at all.
func SuggestThinkingLevelFallback(level ThinkingLevel, provider, modelName string) ThinkingLevel {
	if IsValidThinkingLevelForModel(level, provider, modelName) {
		return level
	}

	supported := SupportedThinkingLevels(provider, modelName)
	isSupported := func(l ThinkingLevel) bool { return slices.Contains(supported, l) }

	// "minimal" and "none" denote about the same (near-zero) budget, so they
	// are each other's first choice.
	switch level {
	case ThinkingMinimal:
		if isSupported(ThinkingNone) {
			return ThinkingNone
		}
	case ThinkingNone:
		if isSupported(ThinkingMinimal) {
			return ThinkingMinimal
		}
	}

	// Otherwise walk outward along the effort scale for the nearest supported
	// level, preferring the lower one on a tie so a fallback never silently
	// costs more than what was asked for.
	scale := append(ThinkingLevels(), ThinkingLevel("max"))
	idx := slices.Index(scale, level)
	if idx >= 0 {
		for d := 1; d < len(scale); d++ {
			if i := idx - d; i >= 0 && isSupported(scale[i]) && scale[i] != ThinkingOff {
				return scale[i]
			}
			if i := idx + d; i < len(scale) && isSupported(scale[i]) {
				return scale[i]
			}
		}
	}
	return ThinkingOff
}

// anthropicEffortForLevel preserves named efforts in output_config.effort.
// off is Kit's omission control, not a provider effort.
func anthropicEffortForLevel(level ThinkingLevel) (anthropic.Effort, bool) {
	if level == "" || level == ThinkingOff {
		return "", false
	}
	return anthropic.Effort(level), true
}

// buildAnthropicProviderOptions returns fantasy.ProviderOptions configured for
// Anthropic models with extended thinking. When thinking is enabled, it sets
// SendReasoning to true and configures reasoning in the shape the model
// accepts. For thinking-off or non-reasoning models the returned map is nil.
//
// Two reasoning APIs exist. Newer models (e.g. claude-opus-5, opus-4.5+,
// sonnet-4.6) publish a named "effort" scale and take output_config.effort;
// several of them (opus-5) drop thinking.budget_tokens entirely, so sending a
// budget is rejected. Classic models (e.g. claude-sonnet-4-5, haiku-4-5) take
// only thinking.budget_tokens. The catalog's ReasoningIsGraded flag tells the
// two apart: graded means the model exposes an effort scale, so route to
// effort; otherwise route to the token budget.
//
// NOTE: With message-level caching, thinking and caching can work together.
// Message-level cache control (ProviderCacheControlOptions) doesn't conflict
// with provider-level thinking options (ProviderOptions).
//
// Anthropic requires max_tokens > thinking.budget_tokens. If the configured
// MaxTokens is too low, it is bumped to budget + 4096 to leave room for the
// actual response. Effort mode uses adaptive thinking (no fixed budget), so
// this bump does not apply there.
func buildAnthropicProviderOptions(config *ProviderConfig, modelName string) fantasy.ProviderOptions {
	return buildAnthropicProviderOptionsFor(config, "anthropic", modelName)
}

// buildAnthropicProviderOptionsFor is buildAnthropicProviderOptions for a
// model that catalogProvider serves. The choice between effort and token
// budget comes from that provider's catalog entry, because Bedrock and
// Vertex list Anthropic's models under IDs of their own, such as
// "us.anthropic.claude-opus-5-5" or "claude-opus-5-5@default".
func buildAnthropicProviderOptionsFor(config *ProviderConfig, catalogProvider, modelName string) fantasy.ProviderOptions {
	// Thinking is OFF by default. If user hasn't explicitly enabled it, return nil.
	if config.ThinkingLevel == "" || config.ThinkingLevel == ThinkingOff {
		return nil
	}

	// Bedrock and Vertex get thinking only for the reasoning models their
	// catalog lists. A model ID that is not in the catalog, such as an
	// inference profile ARN, may reject it.
	info := GetGlobalRegistry().LookupModel(catalogProvider, modelName)
	if catalogProvider != "anthropic" && (info == nil || !info.Reasoning) {
		return nil
	}

	sendReasoning := true

	// Effort-graded models take output_config.effort, not a token budget.
	if info != nil && info.ReasoningIsGraded {
		// Kit's "none"/"minimal" have no effort equivalent; coerce to the
		// nearest supported graded level so the request is accepted rather
		// than rejected by the API.
		level := config.ThinkingLevel
		if !IsValidThinkingLevelForModel(level, catalogProvider, modelName) {
			level = SuggestThinkingLevelFallback(level, catalogProvider, modelName)
		}
		effort, ok := anthropicEffortForLevel(level)
		if !ok {
			return nil
		}
		opts := &anthropic.ProviderOptions{
			SendReasoning: &sendReasoning,
			Effort:        &effort,
		}
		return anthropic.NewProviderOptions(opts)
	}

	budget := thinkingBudgetTokens(config.ThinkingLevel)
	if budget == 0 {
		return nil
	}

	// Ensure MaxTokens exceeds the thinking budget (Anthropic requirement).
	minRequired := int(budget) + 4096
	if config.MaxTokens < minRequired {
		config.MaxTokens = minRequired
	}

	opts := &anthropic.ProviderOptions{
		SendReasoning: &sendReasoning,
		Thinking: &anthropic.ThinkingProviderOption{
			BudgetTokens: budget,
		},
	}
	return anthropic.NewProviderOptions(opts)
}

// createAnthropicProvider creates the native Anthropic provider, resolving
// credentials from the config, stored OAuth/API-key credentials, or the
// environment.
func createAnthropicProvider(ctx context.Context, config *ProviderConfig, modelName string) (*ProviderResult, error) {
	clearConflictingAnthropicSamplingParams(config)

	apiKey, source, err := auth.GetAnthropicAPIKey(config.ProviderAPIKey, config.UserAgent)
	if err != nil {
		return nil, err
	}

	if os.Getenv("DEBUG") != "" || os.Getenv("KIT_DEBUG") != "" {
		fmt.Fprintf(os.Stderr, "Using Anthropic API key from: %s\n", source)
	}

	var opts []anthropic.Option
	opts = append(opts, anthropic.WithUserAgent(config.UserAgent), anthropic.WithHTTPClient(providerHTTPClient(createHTTPClientWithTLSConfig(config.TLSSkipVerify), config)))
	opts = append(opts, anthropic.WithAPIKey(apiKey))

	if config.ProviderURL != "" {
		opts = append(opts, anthropic.WithBaseURL(config.ProviderURL))
	}

	// Handle OAuth vs API key authentication
	if source == auth.CredentialSourceOAuth {
		httpClient := createOAuthHTTPClient(apiKey, config.TLSSkipVerify)
		transport := httpClient.Transport.(*oauthTransport)
		transport.userAgent = config.UserAgent
		transport.base = wrapProviderTransport(transport.base, config)
		httpClient = httpclient.WithUserAgent(httpClient, config.UserAgent)
		opts = append(opts, anthropic.WithHTTPClient(httpClient))
		// Note: For OAuth, the API key is set as a placeholder; the transport handles auth
	}

	provider, err := anthropic.New(opts...)
	if err != nil {
		return nil, wrapProviderErr("Anthropic", "provider", err)
	}

	model, err := provider.LanguageModel(ctx, modelName)
	if err != nil {
		return nil, wrapProviderErr("Anthropic", "model", err)
	}

	// Build provider options for extended thinking (reasoning budget).
	providerOpts := buildAnthropicProviderOptions(config, modelName)

	return &ProviderResult{Model: model, ProviderOptions: providerOpts, MessageCacheControl: true, IsOAuth: source == auth.CredentialSourceOAuth}, nil
}

// createVertexAnthropicProvider creates an Anthropic provider that routes
// through Google Vertex AI. The project and region come from the `providers`
// config section, else from the environment.
func createVertexAnthropicProvider(ctx context.Context, config *ProviderConfig, modelName string) (*ProviderResult, error) {
	clearConflictingAnthropicSamplingParams(config)

	settings := providerSettings("google-vertex-anthropic")
	projectID := firstNonEmpty(
		settings.Project,
		os.Getenv("GOOGLE_VERTEX_PROJECT"),
		os.Getenv("ANTHROPIC_VERTEX_PROJECT_ID"),
		os.Getenv("GOOGLE_CLOUD_PROJECT"),
		os.Getenv("GCLOUD_PROJECT"),
		os.Getenv("CLOUDSDK_CORE_PROJECT"),
	)
	if projectID == "" {
		return nil, fmt.Errorf("google Vertex project ID not provided, set providers.google-vertex-anthropic.project in the config, or the ANTHROPIC_VERTEX_PROJECT_ID, GOOGLE_CLOUD_PROJECT, or GCLOUD_PROJECT environment variable")
	}

	region := firstNonEmpty(
		settings.Region,
		os.Getenv("GOOGLE_VERTEX_LOCATION"),
		os.Getenv("ANTHROPIC_VERTEX_REGION"),
		os.Getenv("CLOUD_ML_REGION"),
	)
	if region == "" {
		region = "global"
	}

	var opts []anthropic.Option
	opts = append(opts, anthropic.WithUserAgent(config.UserAgent), anthropic.WithHTTPClient(providerHTTPClient(createHTTPClientWithTLSConfig(config.TLSSkipVerify), config)))
	opts = append(opts, anthropic.WithVertex(projectID, region))

	provider, err := anthropic.New(opts...)
	if err != nil {
		return nil, wrapProviderErr("Vertex Anthropic", "provider", err)
	}

	model, err := provider.LanguageModel(ctx, modelName)
	if err != nil {
		return nil, wrapProviderErr("Vertex Anthropic", "model", err)
	}

	// Thinking settings as for the native provider. The Vertex catalog lists
	// the same reasoning options under its own model IDs.
	providerOpts := buildAnthropicProviderOptionsFor(config, "google-vertex-anthropic", modelName)

	return &ProviderResult{Model: model, ProviderOptions: providerOpts, MessageCacheControl: true}, nil
}

func createOpenAIProvider(ctx context.Context, config *ProviderConfig, modelName string) (*ProviderResult, error) {
	apiKey := config.ProviderAPIKey
	source := "command-line flag"
	var isCodexOAuth bool

	// Stored OAuth credentials take priority only for the trusted Codex endpoint.
	cm, err := auth.NewCredentialManager()
	if err == nil {
		cm = cm.WithUserAgent(config.UserAgent)
	}
	if err == nil {
		trustedDestination := config.ProviderURL == "" || isCodexDestination(config.ProviderURL)
		var creds *auth.OpenAICredentials
		if trustedDestination {
			creds, err = cm.GetValidOpenAICredentials()
		} else if apiKey == "" {
			// Custom endpoints can use stored API keys, but must not refresh OAuth.
			creds, err = cm.GetOpenAICredentials()
		}
		if err == nil && creds != nil {
			if trustedDestination && creds.Type == "oauth" && creds.AccessToken != "" {
				apiKey = creds.AccessToken
				isCodexOAuth = true
				source = "stored Codex OAuth credentials"
			} else if apiKey == "" && creds.Type == "api_key" && creds.APIKey != "" {
				apiKey = creds.APIKey
				source = "stored API key"
			}
		}
	}

	// Fall back to environment variable
	if apiKey == "" {
		apiKey = os.Getenv("OPENAI_API_KEY")
		source = "OPENAI_API_KEY environment variable"
	}

	if apiKey == "" {
		return nil, &auth.MissingCredentialsError{
			Provider:     "openai",
			ProviderName: "OpenAI",
			EnvVars:      []string{"OPENAI_API_KEY"},
			Hint:         "ChatGPT Plus/Pro users can run 'kit auth login openai' instead",
		}
	}

	if os.Getenv("DEBUG") != "" || os.Getenv("KIT_DEBUG") != "" {
		fmt.Fprintf(os.Stderr, "Using OpenAI credentials from: %s\n", source)
	}

	// For Codex OAuth, use the ChatGPT backend API with custom headers
	if isCodexOAuth {
		return createOpenAICodexProvider(ctx, config, modelName, apiKey)
	}

	// Chat-completions uses the compatible adapter's typed ExtraBody facility
	// so future effort strings are not rejected by a compiled enum whitelist.
	if !openai.IsResponsesModel(modelName) {
		chatConfig := *config
		chatConfig.ProviderAPIKey = apiKey
		baseURL := config.ProviderURL
		if baseURL == "" {
			baseURL = "https://api.openai.com/v1"
		}
		return createAutoRoutedOpenAICompatProvider(ctx, &chatConfig, modelName, &ProviderInfo{ID: "openai", Name: "OpenAI", API: baseURL})
	}

	// Regular OpenAI API key flow
	var opts []openai.Option
	opts = append(opts, openai.WithUserAgent(config.UserAgent), openai.WithHTTPClient(providerHTTPClient(createHTTPClientWithTLSConfig(config.TLSSkipVerify), config)))
	opts = append(opts, openai.WithAPIKey(apiKey))
	opts = append(opts, openai.WithUseResponsesAPI())

	if config.ProviderURL != "" {
		opts = append(opts, openai.WithBaseURL(config.ProviderURL))
	}

	provider, err := openai.New(opts...)
	if err != nil {
		return nil, wrapProviderErr("OpenAI", "provider", err)
	}

	model, err := provider.LanguageModel(ctx, modelName)
	if err != nil {
		return nil, wrapProviderErr("OpenAI", "model", err)
	}

	// Build provider options for OpenAI Responses API reasoning models.
	providerOpts := buildOpenAIProviderOptions(config, modelName)

	return &ProviderResult{Model: model, ProviderOptions: providerOpts}, nil
}

// createCopilotProvider builds a GitHub Copilot provider through fantasy's
// OpenAI-compatible provider. The catalog key is github-copilot, but the public
// model prefix may be either copilot/ or github-copilot/.
//
// Only gpt-* Copilot models are enabled here. The catalog also lists Claude and
// Gemini Copilot models, but those require different wire protocols and must be
// routed explicitly before they can be safely accepted.
func createCopilotProvider(ctx context.Context, config *ProviderConfig, modelName string) (*ProviderResult, error) {
	if !strings.HasPrefix(modelName, "gpt-") {
		return nil, fmt.Errorf("GitHub Copilot model %q is not supported yet: only gpt-* models use the OpenAI-compatible protocol", modelName)
	}

	cm, err := auth.NewCredentialManager()
	if err == nil {
		cm = cm.WithUserAgent(config.UserAgent)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to initialize credential manager: %w", err)
	}

	token, err := cm.GetValidCopilotAccessTokenContext(ctx)
	if err != nil {
		if has, _ := cm.HasCopilotCredentials(); !has {
			return nil, &auth.MissingCredentialsError{
				Provider:     "copilot",
				ProviderName: "GitHub Copilot",
				Hint:         "GitHub Copilot uses device login: run 'kit auth login copilot'",
			}
		}
		return nil, fmt.Errorf("GitHub Copilot credentials not available. Use 'kit auth login copilot': %w", err)
	}

	expiresAt := int64(0)
	if creds, err := cm.GetCopilotCredentials(); err == nil && creds != nil && creds.CopilotAccessToken == token {
		expiresAt = creds.ExpiresAt
	}

	baseURL := copilotBaseURL
	if providerInfo := GetGlobalRegistry().GetProviderInfo(copilotProviderID); providerInfo != nil && providerInfo.API != "" {
		baseURL = providerInfo.API
	}
	if config.ProviderURL != "" {
		baseURL = config.ProviderURL
	}

	opts := []openai.Option{
		openai.WithName(copilotAliasProviderID),
		openai.WithUserAgent(copilotUserAgent),
		openai.WithBaseURL(baseURL),
		openai.WithAPIKey(token),
		openai.WithHTTPClient(copilotHTTPClientWithIdentity(token, expiresAt, config)),
		openai.WithUseResponsesAPI(),
		openai.WithResponsesAPIFunc(copilotUsesResponsesAPI),
		openai.WithObjectMode(fantasy.ObjectModeTool),
	}

	provider, err := openai.New(opts...)
	if err != nil {
		return nil, fmt.Errorf("failed to create GitHub Copilot provider: %w", err)
	}

	model, err := provider.LanguageModel(ctx, modelName)
	if err != nil {
		return nil, fmt.Errorf("failed to create GitHub Copilot model: %w", err)
	}

	// Attach Responses options only for models routed to the Responses API;
	// chat-completions models reject *openai.ResponsesProviderOptions.
	var providerOpts fantasy.ProviderOptions
	if copilotUsesResponsesAPI(modelName) {
		providerOpts = buildOpenAIProviderOptions(config, modelName)
	}

	return &ProviderResult{Model: model, ProviderOptions: providerOpts, IsOAuth: true}, nil
}

// copilotUsesResponsesAPI selects the OpenAI Responses API for Copilot models
// known to support it. Non-gpt models are rejected before provider creation.
func copilotUsesResponsesAPI(modelID string) bool {
	return strings.HasPrefix(modelID, "gpt-5")
}

// createOpenAICodexProvider creates a provider for ChatGPT/Codex OAuth tokens.
// Uses the chatgpt.com/backend-api/codex endpoint with special headers.
func createOpenAICodexProvider(ctx context.Context, config *ProviderConfig, modelName, token string) (*ProviderResult, error) {
	// Check for spark models which are not accessible via OAuth
	if detectCodexModelFamily(modelName) == "gpt-codex-spark" {
		return nil, fmt.Errorf("gpt-codex-spark models are not accessible via ChatGPT OAuth. " +
			"These models require special access or a different authentication method. " +
			"Please use regular Codex models like 'openai/gpt-5.3-codex' instead")
	}

	// Use the ChatGPT backend API with /codex path
	baseURL := "https://chatgpt.com/backend-api/codex"
	if config.ProviderURL != "" {
		baseURL = config.ProviderURL
	}

	if !isCodexDestination(baseURL) {
		return nil, fmt.Errorf("untrusted Codex OAuth destination")
	}

	// Build custom HTTP client with required headers.
	httpClient := createCodexHTTPClient(config.TLSSkipVerify, config.StreamingHTTP)
	transport := httpClient.Transport.(*codexTransport)
	transport.userAgent = config.UserAgent
	transport.base = wrapProviderTransport(transport.base, config)

	var opts []openai.Option
	opts = append(opts, openai.WithUserAgent(config.UserAgent))
	opts = append(opts, openai.WithAPIKey(token))
	opts = append(opts, openai.WithBaseURL(baseURL))
	opts = append(opts, openai.WithUseResponsesAPI())
	// The Codex backend speaks only the Responses API, and
	// buildCodexProviderOptions always attaches ResponsesProviderOptions.
	// Force the Responses wire for every model so unknown model IDs do
	// not fall back to the chat-completions model and reject the options.
	opts = append(opts, openai.WithResponsesAPIFunc(func(string) bool { return true }))
	opts = append(opts, openai.WithHTTPClient(httpClient))

	provider, err := openai.New(opts...)
	if err != nil {
		return nil, wrapProviderErr("OpenAI Codex", "provider", err)
	}

	model, err := provider.LanguageModel(ctx, modelName)
	if err != nil {
		return nil, wrapProviderErr("OpenAI Codex", "model", err)
	}

	providerOpts := buildCodexProviderOptions(config, modelName)

	return &ProviderResult{
		Model:               model,
		ProviderOptions:     providerOpts,
		SkipMaxOutputTokens: true,
		IsOAuth:             true,
	}, nil
}

// buildCodexProviderOptions returns fantasy.ProviderOptions configured for
// OpenAI Codex API. The Codex API requires the system prompt to be passed
// as 'instructions' rather than as a system message.
func buildCodexProviderOptions(config *ProviderConfig, modelName string) fantasy.ProviderOptions {
	store := false
	opts := &openai.ResponsesProviderOptions{
		Store: &store,
	}

	if config.SystemPrompt != "" {
		opts.Instructions = &config.SystemPrompt
	}

	opts.ReasoningEffort = thinkingLevelToReasoningEffort(config.ThinkingLevel)

	return fantasy.ProviderOptions{openai.Name: opts}
}

// detectCodexModelFamily determines the model family from the model name
func detectCodexModelFamily(modelName string) string {
	modelName = strings.ToLower(modelName)
	if strings.Contains(modelName, "spark") {
		return "gpt-codex-spark"
	}
	if strings.Contains(modelName, "codex-mini") || strings.Contains(modelName, "mini-latest") {
		return "gpt-codex-mini"
	}
	if strings.Contains(modelName, "codex") {
		return "gpt-codex"
	}
	return ""
}

// createCodexHTTPClient creates an HTTP client with headers required for ChatGPT/Codex API
func createCodexHTTPClient(skipVerify bool, configs ...StreamingHTTPConfig) *http.Client {
	var config StreamingHTTPConfig
	if len(configs) > 0 {
		config = configs[0]
	}
	return &http.Client{
		Transport: &codexTransport{base: newStreamingTransport(skipVerify, config)},
	}
}

// codexTransport is a custom RoundTripper that adds ChatGPT/Codex specific headers.
// It caches the loaded OAuth credentials keyed by credentials.json's path,
// mtime, and size so repeated requests avoid reading and parsing the file
// unless credentials.json changed on disk or the token is within the refresh
// window.
type codexTransport struct {
	userAgent string
	base      http.RoundTripper

	mu          sync.Mutex
	cachedPath  string
	cachedMtime time.Time
	cachedSize  int64
	cachedCreds *auth.OpenAICredentials
}

// isCodexDestination restricts OAuth credentials to the ChatGPT Codex backend.
func isCodexDestination(destination string) bool {
	u, err := url.Parse(destination)
	if err != nil || u.Scheme != "https" || u.User != nil ||
		(u.Host != "chatgpt.com" && u.Host != "chatgpt.com:443") {
		return false
	}
	p := strings.TrimSuffix(u.Path, "/")
	return u.EscapedPath() == u.Path && path.Clean(p) == p &&
		(p == "/backend-api/codex" || strings.HasPrefix(p, "/backend-api/codex/"))
}

func (t *codexTransport) loadCredentials() (*auth.OpenAICredentials, error) {
	cm, err := auth.NewCredentialManager()
	if err != nil {
		return nil, fmt.Errorf("initialize Codex credential manager: %w", err)
	}
	cm = cm.WithUserAgent(t.userAgent)
	credPath := cm.CredentialsPath()
	info, statErr := os.Stat(credPath)

	t.mu.Lock()
	defer t.mu.Unlock()
	if statErr == nil && t.cachedCreds != nil &&
		t.cachedPath == credPath &&
		t.cachedMtime.Equal(info.ModTime()) &&
		t.cachedSize == info.Size() &&
		!t.cachedCreds.NeedsRefresh() {
		return t.cachedCreds, nil
	}

	creds, err := cm.GetValidOpenAICredentials()
	if err != nil {
		t.cachedCreds = nil
		return nil, fmt.Errorf("load valid Codex credentials: %w", err)
	}
	// Record the pre-read fingerprint so a concurrent replacement of
	// credentials.json during the load leaves a fingerprint mismatch and
	// forces the next request to reload the newer file.
	if statErr == nil {
		t.cachedPath = credPath
		t.cachedMtime = info.ModTime()
		t.cachedSize = info.Size()
		t.cachedCreds = creds
	} else {
		t.cachedCreds = nil
	}
	return creds, nil
}

func (t *codexTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Check every request, including redirects, before loading or sending credentials.
	if !isCodexDestination(req.URL.String()) {
		return nil, fmt.Errorf("untrusted Codex OAuth destination")
	}
	creds, err := t.loadCredentials()
	if err != nil {
		return nil, err
	}
	if creds.Type != "oauth" {
		return nil, fmt.Errorf("codex OAuth credentials not available")
	}
	if creds.AccessToken == "" {
		return nil, fmt.Errorf("codex OAuth access token is empty")
	}
	newReq := req.Clone(req.Context())

	// Add required headers for ChatGPT/Codex API
	// These headers mimic the official pi client to avoid Cloudflare blocking
	newReq.Header.Set("Authorization", "Bearer "+creds.AccessToken)
	newReq.Header.Del("chatgpt-account-id")
	if creds.AccountID != "" {
		newReq.Header.Set("chatgpt-account-id", creds.AccountID)
	}
	newReq.Header.Set("originator", "kit")
	newReq.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
	newReq.Header.Set("OpenAI-Beta", "responses=experimental")
	newReq.Header.Set("Accept", "text/event-stream")
	newReq.Header.Set("Accept-Language", "en-US,en;q=0.9")
	newReq.Header.Set("Cache-Control", "no-cache")
	newReq.Header.Set("Pragma", "no-cache")

	return t.base.RoundTrip(newReq)
}

// createCopilotHTTPClient returns an HTTP client that injects Copilot-specific
// authorization and client metadata headers. The token and expiry are cached in
// the transport so streaming requests do not hit credentials.json on every
// RoundTrip; the credential manager is consulted only near expiry.
func createCopilotHTTPClient(token string, expiresAt int64, skipVerify bool, configs ...StreamingHTTPConfig) *http.Client {
	var config StreamingHTTPConfig
	if len(configs) > 0 {
		config = configs[0]
	}
	return &http.Client{
		Transport: &copilotTransport{
			base:      newStreamingTransport(skipVerify, config),
			token:     token,
			expiresAt: expiresAt,
		},
	}
}

// copilotTransport decorates requests for api.githubcopilot.com.
//
// It owns a cached Copilot access token. When the token is still valid, the hot
// path is in-memory only. Near expiry it refreshes through CredentialManager,
// which updates both the cache here and credentials.json.
type copilotTransport struct {
	userAgent string
	base      http.RoundTripper
	token     string
	expiresAt int64
	mu        sync.Mutex
}

func (t *copilotTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	token := t.cachedToken(req.Context())

	newReq := req.Clone(req.Context())
	newReq.Header.Set("Authorization", "Bearer "+token)
	newReq.Header.Set("Copilot-Integration-Id", copilotIntegrationID)
	newReq.Header.Set("Editor-Version", copilotEditorVersion)
	newReq.Header.Set("Editor-Plugin-Version", copilotEditorPluginVersion)
	newReq.Header.Set("Openai-Intent", copilotOpenAIIntent)
	newReq.Header.Set("User-Agent", copilotUserAgent)
	newReq.Header.Set("X-GitHub-Api-Version", copilotGitHubAPIVersion)

	return t.base.RoundTrip(newReq)
}

// cachedToken returns the cached token unless it is within the five-minute
// refresh window. Refresh errors fall back to the last token so the request can
// surface any authoritative auth failure from the Copilot API.
func (t *copilotTransport) cachedToken(ctx context.Context) string {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.expiresAt == 0 || time.Now().Unix() < t.expiresAt-300 {
		return t.token
	}

	cm, err := auth.NewCredentialManager()
	if err == nil {
		cm = cm.WithUserAgent(t.userAgent)
	}
	if err != nil {
		return t.token
	}

	fresh, err := cm.GetValidCopilotAccessTokenContext(ctx)
	if err != nil || fresh == "" {
		return t.token
	}

	t.token = fresh
	if creds, err := cm.GetCopilotCredentials(); err == nil && creds != nil && creds.CopilotAccessToken == fresh {
		t.expiresAt = creds.ExpiresAt
	}
	return t.token
}

func createGoogleProvider(ctx context.Context, config *ProviderConfig, modelName string) (*ProviderResult, error) {
	googleEnv := []string{"GOOGLE_API_KEY", "GEMINI_API_KEY", "GOOGLE_GENERATIVE_AI_API_KEY"}
	apiKey := resolveAPIKey(config.ProviderAPIKey, "google", googleEnv)
	if apiKey == "" {
		return nil, missingKeyError("google", "Google", googleEnv)
	}

	var opts []google.Option
	opts = append(opts, google.WithUserAgent(config.UserAgent), google.WithHTTPClient(geminiHTTPClient(config, "")))
	opts = append(opts, google.WithGeminiAPIKey(apiKey))

	provider, err := google.New(opts...)
	if err != nil {
		return nil, wrapProviderErr("Google", "provider", err)
	}

	model, err := provider.LanguageModel(ctx, modelName)
	if err != nil {
		return nil, wrapProviderErr("Google", "model", err)
	}

	return &ProviderResult{Model: model}, nil
}

// createAzureProvider builds the Azure OpenAI provider. providerID is the
// registry ID the user selected ("azure" or "azure-cognitive-services") so a
// key stored under either ID is found; both share the same env fallback.
func createAzureProvider(ctx context.Context, config *ProviderConfig, providerID, modelName string) (*ProviderResult, error) {
	apiKey := resolveAPIKey(config.ProviderAPIKey, providerID, []string{"AZURE_OPENAI_API_KEY"})
	if apiKey == "" {
		return nil, missingKeyError(providerID, "Azure OpenAI", []string{"AZURE_OPENAI_API_KEY"})
	}

	baseURL := config.ProviderURL
	if baseURL == "" {
		baseURL = os.Getenv("AZURE_OPENAI_BASE_URL")
	}
	if baseURL == "" {
		return nil, fmt.Errorf("azure OpenAI base URL not provided, use --provider-url flag or AZURE_OPENAI_BASE_URL environment variable")
	}

	var opts []azure.Option
	opts = append(opts, azure.WithUserAgent(config.UserAgent), azure.WithHTTPClient(providerHTTPClient(createHTTPClientWithTLSConfig(config.TLSSkipVerify), config)))
	opts = append(opts, azure.WithAPIKey(apiKey))
	opts = append(opts, azure.WithBaseURL(baseURL))

	provider, err := azure.New(opts...)
	if err != nil {
		return nil, wrapProviderErr("Azure OpenAI", "provider", err)
	}

	model, err := provider.LanguageModel(ctx, modelName)
	if err != nil {
		return nil, wrapProviderErr("Azure OpenAI", "model", err)
	}

	return &ProviderResult{Model: model}, nil
}

// createOpenRouterProvider attaches native named effort options for OpenRouter.
func createOpenRouterProvider(ctx context.Context, config *ProviderConfig, modelName string) (*ProviderResult, error) {
	apiKey := resolveAPIKey(config.ProviderAPIKey, "openrouter", []string{"OPENROUTER_API_KEY"})
	if apiKey == "" {
		return nil, missingKeyError("openrouter", "OpenRouter", []string{"OPENROUTER_API_KEY"})
	}

	var opts []openrouter.Option
	opts = append(opts, openrouter.WithUserAgent(config.UserAgent), openrouter.WithHTTPClient(providerHTTPClient(createHTTPClientWithTLSConfig(config.TLSSkipVerify), config)))
	opts = append(opts, openrouter.WithAPIKey(apiKey))

	provider, err := openrouter.New(opts...)
	if err != nil {
		return nil, wrapProviderErr("OpenRouter", "provider", err)
	}

	model, err := provider.LanguageModel(ctx, modelName)
	if err != nil {
		return nil, wrapProviderErr("OpenRouter", "model", err)
	}

	var providerOpts fantasy.ProviderOptions
	if config.ThinkingLevel != "" && config.ThinkingLevel != ThinkingOff {
		effort := openrouter.ReasoningEffort(config.ThinkingLevel)
		providerOpts = openrouter.NewProviderOptions(&openrouter.ProviderOptions{Reasoning: &openrouter.ReasoningOptions{Effort: &effort}})
	}
	return &ProviderResult{Model: model, ProviderOptions: providerOpts}, nil
}

// bedrockCredentials returns the Bedrock API key stored in Kit's credentials
// file (by 'kit auth login amazon-bedrock') and its region.
//
// The region is the one stored with the key, since a key belongs to one
// account and region, else AWS_REGION, else AWS_DEFAULT_REGION. One of them
// must be set: with a key, the AWS shared config is not read, and the
// provider would otherwise send the requests to a region the user did not
// choose. Without a stored key, both are empty and the AWS SDK resolves
// credentials and region as before.
func bedrockCredentials() (apiKey, region string, err error) {
	apiKey, region = auth.LookupStoredAPIKeyWithRegion("amazon-bedrock")
	if apiKey == "" {
		return "", "", nil
	}
	region = firstNonEmpty(region, os.Getenv("AWS_REGION"), os.Getenv("AWS_DEFAULT_REGION"))
	if region == "" {
		return "", "", fmt.Errorf("no AWS region for the Bedrock API key stored in Kit: store the key with 'kit auth login amazon-bedrock --region <region>', or set AWS_REGION")
	}
	return apiKey, region, nil
}

// bearerTokenRoundTripper replaces the bearer token of a request with a
// fixed one. A request without an Authorization header is left alone, so a
// redirect to another host, which the HTTP client strips of the header,
// does not get the token back.
type bearerTokenRoundTripper struct {
	base  http.RoundTripper
	token string
}

// RoundTrip sends req with the fixed token as its bearer token, if req has
// an Authorization header. It sends any other request unchanged.
func (b *bearerTokenRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Header.Get("Authorization") != "" {
		req = req.Clone(req.Context())
		req.Header.Set("Authorization", "Bearer "+b.token)
	}
	return b.base.RoundTrip(req)
}

// withBearerToken returns a copy of client that sends token as the bearer
// token of its requests.
func withBearerToken(client *http.Client, token string) *http.Client {
	wrapped := http.Client{}
	if client != nil {
		wrapped = *client
	}
	base := wrapped.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	wrapped.Transport = &bearerTokenRoundTripper{base: base, token: token}
	return &wrapped
}

// createBedrockProvider creates the Amazon Bedrock provider. A Bedrock API
// key stored in Kit is sent as a bearer token, to the key's region. Without
// one, the AWS SDK finds the credentials and the region:
// AWS_BEARER_TOKEN_BEDROCK, else its default chain (environment, shared
// config, SSO).
func createBedrockProvider(ctx context.Context, config *ProviderConfig, modelName string) (*ProviderResult, error) {
	apiKey, region, err := bedrockCredentials()
	if err != nil {
		return nil, err
	}
	httpClient := providerHTTPClient(createHTTPClientWithTLSConfig(config.TLSSkipVerify), config)

	var opts []bedrock.Option
	opts = append(opts, bedrock.WithUserAgent(config.UserAgent))
	if apiKey != "" {
		opts = append(opts, bedrock.WithAPIKey(apiKey), bedrock.WithRegion(region))
		// The AWS SDK reads AWS_BEARER_TOKEN_BEDROCK by itself and would
		// send that instead. A stored key takes precedence over the
		// environment, as for every other provider, so the transport sets it
		// on each request.
		httpClient = withBearerToken(httpClient, apiKey)
	}
	if os.Getenv("DEBUG") != "" || os.Getenv("KIT_DEBUG") != "" {
		source := "the AWS SDK (AWS_BEARER_TOKEN_BEDROCK or the default chain)"
		if apiKey != "" {
			source = "the key stored in Kit's credentials file"
		}
		fmt.Fprintf(os.Stderr, "Using Bedrock credentials from: %s\n", source)
	}
	opts = append(opts, bedrock.WithHTTPClient(httpClient))

	provider, err := bedrock.New(opts...)
	if err != nil {
		return nil, wrapProviderErr("Bedrock", "provider", err)
	}

	model, err := provider.LanguageModel(ctx, modelName)
	if err != nil {
		return nil, wrapProviderErr("Bedrock", "model", err)
	}

	// Bedrock runs Anthropic's models, so requests follow the rules of the
	// native provider: temperature and top_p are not sent together, and the
	// thinking level sets the thinking options. Prompt caching is on for the
	// Claude models the catalog lists; a model that is not in the catalog
	// gets no cache markers and no thinking options.
	clearConflictingAnthropicSamplingParams(config)
	info := GetGlobalRegistry().LookupModel("amazon-bedrock", modelName)

	return &ProviderResult{
		Model:               model,
		ProviderOptions:     buildAnthropicProviderOptionsFor(config, "amazon-bedrock", modelName),
		MessageCacheControl: info != nil && info.CacheType() == "anthropic-ephemeral",
	}, nil
}

// createVercelProvider attaches native named effort options for the gateway.
func createVercelProvider(ctx context.Context, config *ProviderConfig, modelName string) (*ProviderResult, error) {
	apiKey := resolveAPIKey(config.ProviderAPIKey, "vercel", []string{"VERCEL_API_KEY"})
	if apiKey == "" {
		return nil, missingKeyError("vercel", "Vercel", []string{"VERCEL_API_KEY"})
	}

	var opts []vercel.Option
	opts = append(opts, vercel.WithUserAgent(config.UserAgent), vercel.WithHTTPClient(providerHTTPClient(createHTTPClientWithTLSConfig(config.TLSSkipVerify), config)))
	opts = append(opts, vercel.WithAPIKey(apiKey))

	if config.ProviderURL != "" {
		opts = append(opts, vercel.WithBaseURL(config.ProviderURL))
	}

	provider, err := vercel.New(opts...)
	if err != nil {
		return nil, wrapProviderErr("Vercel", "provider", err)
	}

	model, err := provider.LanguageModel(ctx, modelName)
	if err != nil {
		return nil, wrapProviderErr("Vercel", "model", err)
	}

	var providerOpts fantasy.ProviderOptions
	if config.ThinkingLevel != "" && config.ThinkingLevel != ThinkingOff {
		effort := vercel.ReasoningEffort(config.ThinkingLevel)
		providerOpts = vercel.NewProviderOptions(&vercel.ProviderOptions{Reasoning: &vercel.ReasoningOptions{Effort: &effort}})
	}
	return &ProviderResult{Model: model, ProviderOptions: providerOpts}, nil
}

// createCustomProvider resolves endpoint overrides and forwards compatible chat options.
// modelInfo is the registry entry resolved by createProvider (exact lookup,
// then a case-insensitive fallback); it may be nil for an unknown model.
func createCustomProvider(ctx context.Context, config *ProviderConfig, modelName string, modelInfo *ModelInfo) (*ProviderResult, error) {
	// Resolve base URL: per-model override > global provider-url flag/config
	baseURL := config.ProviderURL
	if modelInfo != nil && modelInfo.BaseURL != "" {
		baseURL = modelInfo.BaseURL
	}

	if baseURL == "" {
		return nil, fmt.Errorf("custom provider requires --provider-url or a baseUrl in the model config")
	}

	apiKey := config.ProviderAPIKey
	if modelInfo != nil && modelInfo.APIKey != "" {
		apiKey = modelInfo.APIKey
	}
	if apiKey == "" {
		apiKey = resolveAPIKey("", "custom", []string{"CUSTOM_API_KEY"})
	}
	if apiKey == "" {
		// Many local/custom endpoints don't require a key; use a placeholder.
		apiKey = "custom"
	}

	// <think> tag extraction is handled transparently at the agent layer,
	// so no provider-level hooks are needed here.
	var opts []openaicompat.Option
	opts = append(opts, openaicompat.WithUserAgent(config.UserAgent), openaicompat.WithHTTPClient(providerHTTPClient(createHTTPClientWithTLSConfig(config.TLSSkipVerify), config)))
	opts = append(opts, openaicompat.WithBaseURL(baseURL))
	opts = append(opts, openaicompat.WithAPIKey(apiKey))
	opts = append(opts, openaicompat.WithName("custom"))

	p, err := openaicompat.New(opts...)
	if err != nil {
		return nil, wrapProviderErr("custom", "provider", err)
	}

	apiModelName := modelName
	if modelInfo != nil && modelInfo.APIModelName != "" {
		apiModelName = modelInfo.APIModelName
	}

	model, err := p.LanguageModel(ctx, apiModelName)
	if err != nil {
		return nil, wrapProviderErr("custom", "model", err)
	}

	var providerOpts fantasy.ProviderOptions
	if modelInfo == nil || modelInfo.Reasoning {
		providerOpts = chatEffortOptions(config.ThinkingLevel, "custom")
	}
	return &ProviderResult{Model: model, ProviderOptions: providerOpts}, nil
}

func createOllamaProvider(ctx context.Context, config *ProviderConfig, modelName string) (*ProviderResult, error) {
	baseURL := "http://localhost:11434"
	if host := os.Getenv("OLLAMA_HOST"); host != "" {
		baseURL = host
	}
	if config.ProviderURL != "" {
		baseURL = config.ProviderURL
	}

	// Pre-load model with GPU fallback
	loadingResult, err := loadOllamaModelWithFallback(ctx, baseURL, modelName, config)
	var loadingMessage string
	if err != nil {
		loadingMessage = ""
	} else {
		loadingMessage = loadingResult.Message
	}

	// Use openaicompat provider pointed at Ollama's OpenAI-compatible endpoint
	ollamaAPIBase := strings.TrimRight(baseURL, "/") + "/v1"

	var opts []openaicompat.Option
	opts = append(opts, openaicompat.WithUserAgent(config.UserAgent), openaicompat.WithHTTPClient(providerHTTPClient(createHTTPClientWithTLSConfig(config.TLSSkipVerify), config)))
	opts = append(opts, openaicompat.WithBaseURL(ollamaAPIBase))
	opts = append(opts, openaicompat.WithName("ollama"))

	if config.ProviderAPIKey != "" {
		opts = append(opts, openaicompat.WithAPIKey(config.ProviderAPIKey))
	} else {
		// Ollama doesn't require an API key, but the openaicompat provider might need one
		opts = append(opts, openaicompat.WithAPIKey("ollama"))
	}

	provider, err := openaicompat.New(opts...)
	if err != nil {
		return nil, wrapProviderErr("Ollama", "provider", err)
	}

	model, err := provider.LanguageModel(ctx, modelName)
	if err != nil {
		return nil, wrapProviderErr("Ollama", "model", err)
	}

	return &ProviderResult{
		Model:   model,
		Message: loadingMessage,
	}, nil
}

// OllamaLoadingResult contains the result of model loading with actual settings used.
type OllamaLoadingResult struct {
	Message string
}

// loadOllamaModelWithFallback loads an Ollama model with GPU settings and automatic CPU fallback
func loadOllamaModelWithFallback(ctx context.Context, baseURL, modelName string, config *ProviderConfig) (*OllamaLoadingResult, error) {
	client := providerHTTPClient(createHTTPClientWithTLSConfig(config.TLSSkipVerify), config)

	// Phase 1: Check if model exists locally
	if err := checkOllamaModelExists(client, baseURL, modelName); err != nil {
		// Phase 2: Pull model if not found
		if err := pullOllamaModel(ctx, client, baseURL, modelName, config.ProgressReaderFunc); err != nil {
			return nil, fmt.Errorf("failed to pull model %s: %v", modelName, err)
		}
	}

	// Phase 3: Warmup the model
	options := buildOllamaOptions(config)
	_, err := loadOllamaModelWithOptions(ctx, client, baseURL, modelName, options)
	if err != nil {
		// Phase 4: Fallback to CPU if GPU memory insufficient
		if isGPUMemoryError(err) {
			cpuOptions := make(map[string]any)
			maps.Copy(cpuOptions, options)
			cpuOptions["num_gpu"] = 0

			_, cpuErr := loadOllamaModelWithOptions(ctx, client, baseURL, modelName, cpuOptions)
			if cpuErr != nil {
				return nil, fmt.Errorf("failed to load model on GPU (%v) and CPU fallback failed (%v)", err, cpuErr)
			}

			return &OllamaLoadingResult{
				Message: "Insufficient GPU memory, falling back to CPU inference",
			}, nil
		}
		return nil, err
	}

	return &OllamaLoadingResult{
		Message: "Model loaded successfully on GPU",
	}, nil
}

func buildOllamaOptions(config *ProviderConfig) map[string]any {
	options := make(map[string]any)
	if config.Temperature != nil {
		options["temperature"] = *config.Temperature
	}
	if config.TopP != nil {
		options["top_p"] = *config.TopP
	}
	if config.TopK != nil {
		options["top_k"] = int(*config.TopK)
	}
	if config.FrequencyPenalty != nil {
		options["frequency_penalty"] = *config.FrequencyPenalty
	}
	if config.PresencePenalty != nil {
		options["presence_penalty"] = *config.PresencePenalty
	}
	if len(config.StopSequences) > 0 {
		options["stop"] = config.StopSequences
	}
	if config.MaxTokens > 0 {
		options["num_predict"] = config.MaxTokens
	}
	if config.NumGPU != nil {
		options["num_gpu"] = int(*config.NumGPU)
	}
	if config.MainGPU != nil {
		options["main_gpu"] = int(*config.MainGPU)
	}
	return options
}

func checkOllamaModelExists(client *http.Client, baseURL, modelName string) error {
	reqBody := map[string]string{"model": modelName}
	jsonBody, _ := json.Marshal(reqBody)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "POST", baseURL+"/api/show", bytes.NewBuffer(jsonBody))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("model not found locally")
	}
	return nil
}

func pullOllamaModel(ctx context.Context, client *http.Client, baseURL, modelName string, progressFn func(io.Reader) io.ReadCloser) error {
	reqBody := map[string]string{"name": modelName}
	jsonBody, _ := json.Marshal(reqBody)

	pullCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	req, err := http.NewRequestWithContext(pullCtx, "POST", baseURL+"/api/pull", bytes.NewBuffer(jsonBody))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("failed to pull model (status %d): %s", resp.StatusCode, string(body))
	}

	if progressFn != nil {
		pr := progressFn(resp.Body)
		defer func() { _ = pr.Close() }()
		_, err = io.ReadAll(pr)
	} else {
		_, err = io.ReadAll(resp.Body)
	}
	return err
}

func loadOllamaModelWithOptions(ctx context.Context, client *http.Client, baseURL, modelName string, options map[string]any) (map[string]any, error) {
	warmupOptions := make(map[string]any)
	maps.Copy(warmupOptions, options)
	warmupOptions["num_predict"] = 1

	reqBody := map[string]any{
		"model":   modelName,
		"prompt":  "Hello",
		"stream":  false,
		"options": warmupOptions,
	}

	jsonBody, _ := json.Marshal(reqBody)

	warmupCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(warmupCtx, "POST", baseURL+"/api/generate", bytes.NewBuffer(jsonBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("warmup request failed (status %d): %s", resp.StatusCode, string(body))
	}

	_, err = io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	return options, nil
}

func isGPUMemoryError(err error) bool {
	errStr := strings.ToLower(err.Error())
	return strings.Contains(errStr, "out of memory") ||
		strings.Contains(errStr, "insufficient memory") ||
		strings.Contains(errStr, "cuda out of memory") ||
		strings.Contains(errStr, "gpu memory")
}

// createHTTPClientWithTLSConfig creates an HTTP client with optional TLS skip verify
func createHTTPClientWithTLSConfig(skipVerify bool) *http.Client {
	if !skipVerify {
		return &http.Client{}
	}

	transport := &http.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true,
		},
	}

	return &http.Client{
		Transport: transport,
	}
}

// createOAuthHTTPClient creates an HTTP client that adds OAuth headers for Anthropic API
func createOAuthHTTPClient(accessToken string, skipVerify bool) *http.Client {
	var base = http.DefaultTransport
	if skipVerify {
		base = &http.Transport{
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify: true,
			},
		}
	}

	return &http.Client{
		Transport: &oauthTransport{
			accessToken: accessToken,
			base:        base,
		},
	}
}

type oauthTransport struct {
	userAgent   string
	accessToken string
	base        http.RoundTripper

	mu          sync.Mutex
	cachedPath  string
	cachedMtime time.Time
	cachedSize  int64
	cachedCreds *auth.AnthropicCredentials
}

func (t *oauthTransport) resolveToken() string {
	cm, err := auth.NewCredentialManager()
	if err != nil {
		return t.accessToken
	}
	cm = cm.WithUserAgent(t.userAgent)
	credPath := cm.CredentialsPath()
	info, statErr := os.Stat(credPath)

	t.mu.Lock()
	defer t.mu.Unlock()
	if statErr == nil && t.cachedCreds != nil &&
		t.cachedPath == credPath &&
		t.cachedMtime.Equal(info.ModTime()) &&
		t.cachedSize == info.Size() &&
		!t.cachedCreds.NeedsRefresh() {
		if t.cachedCreds.Type == "api_key" && t.cachedCreds.APIKey != "" {
			return t.cachedCreds.APIKey
		}
		if t.cachedCreds.AccessToken != "" {
			return t.cachedCreds.AccessToken
		}
	}

	fresh, err := cm.GetValidAccessToken()
	if err != nil || fresh == "" {
		return t.accessToken
	}
	if creds, err := cm.GetAnthropicCredentials(); err == nil && creds != nil {
		// Record the pre-read fingerprint so a concurrent replacement of
		// credentials.json during the load leaves a mismatch and reloads on
		// the next request.
		if statErr == nil {
			t.cachedPath = credPath
			t.cachedMtime = info.ModTime()
			t.cachedSize = info.Size()
			t.cachedCreds = creds
		}
	}
	return fresh
}

func (t *oauthTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Resolve the freshest available token. The credential manager
	// automatically refreshes tokens nearing expiry (5-minute buffer).
	// This keeps long-lived sessions (e.g. ACP) working across token
	// renewals. Falls back to the originally-provided token if the
	// credential manager is unavailable.
	token := t.resolveToken()

	newReq := req.Clone(req.Context())
	newReq.Header.Del("x-api-key")
	newReq.Header.Set("Authorization", "Bearer "+token)
	newReq.Header.Set("anthropic-beta", "oauth-2025-04-20")
	newReq.Header.Set("anthropic-version", "2023-06-01")

	if req.Method == "POST" && strings.Contains(req.URL.Path, "/v1/messages") && req.Body != nil {
		body, err := io.ReadAll(req.Body)
		if err == nil {
			modifiedBody, err := t.injectClaudeCodePrompt(body)
			if err == nil {
				newReq.Body = io.NopCloser(bytes.NewReader(modifiedBody))
				newReq.ContentLength = int64(len(modifiedBody))
			}
		}
	}

	return t.base.RoundTrip(newReq)
}

func (t *oauthTransport) injectClaudeCodePrompt(body []byte) ([]byte, error) {
	// Decode top-level fields as json.RawMessage so messages, tool definitions,
	// and base64 image payloads are kept verbatim instead of decoded into
	// generic maps and re-marshaled on every step.
	var data map[string]json.RawMessage
	if err := json.Unmarshal(body, &data); err != nil {
		return body, nil
	}

	systemRaw, hasSystem := data["system"]
	if !hasSystem || len(bytes.TrimSpace(systemRaw)) == 0 || bytes.Equal(bytes.TrimSpace(systemRaw), []byte("null")) {
		encoded, err := json.Marshal(ClaudeCodePrompt)
		if err != nil {
			return body, err
		}
		data["system"] = encoded
		return json.Marshal(data)
	}

	trimmed := bytes.TrimSpace(systemRaw)
	switch trimmed[0] {
	case '"':
		var system string
		if err := json.Unmarshal(trimmed, &system); err != nil {
			return body, nil
		}
		if system == ClaudeCodePrompt {
			return body, nil
		}
		encoded, err := json.Marshal([]map[string]string{
			{"type": "text", "text": ClaudeCodePrompt},
			{"type": "text", "text": system},
		})
		if err != nil {
			return body, err
		}
		data["system"] = encoded
	case '[':
		var blocks []json.RawMessage
		if err := json.Unmarshal(trimmed, &blocks); err != nil {
			return body, nil
		}
		if len(blocks) > 0 {
			var first struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(blocks[0], &first); err == nil && first.Text == ClaudeCodePrompt {
				return body, nil
			}
		}
		prefix, err := json.Marshal(map[string]string{"type": "text", "text": ClaudeCodePrompt})
		if err != nil {
			return body, err
		}
		updated := make([]json.RawMessage, 0, len(blocks)+1)
		updated = append(updated, prefix)
		updated = append(updated, blocks...)
		encoded, err := json.Marshal(updated)
		if err != nil {
			return body, err
		}
		data["system"] = encoded
	default:
		return body, nil
	}

	return json.Marshal(data)
}

// firstNonEmpty returns the first non-empty string from the arguments.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// providerSettings returns the registry entry for a provider, with the
// region and project from the `providers` config section. It returns the
// zero value for an unknown provider.
func providerSettings(id string) ProviderInfo {
	if info := GetGlobalRegistry().GetProviderInfo(id); info != nil {
		return *info
	}
	return ProviderInfo{}
}

func copilotHTTPClientWithIdentity(token string, expiresAt int64, config *ProviderConfig) *http.Client {
	client := createCopilotHTTPClient(token, expiresAt, config.TLSSkipVerify, config.StreamingHTTP)
	transport := client.Transport.(*copilotTransport)
	transport.userAgent = config.UserAgent
	transport.base = wrapProviderTransport(transport.base, config)
	return client
}

// wrapProviderTransport leaves the default transport and shared clients untouched.
func wrapProviderTransport(base http.RoundTripper, config *ProviderConfig) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	if config.HTTPTransport != nil {
		return config.HTTPTransport(base)
	}
	return base
}

// providerHTTPClient installs the embedder's wrapper inside Kit's HTTP policy.
func providerHTTPClient(base *http.Client, config *ProviderConfig) *http.Client {
	if config.HTTPTransport != nil {
		client := http.Client{}
		if base != nil {
			client = *base
		}
		client.Transport = wrapProviderTransport(client.Transport, config)
		base = &client
	}
	return httpclient.WithUserAgent(base, config.UserAgent)
}
