package kit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"charm.land/fantasy"

	"github.com/mark3labs/kit/internal/agent"
	"github.com/mark3labs/kit/internal/config"
	"github.com/mark3labs/kit/internal/core"
	"github.com/mark3labs/kit/internal/extensions"
	"github.com/mark3labs/kit/internal/kitsetup"
	"github.com/mark3labs/kit/internal/message"
	"github.com/mark3labs/kit/internal/models"
	"github.com/mark3labs/kit/internal/session"
	"github.com/mark3labs/kit/internal/skills"
	"github.com/mark3labs/kit/internal/toolargs"
	"github.com/mark3labs/kit/internal/tools"

	"github.com/spf13/viper"
)

// ContextFile represents a project context file (e.g. AGENTS.md) that was
// loaded during initialization and injected into the system prompt.
type ContextFile struct {
	Path    string // Absolute filesystem path.
	Content string // Full file content.
}

// Kit provides programmatic access to kit functionality, allowing
// integration of MCP tools and LLM interactions into Go applications. It manages
// agents, sessions, and model configurations.
type Kit struct {
	jobsMu     sync.Mutex
	jobState   *jobState
	jobsClosed bool
	turnGate   chan struct{}
	closeOnce  sync.Once
	closeDone  chan struct{}
	closeErr   error

	agent   *agent.Agent
	session SessionManager
	// modelString is the model in use, as "provider/model". setModelLocked
	// is its only writer after New, and it writes with modelMu held. Reads
	// that can run on another goroutine go through GetModelString, which
	// takes modelMu. They must not take promptOptsMu: applyPromptOptions
	// holds it for a whole PromptWithOptions turn, and extension code that
	// runs inside the turn reads the model.
	modelMu     sync.RWMutex
	modelString string
	// endpointProvider is the provider the provider-url, provider-api-key
	// and provider-wire overrides belong to: the provider of the model that
	// was active when those overrides were configured. A model switch to a
	// different provider must not carry them along, or every provider would
	// be pointed at the endpoint of the first one. Empty means no override
	// is configured.
	endpointProvider string
	// shell is the effective shell of this instance, resolved from the SDK
	// option and the configuration store at construction. Subagents built
	// without an explicit tool set inherit it.
	shell []string
	// workDir is Options.WorkDir, kept so subagents inherit it.
	workDir string
	// coreToolOptions is Options.CoreToolOptions, kept so subagents
	// inherit it.
	coreToolOptions []ToolOption
	// explicitTodoStore is the TodoStore configured via CoreToolOptions.WithTodoStore,
	// if any. When non-nil, it takes precedence over session-backed todo storage.
	explicitTodoStore core.TodoStore
	// coreToolList is the resolved list of core tool names this instance
	// enabled. New always sets it (empty, not nil, when core tools are
	// disabled); nil means no limit. Subagents built without an explicit
	// tool set are limited to it.
	coreToolList []string
	// customTools is a copy of Options.Tools taken in New: the tools that
	// replaced the core tools, if any. Subagents built without an explicit
	// tool set get these. A copy, so a later change to the caller's Options
	// cannot widen what a subagent receives.
	customTools    []Tool
	events         *eventBus
	autoCompact    bool
	compactionOpts *CompactionOptions
	contextFiles   []*ContextFile
	skills         []*skills.Skill
	remoteSkills   []*Skill
	remoteDisabled map[string]bool
	remoteActive   map[string]string
	noRemoteSkills bool
	namedAgents    []*AgentDefinition // named agent definitions discovered at construction
	extRunner      *extensions.Runner
	bufferedLogger *tools.BufferedDebugLogger
	authHandler    MCPAuthHandler // OAuth handler for remote MCP servers (may need Close)
	opts           *Options       // stored for reload operations (skills, etc.)
	// providers is this instance's snapshot of Options.Providers, keyed by
	// normalized provider name. Taken in New so later changes to the caller's
	// map do not affect this Kit. Nil when no instance factories are set.
	providers map[string]ProviderFactory
	// decisionProviders is this instance's snapshot of
	// Options.DecisionProviders, keyed like providers.
	decisionProviders map[string]DecisionProviderFactory
	httpTransport     func(http.RoundTripper) http.RoundTripper
	// activeModelFromFactory is true when the active model was built by a
	// ProviderFactory. Set in New and SetModel.
	activeModelFromFactory bool
	modelMode              string
	mcpConfig              *config.Config // loaded MCP/server config, shared with subagents

	// v is this Kit instance's isolated configuration store. Each Kit owns its
	// own *viper.Viper (constructed via viper.New) so that runtime config
	// mutators (SetModel, SetThinkingLevel) and config reads do not clobber or
	// observe state from other Kit instances in the same process. When the CLI
	// constructs a Kit (Options.CLI != nil) this points at the process-global
	// store so cobra flag bindings remain in effect.
	v *viper.Viper

	// hasCustomSystemPrompt is true when the user explicitly configured a
	// system prompt (via --system-prompt flag, config file, or SDK option).
	// When false, per-model system prompts from modelSettings/customModels
	// can replace the default prompt on model switch.
	hasCustomSystemPrompt bool
	// systemPromptSource holds the raw configured value (file path or text)
	// when hasCustomSystemPrompt is true; empty when the built-in default is in use.
	systemPromptSource string
	// basePrompt holds the resolved base system prompt text (post file-load,
	// pre runtime-context composition) captured during New. Used by
	// RefreshSystemPrompt to recompose after skills/context-file mutations.
	// A model switch replaces it with the base prompt of the new model.
	// Protected by runtimeMu.
	basePrompt string
	// globalBasePrompt holds the base prompt before any per-model override:
	// the configured system prompt, or the built-in default when none is
	// configured. A model switch starts from it. Set in New, then constant.
	globalBasePrompt string

	// Hook registries — interception layer (see hooks.go).
	beforeToolCall  *hookRegistry[BeforeToolCallHook, BeforeToolCallResult]
	afterToolResult *hookRegistry[AfterToolResultHook, AfterToolResultResult]
	beforeTurn      *hookRegistry[BeforeTurnHook, BeforeTurnResult]
	afterTurn       *hookRegistry[AfterTurnHook, AfterTurnResult]
	contextPrepare  *hookRegistry[ContextPrepareHook, ContextPrepareResult]
	beforeCompact   *hookRegistry[BeforeCompactHook, BeforeCompactResult]
	stepContext     *hookRegistry[StepContextHook, context.Context]
	prepareStep     *hookRegistry[PrepareStepHook, PrepareStepResult]

	// lastInputTokens stores the API-reported input token count from the
	// most recent turn. Used by GetContextStats() to return accurate usage
	// instead of the text-based heuristic which misses system prompts,
	// tool definitions, etc.
	//
	// lastInputEstimate is the text-based estimate of the session messages
	// at the moment lastInputTokens was recorded. contextBaseline compares
	// it with the estimate of the present messages, so the count follows
	// messages that leave the active branch (undo, retry, tree navigation)
	// before the next API response. Both fields are guarded by
	// lastInputTokensMu; write them through setContextBaseline.
	lastInputTokensMu sync.RWMutex
	lastInputTokens   int
	lastInputEstimate int

	// subagentListeners holds per-tool-call event listeners registered via
	// SubscribeSubagent(). Keyed by toolCallID → *subagentListenerSet.
	subagentListeners sync.Map

	// subagents tracks the running in-process subagents so that they can be
	// listed and killed (see RunningSubagents and KillSubagent).
	subagents subagentRegistry

	subagentDepth      int
	maxSubagents       int
	maxNestedSubagents int
	subagentSemMu      sync.Mutex
	subagentSem        chan struct{}
	onSubagentSlotWait func()

	// skillCache holds skills discovered for this Kit instance.
	// Using a per-instance cache avoids cross-contamination when multiple
	// Kit instances exist in the same process.
	skillCache struct {
		skills []*skills.Skill
		mu     sync.RWMutex
	}

	// runtimeMu protects contextFiles and skills against concurrent runtime
	// mutations via AddSkill / RemoveSkill / AddContextFile etc. The fields
	// are read by composeSystemPrompt and several other accessors, so all
	// reads and writes after Kit construction must take this lock.
	runtimeMu     sync.RWMutex
	publicationMu sync.Mutex
	catalogueMu   sync.Mutex

	// steerCh is a buffered channel used to inject steering messages into
	// the running agent turn via the LLM library's PrepareStep. Created fresh for
	// each generate() call and set to nil when idle. Protected by steerMu.
	// All sends to steerCh happen while steerMu is held, so generate() can
	// close the turn and collect unconsumed messages without losing any.
	steerMu sync.Mutex
	steerCh chan agent.SteerMessage
	// leftoverSteer holds steer messages that no generation consumed: the
	// messages left in steerCh when a turn ended, and messages injected
	// while no turn was active. The next generate() call delivers them at
	// its first step, unless DrainSteer removes them first.
	leftoverSteer []agent.SteerMessage

	// promptOptsMu protects shared agent state that can be mutated at runtime
	// (model, thinking level, provider creds, extra tools). It serializes
	// writers so the apply/restore window of one call never races another, while
	// allowing concurrent readers of the extra-tool set.
	promptOptsMu sync.RWMutex

	// runtimeExtraTools holds native tools added via AddTools / SetExtraTools /
	// RemoveTools and via Options.ExtraTools at construction. Extension tools
	// are kept separately on the extension runner and recomposed with this
	// slice when either side changes.
	runtimeExtraTools []Tool
}

// Subscribe registers an EventListener that will be called for every lifecycle
// event emitted during Prompt(). Returns an unsubscribe function that removes
// the listener.
func (m *Kit) Subscribe(listener EventListener) func() {
	return m.events.subscribe(listener)
}

// --------------------------------------------------------------------------
// Narrow accessors
// --------------------------------------------------------------------------

// GetToolNames returns the names of all tools available to the agent.
func (m *Kit) GetToolNames() []string {
	agentTools := m.agent.GetTools()
	names := make([]string, len(agentTools))
	for i, t := range agentTools {
		names[i] = t.Info().Name
	}
	return names
}

func (m *Kit) effectiveMaxSubagents() int {
	if m.v == nil && m.maxSubagents == 0 && (m.opts == nil || m.opts.MaxSubagents == nil) {
		return 10
	}
	return m.maxSubagents
}

func (m *Kit) effectiveMaxNestedSubagents() int {
	if m.v == nil && m.maxNestedSubagents == 0 && (m.opts == nil || m.opts.MaxNestedSubagents == nil) {
		return 3
	}
	return m.maxNestedSubagents
}

func (m *Kit) acquireSubagentSlot(ctx context.Context) (func(), error) {
	limit := m.effectiveMaxSubagents()
	if m.subagentDepth == 1 {
		limit = m.effectiveMaxNestedSubagents()
	}
	// 0 means unlimited concurrency (matching max-steps convention).
	if limit == 0 {
		return func() {}, nil
	}

	m.subagentSemMu.Lock()
	if m.subagentSem == nil {
		m.subagentSem = make(chan struct{}, limit)
	}
	sem := m.subagentSem
	onWait := m.onSubagentSlotWait
	m.subagentSemMu.Unlock()

	select {
	case sem <- struct{}{}:
		return func() { <-sem }, nil
	default:
		if onWait != nil {
			onWait()
		}
		select {
		case sem <- struct{}{}:
			return func() { <-sem }, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// GetToolsForSubagent returns the tool set passed to a child subagent.
// When nested subagents are enabled (subagentDepth == 0 and maxNestedSubagents >= 0),
// the "subagent" tool is retained so the child subagent can spawn nested subagents.
// For depth >= 1, the "subagent" tool is excluded so nested subagents cannot spawn further.
func (m *Kit) GetToolsForSubagent() []Tool {
	var tools []Tool
	for _, t := range m.agent.GetTools() {
		if t.Info().Name == "subagent" {
			if m.subagentDepth >= 1 || m.effectiveMaxNestedSubagents() < 0 {
				continue
			}
		}
		tools = append(tools, t)
	}
	return tools
}

// AddTools additively registers native Go tools on the live host. Added tools
// persist for the session and become visible to the model at the next LLM
// step (see below).
// If a provided tool shares a name with a tool that is already in the
// extra-tool set, the new tool replaces the previous one (last-write-wins).
// Core tools and MCP tools are not affected.
//
// AddTools is safe to call while the agent is idle. If a turn is in progress
// ([Kit.IsGenerating] returns true), the change takes effect starting from the
// next LLM step of the current turn — a tool added from within a tool handler
// is callable by the model on its next step without waiting for a new turn.
func (m *Kit) AddTools(tools ...Tool) {
	m.promptOptsMu.Lock()
	defer m.promptOptsMu.Unlock()

	cur := m.runtimeExtraTools
	if len(cur) == 0 && len(tools) == 0 {
		return
	}

	replacements := make(map[string]Tool, len(tools))
	for _, t := range tools {
		replacements[t.Info().Name] = t
	}

	seen := make(map[string]struct{}, len(cur)+len(tools))
	merged := make([]Tool, 0, len(cur)+len(tools))
	for _, t := range cur {
		if r, ok := replacements[t.Info().Name]; ok {
			merged = append(merged, r)
		} else {
			merged = append(merged, t)
		}
		seen[t.Info().Name] = struct{}{}
	}
	for _, t := range tools {
		if _, ok := seen[t.Info().Name]; !ok {
			merged = append(merged, replacements[t.Info().Name])
			seen[t.Info().Name] = struct{}{}
		}
	}

	m.runtimeExtraTools = merged
	m.recomposeExtraTools()
}

// RemoveTools removes previously-added native Go tools by name. Core tools and
// MCP tools are unaffected. If any of the supplied names is not currently in
// the extra-tool set, an error is returned listing the missing names and no
// tools are removed.
//
// RemoveTools is safe to call while the agent is idle. If a turn is in
// progress, the tools are removed at the next LLM step.
func (m *Kit) RemoveTools(names ...string) error {
	m.promptOptsMu.Lock()
	defer m.promptOptsMu.Unlock()

	cur := m.runtimeExtraTools

	drop := make(map[string]struct{}, len(names))
	for _, n := range names {
		drop[n] = struct{}{}
	}

	missing := make(map[string]struct{}, len(names))
	for n := range drop {
		missing[n] = struct{}{}
	}

	kept := make([]Tool, 0, len(cur))
	for _, t := range cur {
		if _, ok := drop[t.Info().Name]; ok {
			delete(missing, t.Info().Name)
			continue
		}
		kept = append(kept, t)
	}

	if len(missing) > 0 {
		list := make([]string, 0, len(missing))
		for n := range missing {
			list = append(list, n)
		}
		sort.Strings(list)
		return fmt.Errorf("tool(s) not found: %s", strings.Join(list, ", "))
	}

	m.runtimeExtraTools = kept
	m.recomposeExtraTools()
	return nil
}

// SetExtraTools replaces the entire native extra-tool set in one call. Core
// tools and MCP tools are unaffected. Pass an empty slice to clear all
// extra tools.
//
// SetExtraTools is safe to call while the agent is idle. If a turn is in
// progress, the change takes effect starting from the next LLM step.
func (m *Kit) SetExtraTools(tools ...Tool) {
	m.promptOptsMu.Lock()
	defer m.promptOptsMu.Unlock()
	m.runtimeExtraTools = append([]Tool(nil), tools...)
	m.recomposeExtraTools()
}

// GetExtraTools returns a snapshot of the native extra tools that were added
// via AddTools / SetExtraTools / RemoveTools or Options.ExtraTools. Extension
// tools are not included. The returned slice is a copy; modifying it does not
// affect the tools registered on the host.
func (m *Kit) GetExtraTools() []Tool {
	m.promptOptsMu.RLock()
	defer m.promptOptsMu.RUnlock()
	if len(m.runtimeExtraTools) == 0 {
		return nil
	}
	return append([]Tool(nil), m.runtimeExtraTools...)
}

// recomposeExtraTools rebuilds the agent's extra-tool list from extension
// tools plus runtime native tools. Callers must hold promptOptsMu.
func (m *Kit) recomposeExtraTools() {
	var combined []Tool
	if m.extRunner != nil {
		extTools := extensions.ExtensionToolsAsLLMTools(m.extRunner.RegisteredTools(), m.extRunner)
		if len(extTools) > 0 {
			combined = make([]Tool, 0, len(extTools)+len(m.runtimeExtraTools))
			combined = append(combined, extTools...)
		}
	}
	combined = append(combined, m.runtimeExtraTools...)
	m.agent.SetExtraTools(combined)
}

// GetLoadingMessage returns the agent's startup info message (e.g. GPU
// fallback info), or empty string if none.
func (m *Kit) GetLoadingMessage() string {
	return m.agent.GetLoadingMessage()
}

// ProviderError returns the error that kept the model provider from being
// created when the instance was built with Options.AllowMissingCredentials.
// It is nil when the provider is usable. Use IsMissingCredentialsError to
// check whether the cause is an absent API key; other causes include a failed
// OAuth token refresh or an unsupported provider. A successful SetModel
// clears it.
func (m *Kit) ProviderError() error {
	return m.agent.ProviderError()
}

// GetLoadedServerNames returns the names of successfully loaded MCP servers.
// If MCP servers are still loading in the background, this returns only the
// servers that have completed loading so far.
func (m *Kit) GetLoadedServerNames() []string {
	return m.agent.GetLoadedServerNames()
}

// GetMCPToolCount returns the number of tools loaded from external MCP servers.
// If MCP servers are still loading in the background, this returns the count
// of tools loaded so far (may be 0).
func (m *Kit) GetMCPToolCount() int {
	return m.agent.GetMCPToolCount()
}

// GetMCPToolNames returns the prefixed names (serverName__toolName) of all
// tools currently loaded from external MCP servers. Returns nil when no MCP
// servers are configured or none have finished loading yet.
func (m *Kit) GetMCPToolNames() []string {
	return m.agent.GetMCPToolNames()
}

// WaitForMCPTools blocks until background MCP tool loading completes.
// Returns nil if no MCP servers are configured or if loading succeeded.
// Returns the loading error if all servers failed. Safe to call multiple times.
func (m *Kit) WaitForMCPTools() error {
	return m.agent.WaitForMCPTools()
}

// MCPToolsReady returns true if MCP tool loading has completed (or was never
// started). This is a non-blocking check useful for UI status display.
func (m *Kit) MCPToolsReady() bool {
	return m.agent.MCPToolsReady()
}

// MCPServerStatus describes the runtime state of a loaded MCP server.
type MCPServerStatus struct {
	// Name is the configured server name.
	Name string
	// ToolCount is the number of tools loaded from this server.
	ToolCount int
}

// AddMCPServer connects to a new MCP server at runtime and makes its tools
// available to the agent immediately. The server's tools are prefixed with the
// server name (e.g. "myserver__tool_name") to avoid naming conflicts, matching
// the behaviour of servers loaded at initialization.
//
// If mandatory tool discovery fails, returns zero tools and an error, and
// automatically closes and removes the failed connection without registering
// tools. Other servers remain available; retry with the same name is safe.
// Optional prompts and resources discovery is best-effort. A successful add
// with zero tools remains listed and can be removed.
//
// Returns the number of tools loaded from the server.
//
// AddMCPServer is safe to call while the agent is idle. If a turn is in
// progress ([Kit.IsGenerating] returns true), the new tools will be visible
// starting from the next LLM step.
//
// Example:
//
//	n, err := k.AddMCPServer(ctx, "github", kit.MCPServerConfig{
//	    Command: []string{"npx", "-y", "@modelcontextprotocol/server-github"},
//	    Environment: map[string]string{"GITHUB_TOKEN": os.Getenv("GITHUB_TOKEN")},
//	})
func (m *Kit) AddMCPServer(ctx context.Context, name string, cfg MCPServerConfig) (int, error) {
	cfg.DisableSkills = cfg.DisableSkills || m.noRemoteSkills
	count, err := m.agent.AddMCPServer(ctx, name, cfg)
	if err == nil {
		m.refreshRemoteSkills()
	}
	return count, err
}

// AddInProcessMCPServer connects an in-process mcp-go server and makes its
// tools available to the agent immediately. Unlike [AddMCPServer] with a
// command/URL config, this uses mcp-go's in-process transport — no subprocess
// is spawned and no network I/O occurs.
//
// The server must be a *[server.MCPServer] from github.com/mark3labs/mcp-go/server.
// Kit does not take ownership of the server's lifecycle; the caller is responsible
// for any cleanup when the server is no longer needed.
//
// Returns the number of tools loaded from the server.
//
// Example:
//
//	import (
//	    "github.com/mark3labs/mcp-go/mcp"
//	    "github.com/mark3labs/mcp-go/server"
//	)
//
//	mcpSrv := server.NewMCPServer("my-tools", "1.0.0",
//	    server.WithToolCapabilities(true),
//	)
//	mcpSrv.AddTool(mcp.NewTool("search_docs",
//	    mcp.WithDescription("Search documentation"),
//	    mcp.WithString("query", mcp.Required()),
//	), searchHandler)
//
//	n, err := k.AddInProcessMCPServer(ctx, "docs", mcpSrv)
func (m *Kit) AddInProcessMCPServer(ctx context.Context, name string, srv *MCPServer) (int, error) {
	cfg := MCPServerConfig{
		Type:            "inprocess",
		InProcessServer: srv,
	}
	return m.AddMCPServer(ctx, name, cfg)
}

// RemoveMCPServer disconnects an MCP server and removes all its tools from
// the agent. After this call the agent will no longer see or be able to call
// tools from the named server.
//
// RemoveMCPServer is safe to call while the agent is idle. If a turn is in
// progress, the tools are removed at the next LLM step. Any in-flight tool
// calls to the removed server will fail gracefully.
//
// Connected servers with zero tools can also be removed. All owned tools,
// prompts, resources, and subscriptions are removed.
// Returns an error if the named server is not currently loaded, including
// after automatic cleanup of a failed add.
func (m *Kit) RemoveMCPServer(name string) error {
	if err := m.agent.RemoveMCPServer(name); err != nil {
		return err
	}
	m.refreshRemoteSkills()
	return nil
}

// ListMCPServers returns the status of all currently loaded MCP servers,
// including successful zero-tool attachments (ToolCount is zero).
// The returned slice is a snapshot; it is safe to read concurrently.
func (m *Kit) ListMCPServers() []MCPServerStatus {
	names := m.agent.GetLoadedServerNames()
	if len(names) == 0 {
		return nil
	}

	// Use recorded ownership; server names can themselves contain "__".
	countByServer := make(map[string]int, len(names))
	if manager := m.agent.GetMCPToolManager(); manager != nil {
		for _, tool := range manager.GetTools() {
			countByServer[tool.ServerName]++
		}
	}

	result := make([]MCPServerStatus, 0, len(names))
	for _, n := range names {
		result = append(result, MCPServerStatus{
			Name:      n,
			ToolCount: countByServer[n],
		})
	}
	return result
}

// GetExtensionToolCount returns the number of tools registered by extensions.
//
// The count comes from the extension runner rather than the agent's extra-tool
// list. That list is a shared bucket also holding the built-in activate_skill
// tool, SDK-supplied Options.ExtraTools and tools added at runtime via
// AddTools, so counting it would attribute all of those to extensions.
func (m *Kit) GetExtensionToolCount() int {
	if m.extRunner == nil {
		return 0
	}
	return len(m.extRunner.RegisteredTools())
}

// --------------------------------------------------------------------------
// MCP Prompts
// --------------------------------------------------------------------------

// MCPPrompt describes a prompt exposed by an MCP server.
type MCPPrompt struct {
	// Name is the prompt name on the MCP server.
	Name string
	// Description is a human-readable description.
	Description string
	// Arguments lists the prompt's expected arguments.
	Arguments []MCPPromptArgument
	// ServerName is the MCP server that provides this prompt.
	ServerName string
}

// MCPPromptArgument describes a single argument for an MCP prompt.
type MCPPromptArgument struct {
	// Name is the argument name.
	Name string
	// Description is a human-readable description.
	Description string
	// Required indicates whether this argument must be provided.
	Required bool
}

// MCPPromptMessage is a single message returned by a prompt expansion.
type MCPPromptMessage struct {
	// Role is "user" or "assistant".
	Role string
	// Content is the text content of the message.
	Content string
	// FileParts contains binary attachments extracted from embedded resources,
	// images, or audio content blocks within the prompt message. Empty for
	// text-only messages.
	FileParts []LLMFilePart
}

// MCPPromptResult is the result of expanding an MCP prompt.
type MCPPromptResult struct {
	// Description is an optional description returned by the server.
	Description string
	// Messages contains the expanded prompt messages.
	Messages []MCPPromptMessage
}

// ListMCPPrompts returns all prompts discovered from connected MCP servers.
// If MCP servers are still loading in the background, this returns only the
// prompts discovered so far. Returns nil if no prompts are available.
func (m *Kit) ListMCPPrompts() []MCPPrompt {
	internal := m.agent.GetMCPPrompts()
	if len(internal) == 0 {
		return nil
	}
	result := make([]MCPPrompt, len(internal))
	for i, p := range internal {
		args := make([]MCPPromptArgument, len(p.Arguments))
		for j, a := range p.Arguments {
			args[j] = MCPPromptArgument{
				Name:        a.Name,
				Description: a.Description,
				Required:    a.Required,
			}
		}
		result[i] = MCPPrompt{
			Name:        p.Name,
			Description: p.Description,
			Arguments:   args,
			ServerName:  p.ServerName,
		}
	}
	return result
}

// GetMCPPrompt retrieves and expands a specific prompt from an MCP server.
// This is a lazy call — the server is contacted each time to get the latest
// prompt content. Arguments are passed as key=value pairs to the server for
// template substitution.
//
// Returns an error if the server is not found or the prompt expansion fails.
func (m *Kit) GetMCPPrompt(ctx context.Context, serverName, promptName string, args map[string]string) (*MCPPromptResult, error) {
	internal, err := m.agent.GetMCPPrompt(ctx, serverName, promptName, args)
	if err != nil {
		return nil, err
	}
	msgs := make([]MCPPromptMessage, len(internal.Messages))
	for i, msg := range internal.Messages {
		var fileParts []LLMFilePart
		for _, fp := range msg.FileParts {
			fileParts = append(fileParts, LLMFilePart{
				Filename:  fp.Filename,
				Data:      fp.Data,
				MediaType: fp.MediaType,
			})
		}
		msgs[i] = MCPPromptMessage{
			Role:      msg.Role,
			Content:   msg.Content,
			FileParts: fileParts,
		}
	}
	return &MCPPromptResult{
		Description: internal.Description,
		Messages:    msgs,
	}, nil
}

// --------------------------------------------------------------------------
// MCP Resources
// --------------------------------------------------------------------------

// MCPResource describes a resource exposed by an MCP server.
type MCPResource struct {
	// URI is the unique resource identifier (e.g. "file:///path" or custom scheme).
	URI string
	// Name is a human-readable name for the resource.
	Name string
	// Description is an optional description of the resource.
	Description string
	// MIMEType is the MIME type of the resource, if known.
	MIMEType string
	// ServerName is the MCP server that provides this resource.
	ServerName string
}

// MCPResourceContent is the result of reading an MCP resource.
type MCPResourceContent struct {
	// URI is the resource URI that was read.
	URI string
	// MIMEType is the MIME type of the content.
	MIMEType string
	// Text is the text content (non-empty for text resources).
	Text string
	// BlobData is the decoded binary content (non-empty for blob resources).
	BlobData []byte
	// IsBlob is true when the content is binary (BlobData is set).
	IsBlob bool
}

// ListMCPResources returns all resources discovered from connected MCP servers.
// If MCP servers are still loading in the background, this returns only the
// resources discovered so far. Returns nil if no resources are available.
func (m *Kit) ListMCPResources() []MCPResource {
	internal := m.agent.GetMCPResources()
	if len(internal) == 0 {
		return nil
	}
	result := make([]MCPResource, len(internal))
	for i, r := range internal {
		result[i] = MCPResource{
			URI:         r.URI,
			Name:        r.Name,
			Description: r.Description,
			MIMEType:    r.MIMEType,
			ServerName:  r.ServerName,
		}
	}
	return result
}

// ReadMCPResource reads a specific resource from an MCP server by URI.
// Returns the resource content (text or binary blob).
func (m *Kit) ReadMCPResource(ctx context.Context, serverName, uri string) (*MCPResourceContent, error) {
	internal, err := m.agent.ReadMCPResource(ctx, serverName, uri)
	if err != nil {
		return nil, err
	}
	return &MCPResourceContent{
		URI:      internal.URI,
		MIMEType: internal.MIMEType,
		Text:     internal.Text,
		BlobData: internal.BlobData,
		IsBlob:   internal.IsBlob,
	}, nil
}

// SubscribeMCPResource subscribes to change notifications for a resource.
// When the resource changes on the server, the resource list is refreshed.
func (m *Kit) SubscribeMCPResource(ctx context.Context, serverName, uri string) error {
	return m.agent.SubscribeMCPResource(ctx, serverName, uri)
}

// UnsubscribeMCPResource cancels change notifications for a resource.
func (m *Kit) UnsubscribeMCPResource(ctx context.Context, serverName, uri string) error {
	return m.agent.UnsubscribeMCPResource(ctx, serverName, uri)
}

// GetBufferedDebugMessages returns any debug messages that were buffered
// during initialization, then clears the buffer. Returns nil if no messages
// were buffered or if buffered logging was not configured.
func (m *Kit) GetBufferedDebugMessages() []string {
	if m.bufferedLogger == nil {
		return nil
	}
	return m.bufferedLogger.GetMessages()
}

// StructuredMessage represents a conversation message with typed content parts
// (tool calls, reasoning, finish markers, etc.) instead of flattened text.
type StructuredMessage struct {
	ID        string
	ParentID  string
	Role      MessageRole
	Parts     []ContentPart
	Model     string
	Provider  string
	Timestamp string // RFC3339 format
}

// GetStructuredMessages returns the conversation messages on the current
// branch with full typed content parts. Unlike GetSessionMessages() which
// flattens all content to a single text string, this preserves tool calls,
// tool results, reasoning blocks, and finish markers as distinct typed parts.
func (m *Kit) GetStructuredMessages() []StructuredMessage {
	if m.session == nil {
		return nil
	}

	branch := m.session.GetCurrentBranch()
	var results []StructuredMessage
	for _, entry := range branch {
		if entry.Type != EntryTypeMessage {
			continue
		}
		results = append(results, StructuredMessage{
			ID:        entry.ID,
			ParentID:  entry.ParentID,
			Role:      MessageRole(entry.Role),
			Parts:     entry.RawParts,
			Model:     entry.Model,
			Provider:  entry.Provider,
			Timestamp: entry.Timestamp.Format("2006-01-02T15:04:05Z07:00"),
		})
	}
	return results
}

// iterBranchMessages iterates over the current branch's MessageEntry items,
// converting each to a message.Message and calling fn to build the result.
// Returns nil if there is no session. Skips entries that are not
// MessageEntry or that fail conversion.
func iterBranchMessages[T any](tm *session.TreeManager, fn func(*session.MessageEntry, message.Message) T) []T {
	if tm == nil {
		return nil
	}

	branch := tm.GetBranch("")
	var results []T
	for _, entry := range branch {
		me, ok := entry.(*session.MessageEntry)
		if !ok {
			continue
		}
		msg, err := me.ToMessage()
		if err != nil {
			continue
		}
		results = append(results, fn(me, msg))
	}
	return results
}

// SetModel changes the active model at runtime. The existing tools and
// session are preserved. The system prompt is composed again with the
// current AGENTS.md context and skills, so runtime changes to either are
// kept. When no system prompt is configured, a per-model system prompt
// (from modelSettings or customModels params) replaces the built-in default.
// The model string should be in "provider/model" format
// (e.g. "anthropic/claude-sonnet-4-5-20250929").
// Returns an error if the model string is invalid or the provider cannot
// be created.
func (m *Kit) SetModel(ctx context.Context, modelString string) error {
	m.promptOptsMu.Lock()
	defer m.promptOptsMu.Unlock()
	return m.setModelLocked(ctx, modelString)
}

// setModelLocked rebuilds the provider while promptOptsMu is held.
func (m *Kit) setModelLocked(ctx context.Context, modelString string) error {
	// Validate the model string first.
	if _, _, err := ParseModelString(modelString); err != nil {
		return err
	}

	// Build a provider config from current settings, overriding the model.
	thinkingLevel := models.ParseThinkingLevel(m.v.GetString("thinking-level"))

	// Validate and adjust thinking level for the target model.
	// Some models (e.g., OpenAI gpt-5.4) don't support "minimal" and require "none".
	if modelString != m.modelString && m.modelString != "" && thinkingLevel != models.ThinkingOff {
		parts := strings.SplitN(modelString, "/", 2)
		if len(parts) == 2 {
			providerName, modelName := parts[0], parts[1]
			if !models.IsValidThinkingLevelForModel(thinkingLevel, providerName, modelName) {
				fallback := models.SuggestThinkingLevelFallback(thinkingLevel, providerName, modelName)
				// Model switches use the ranked fallback; explicit level setters
				// validate before this path and never silently substitute.
				m.v.Set("thinking-level", string(fallback))
				thinkingLevel = fallback
			}
		}
	}

	// With message-level caching, thinking and caching can work together.
	// No need to disable caching when thinking is enabled.
	mode := m.modelMode
	if modelString != m.modelString {
		mode = ""
	}
	cfg := &models.ProviderConfig{
		ModelString:            modelString,
		MaxTokens:              m.v.GetInt("max-tokens"),
		TLSSkipVerify:          m.v.GetBool("tls-skip-verify"),
		ThinkingLevel:          thinkingLevel,
		ThinkingLevelInherited: modelString != m.modelString,
		ModelMode:              mode,
		DisableCaching:         false, // Caching enabled by default, works with thinking
		ConfigStore:            m.v,
		SessionIDFunc:          m.GetSessionID,
		// Instance provider factories (snapshot of Options.Providers).
		ProviderFactories: m.providers,
		HTTPTransport:     m.httpTransport,
	}
	m.applyEffectiveProviderSettings(cfg, modelString)

	// Compose the system prompt from the base prompt of the new model and
	// the current skills and context files. The composed prompt in the
	// store dates from New, so reusing it would drop runtime changes.
	// When the user hasn't set a custom global system prompt, a configured
	// per-model system prompt replaces the global base prompt, as in New.
	basePrompt := m.globalBasePrompt
	if !m.hasCustomSystemPrompt {
		if p, ok := modelSystemPrompt(m.v, modelString); ok {
			basePrompt = p
		}
	}
	cfg.SystemPrompt = m.composeSystemPrompt(basePrompt)

	fromFactory := m.factoryBacked(modelString)
	previousModelString := m.modelString
	if err := m.agent.SetModel(ctx, cfg); err != nil {
		return err
	}

	// Later runtime changes compose the prompt from the new base prompt.
	m.runtimeMu.Lock()
	m.basePrompt = basePrompt
	m.runtimeMu.Unlock()
	// A runtime change during the switch may have published a prompt from
	// the old base prompt, or the switch may have replaced its prompt.
	// Publish once more under publicationMu so the agent has the current
	// state. Holding publicationMu across agent.SetModel instead would
	// block runtime changes while the agent waits for MCP loading.
	m.applyComposedSystemPrompt()

	m.modelMu.Lock()
	m.modelString = modelString
	m.modelMu.Unlock()
	m.activeModelFromFactory = fromFactory
	// Keep the selected mode during a same-model provider rebuild. A model
	// switch uses the new model's default mode.
	if modelString != previousModelString {
		m.modelMode = ""
	}

	// Update extension context's Model field.
	if m.extRunner != nil {
		extCtx := m.extRunner.GetContext()
		extCtx.Model = modelString
		m.extRunner.SetContext(extCtx)
	}

	return nil
}

// endpointOverridesConfigured reports whether the store holds any of the
// provider endpoint overrides: provider-url, provider-api-key, provider-wire.
func endpointOverridesConfigured(v *viper.Viper) bool {
	return v.GetString("provider-url") != "" ||
		v.GetString("provider-api-key") != "" ||
		v.GetString("provider-wire") != ""
}

// endpointProviderFor returns the provider the endpoint overrides bind to for
// the given model, or "" when no override is configured.
func endpointProviderFor(v *viper.Viper, modelString string) string {
	if !endpointOverridesConfigured(v) {
		return ""
	}
	provider, _, err := ParseModelString(modelString)
	if err != nil {
		return ""
	}
	return provider
}

// endpointOverridesApply reports whether the configured endpoint overrides
// belong to the provider of modelString. With no bound provider they apply
// unconditionally, which keeps the SDK behaviour for a store that gained the
// overrides without a model (nothing to bind to).
func (m *Kit) endpointOverridesApply(modelString string) bool {
	if m.endpointProvider == "" {
		return true
	}
	provider, _, err := ParseModelString(modelString)
	if err != nil {
		return false
	}
	return provider == m.endpointProvider
}

// HasCustomSystemPrompt reports whether the user explicitly configured a system
// prompt via --system-prompt, a config file entry, or SDK Options.SystemPrompt.
// When false, the built-in default (or a per-model override) is in use and can
// be replaced transparently on model switch.
func (m *Kit) HasCustomSystemPrompt() bool {
	return m.hasCustomSystemPrompt
}

// GetSystemPromptSource returns the raw configured value — a file path or
// inline text — when HasCustomSystemPrompt is true; returns an empty string
// when the built-in default prompt is active.
func (m *Kit) GetSystemPromptSource() string {
	return m.systemPromptSource
}

// GetSystemPrompt returns the system prompt the agent sends to the model.
// It is the base prompt composed with AGENTS.md content, skills metadata,
// the date and the working directory. After a runtime change to the skills
// or context files, it reports the recomposed prompt. A system prompt
// returned by a BeforeTurn hook is not part of it; Kit adds that prompt to
// the conversation as a separate system message.
func (m *Kit) GetSystemPrompt() string {
	if m.agent == nil {
		return ""
	}
	return m.agent.GetSystemPrompt()
}

// composeSystemPrompt takes a base system prompt and composes it with the
// current runtime context: AGENTS.md content, skills metadata, and date/cwd.
// This mirrors the composition done during Kit.New() initialization.
// It acquires a read lock on runtimeMu while snapshotting contextFiles and
// skills, so callers must not hold the write lock.
func (m *Kit) composeSystemPrompt(basePrompt string) string {
	// Report the working directory as New does: the session directory when
	// one is set, else the process working directory.
	var cwd string
	if m.opts != nil {
		cwd = m.opts.SessionDir
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	pb := skills.NewPromptBuilder(basePrompt)

	m.runtimeMu.RLock()
	contextFiles := append([]*ContextFile(nil), m.contextFiles...)
	loadedSkills := m.catalogueLocked()
	m.runtimeMu.RUnlock()

	// Inject AGENTS.md content as project context.
	for _, cf := range contextFiles {
		pb.WithSection("", fmt.Sprintf("Instructions from: %s\n\n%s", cf.Path, cf.Content))
	}

	// Inject skills metadata.
	if len(loadedSkills) > 0 {
		pb.WithSkills(loadedSkills)
	}

	// Append current date/time and working directory.
	bare := m.opts != nil && m.opts.Bare
	pb.WithSection("", environmentSection(cwd, bare))

	return pb.Build()
}

// environmentSection renders the trailing system-prompt block describing the
// runtime environment: the current date and working directory, plus a notice
// when bare mode suppressed project context. Both Kit.New and
// composeSystemPrompt use it so the two paths cannot drift.
//
// The time of day is deliberately omitted. This block is part of the system
// prompt, which forms the cached prefix of every Anthropic request. A
// per-second value would invalidate that cache whenever the prompt is
// recomposed, so only the date is included. The date is stable for the life of
// a session (the prompt is composed at construction and on skill/context-file
// changes, not per turn).
func environmentSection(cwd string, bare bool) string {
	s := fmt.Sprintf(
		"Current date: %s\nCurrent working directory: %s",
		time.Now().Format("Monday, January 2, 2006"), cwd,
	)
	// The working directory is still reported in bare mode because the file
	// tools resolve relative paths against it. The notice stops the model
	// treating that directory as the subject of the conversation.
	if bare {
		s += "\n\nNo project context was loaded (bare mode): no project" +
			" instructions, skills or extensions are in effect. Treat the" +
			" working directory as incidental unless the user refers to it."
	}
	return s
}

// GetCurrentModel returns the fully qualified "provider/model" string for the
// model currently in use: the configured model until SetModel switches it.
// The model name carried on the extension Context is a bare display ID until
// the first switch. This string is always registry-addressable, so it can be
// passed straight to GetModelCapabilities.
func (m *Kit) GetCurrentModel() string {
	if m == nil {
		return ""
	}
	if model := m.GetModelString(); model != "" {
		return model
	}
	if m.v == nil {
		return ""
	}
	return m.v.GetString("model")
}

// GetAvailableModels returns a list of known models from the registry. Each
// entry includes provider, model ID, context/output limits, whether the model
// supports reasoning, and its token pricing. This is an advisory list — models
// not in the registry can still be used by specifying their provider/model
// string.
func (m *Kit) GetAvailableModels() []ModelInfoEntry {
	registry := models.GetGlobalRegistry()
	var result []ModelInfoEntry
	for _, providerID := range registry.GetLLMProviders() {
		modelsMap, err := registry.GetModelsForProvider(providerID)
		if err != nil {
			continue
		}
		for modelID, info := range modelsMap {
			result = append(result, extensions.ModelInfoEntry{
				Provider:     providerID,
				ModelID:      modelID,
				Name:         info.Name,
				ContextLimit: info.Limit.Context,
				OutputLimit:  info.Limit.Output,
				Reasoning:    info.Reasoning,
				Pricing:      modelPricingFrom(&info),
			})
		}
	}
	return result
}

// ReloadExtensions hot-reloads all extensions from disk. Event handlers,
// commands, renderers, shortcuts, and extension-defined tools all update
// immediately.
func (m *Kit) ReloadExtensions() error {
	if m.extRunner == nil {
		return fmt.Errorf("no extensions loaded")
	}

	// Emit shutdown to old extensions.
	if m.extRunner.HasHandlers(extensions.SessionShutdown) {
		_, _ = m.extRunner.Emit(extensions.SessionShutdownEvent{})
	}

	// Re-load from disk. Bare mode is preserved across the reload so a hot
	// reload cannot pull in directory-discovered extensions that startup
	// deliberately skipped.
	extraPaths := m.v.GetStringSlice("extension")
	loaded, err := extensions.LoadExtensionsScoped(extraPaths, m.opts != nil && m.opts.Bare)
	if err != nil {
		return fmt.Errorf("reloading extensions: %w", err)
	}

	// Swap extensions on the runner (clears dynamic state).
	m.extRunner.Reload(loaded)
	m.extRunner.SetConfigStore(m.v)

	// Update extension tools on the agent so the LLM sees changes.
	if m.agent != nil {
		m.promptOptsMu.Lock()
		m.recomposeExtraTools()
		m.promptOptsMu.Unlock()
	}

	// Re-set context and emit SessionStart.
	ctx := m.extRunner.GetContext()
	m.extRunner.SetContext(ctx)
	if m.extRunner.HasHandlers(extensions.SessionStart) {
		_, _ = m.extRunner.Emit(extensions.SessionStartEvent{SessionID: ctx.SessionID})
	}

	return nil
}

// ExecuteCompletion makes a standalone LLM completion call for extensions.
// When req.Model is empty the current agent model is reused (no provider
// creation overhead). When req.Model is set a temporary provider is created,
// used, and closed.
func (m *Kit) ExecuteCompletion(ctx context.Context, req CompleteRequest) (CompleteResponse, error) {
	var (
		llmModel    fantasy.LanguageModel
		closer      func()
		usedModel   string
		providerOps LLMProviderOptions
		// skipMaxOutputTokens mirrors ProviderResult.SkipMaxOutputTokens:
		// the provider rejects the max_output_tokens parameter.
		skipMaxOutputTokens bool
	)

	if req.Model == "" {
		// Reuse the active agent's model.
		llmModel = m.agent.GetModel()
		usedModel = m.GetModelString()
		skipMaxOutputTokens = m.agent.SkipMaxOutputTokens()
		closer = func() {} // nothing to clean up
		// A factory-backed model gets the options its factory returned: Kit
		// adds none of its own, so they may be required by the backend.
		// Built-in providers keep nil options here: their stored options
		// carry agent settings (e.g. an Anthropic thinking budget) that can
		// conflict with a small req.MaxTokens.
		if m.activeModelFromFactory {
			providerOps = m.agent.ProviderOptions()
		}
	} else {
		// Create a temporary provider for the requested model.
		config := &models.ProviderConfig{
			UserAgent:     m.v.GetString("internal-user-agent"),
			ModelString:   req.Model,
			TLSSkipVerify: m.v.GetBool("tls-skip-verify"),
			ConfigStore:   m.v,
			SessionIDFunc: m.GetSessionID,
			// Instance provider factories (snapshot of Options.Providers).
			ProviderFactories: m.providers,
			HTTPTransport:     m.httpTransport,
		}
		if req.MaxTokens > 0 {
			config.MaxTokens = req.MaxTokens
		}
		// A factory gets the resolved configuration its contract promises:
		// the effective endpoint overrides and generation settings of this
		// Kit. Built-in providers keep the minimal configuration above.
		if provider, _, perr := models.ParseModelString(req.Model); perr == nil {
			if factory, ok := models.LookupProviderFactory(config, provider); ok {
				m.applyEffectiveProviderSettings(config, req.Model)
				// CreateProvider may raise MaxTokens (per-model settings,
				// right-sizing) before it calls the factory. The completion
				// agent uses req.MaxTokens, so the factory must see the
				// same limit.
				if req.MaxTokens > 0 {
					config.ProviderFactories = map[string]ProviderFactory{
						provider: withMaxTokens(factory, req.MaxTokens),
					}
				}
			}
		}
		providerResult, err := models.CreateProvider(ctx, config)
		if err != nil {
			return extensions.CompleteResponse{}, fmt.Errorf("create provider for %q: %w", req.Model, err)
		}
		llmModel = providerResult.Model
		usedModel = req.Model
		providerOps = providerResult.ProviderOptions
		skipMaxOutputTokens = providerResult.SkipMaxOutputTokens
		closer = func() {
			if providerResult.Closer != nil {
				_ = providerResult.Closer.Close()
			}
		}
	}
	defer closer()

	// Build agent options (no tools — just a simple completion).
	var agentOpts []fantasy.AgentOption
	if req.System != "" {
		agentOpts = append(agentOpts, fantasy.WithSystemPrompt(req.System))
	}
	if req.MaxTokens > 0 && !skipMaxOutputTokens {
		agentOpts = append(agentOpts, fantasy.WithMaxOutputTokens(int64(req.MaxTokens)))
	}
	if providerOps != nil {
		agentOpts = append(agentOpts, fantasy.WithProviderOptions(providerOps))
	}

	completionAgent := fantasy.NewAgent(llmModel, agentOpts...)

	// Convert extension SessionMessage history to LLM message slice.
	var messages []fantasy.Message
	for _, sm := range req.Messages {
		messages = append(messages, fantasy.Message{
			Role: fantasy.MessageRole(sm.Role),
			Content: []fantasy.MessagePart{
				fantasy.TextPart{Text: sm.Content},
			},
		})
	}

	// Streaming path.
	if req.OnChunk != nil {
		result, err := completionAgent.Stream(ctx, fantasy.AgentStreamCall{
			Prompt:   req.Prompt,
			Messages: messages,
			OnTextDelta: func(_, text string) error {
				req.OnChunk(text)
				return nil
			},
		})
		if err != nil {
			return extensions.CompleteResponse{}, fmt.Errorf("streaming completion: %w", err)
		}
		return extensions.CompleteResponse{
			Text:         result.Response.Content.Text(),
			InputTokens:  int(result.Response.Usage.InputTokens),
			OutputTokens: int(result.Response.Usage.OutputTokens),
			Model:        usedModel,
		}, nil
	}

	// Non-streaming path.
	result, err := completionAgent.Generate(ctx, fantasy.AgentCall{
		Prompt:   req.Prompt,
		Messages: messages,
	})
	if err != nil {
		return extensions.CompleteResponse{}, fmt.Errorf("completion: %w", err)
	}
	return extensions.CompleteResponse{
		Text:         result.Response.Content.Text(),
		InputTokens:  int(result.Response.Usage.InputTokens),
		OutputTokens: int(result.Response.Usage.OutputTokens),
		Model:        usedModel,
	}, nil
}

// Options configures Kit creation with optional overrides for model,
// prompts, configuration, and behavior settings. All fields are optional
// and will use CLI defaults if not specified.
//
// Config isolation: each [New] / [NewAgent] call constructs its own isolated
// configuration store. Options are applied to that per-instance store, so two
// Kits constructed in the same process do NOT share or clobber each other's
// configuration. Runtime mutators ([Kit.SetModel], [Kit.SetThinkingLevel])
// and config readers ([Kit.GetThinkingLevel]) operate only on the owning
// instance. Fields left at their zero value are simply not applied; they fall
// through to the precedence chain (env → .kit.yml → per-model defaults)
// resolved within the instance's own store.
type Options struct {
	// UserAgent identifies Kit-controlled HTTP requests. Empty means "KIT".
	// Codex and Copilot inference retain their fixed compatibility identities.
	UserAgent string

	// HTTPTransport wraps each built-in provider's base HTTP transport. Kit's
	// User-Agent, default headers, and session headers are applied on top.
	// It does not apply to Providers factories, OAuth, credential, or MCP requests.
	// The wrapper must return a non-nil transport and be safe for concurrent use.
	HTTPTransport func(base http.RoundTripper) http.RoundTripper

	Model              string // Override model (e.g., "anthropic/claude-sonnet-4-5-20250929")
	SystemPrompt       string // Override system prompt
	ConfigFile         string // Override config file path
	MaxSteps           int    // Override max steps (0 = use default)
	MaxSubagents       *int   // Override max subagents (default: 10, 0 = unlimited, -1 = disabled)
	MaxNestedSubagents *int   // Override max nested subagents (default: 3, 0 = unlimited, -1 = disabled)
	SubagentDepth      int    // Nesting depth of this instance (0 = root, 1 = subagent, 2 = nested subagent)
	onSubagentSlotWait func() // Internal callback fired when a subagent is about to wait for a concurrency slot
	ModelMode          string // Model mode to select (empty selects the model default)

	// DecisionModel is the default decision model in "provider/model"
	// format. Kit.Decide and extensions use it when a request names no
	// model. Empty leaves the "decision-model" config value in place.
	DecisionModel string

	// Streaming enables or disables streaming output. It is a pointer so the
	// SDK can distinguish "unset" (nil) from an explicit choice, mirroring the
	// sampling-parameter fields below. nil leaves streaming to the precedence
	// chain (env → .kit.yml → default true); a non-nil value forces it. Prefer
	// [WithStreaming] for the functional-options API.
	Streaming *bool

	// RetryPolicy limits retries per model request. Nil uses [DefaultRetryPolicy].
	RetryPolicy *RetryPolicy

	Quiet      bool   // Suppress debug output
	Tools      []Tool // Custom tool set. If empty, AllTools() is used.
	ExtraTools []Tool // Additional tools added alongside core/MCP/extension tools.

	// Generation parameters. These override the corresponding values from
	// .kit.yml / KIT_* environment variables. Leaving a field at its
	// zero/nil value means "use the configured default", which in turn
	// falls back to per-model defaults (modelSettings / customModels) and
	// finally to a last-resort SDK floor of 8192 for MaxTokens (matching
	// the CLI --max-tokens default; sampling params fall through to
	// provider-level defaults).
	//
	// Pointer types are used for sampling parameters so the SDK can
	// distinguish "explicitly set to 0" from "leave alone".

	// MaxTokens overrides the maximum output tokens per LLM response.
	// 0 = let the precedence chain resolve a value (env → config →
	// per-model → 8192 SDK floor, matching the CLI default). Setting a
	// non-zero value here suppresses automatic right-sizing, matching
	// the CLI's --max-tokens flag semantics. Bump this when generating
	// long outputs (HTML artifacts, large refactors, etc.) to avoid
	// silent truncation mid-tool-call. The cap also applies after
	// model switches via [Kit.SetModel].
	MaxTokens int

	// ThinkingLevel sets the reasoning effort for models that support
	// extended thinking. Values are model-specific and case-sensitive; see
	// [SupportedThinkingLevels]. off omits effort; none is a provider value.
	// "" = let the precedence chain resolve a level
	// (env → config → per-model → "off"). Use [Kit.SetThinkingLevel]
	// to change at runtime.
	ThinkingLevel string
	// thinkingLevelInherited marks ThinkingLevel as the level of a
	// subagent's parent, not a selection for this model. Kit.Subagent sets
	// it, so that a model that cannot take the level drops it.
	thinkingLevelInherited bool

	// Temperature controls sampling randomness (typically 0.0–2.0).
	// nil = leave provider/per-model default in place. Pointer type
	// so explicit 0.0 (deterministic) is distinguishable from "unset".
	Temperature *float32

	// TopP is the nucleus-sampling cutoff (0.0–1.0).
	// nil = leave provider/per-model default in place.
	TopP *float32

	// TopK limits sampling to the top K tokens.
	// nil = leave provider/per-model default in place.
	TopK *int32

	// FrequencyPenalty discourages repeated tokens (OpenAI-family models).
	// nil = leave provider/per-model default in place.
	FrequencyPenalty *float32

	// PresencePenalty discourages repeating topics (OpenAI-family models).
	// nil = leave provider/per-model default in place.
	PresencePenalty *float32

	// Provider configuration. These override values normally read from
	// .kit.yml or provider-specific environment variables. Useful when
	// loading credentials from a secrets manager, pointing at custom
	// OpenAI-compatible endpoints (LiteLLM, vLLM, Azure OpenAI, internal
	// proxies), or running against self-hosted infrastructure.

	// ProviderAPIKey overrides the API key used to authenticate with the
	// model provider. "" = use the value from config, the credentials file
	// (see SetProviderAPIKey), or the provider-specific environment variable.
	ProviderAPIKey string

	// AllowMissingCredentials lets New succeed when the configured provider
	// cannot be created — no API key or OAuth token, a failed OAuth token
	// refresh, an unsupported provider, and so on. The instance then reports
	// the problem through ProviderError, and every prompt fails with that
	// error until SetModel installs a model whose provider can be created
	// (for example after SetProviderAPIKey stored a key). A malformed model
	// string is still fatal. The interactive CLI uses this so users can add
	// a key or pick another model from inside the TUI. Off by default so SDK
	// callers keep failing fast.
	AllowMissingCredentials bool

	// ProviderURL overrides the provider endpoint. "" = use the provider's
	// default URL.
	ProviderURL string

	// ProviderWire overrides the wire protocol used for auto-routed
	// providers: "openai" (Responses API), "openai-compat" (chat
	// completions), "anthropic", or "google". "" = infer from the model
	// database. Takes precedence over per-provider wire declarations in the
	// `providers` config section.
	ProviderWire string

	// TLSSkipVerify disables TLS certificate verification on provider
	// HTTP clients. Only set this for self-signed certificates in
	// development. Once enabled here it cannot be disabled via Options
	// (use the config file or env var to opt back out).
	TLSSkipVerify bool

	// SkipConfig, when true, skips all legacy home, XDG, and project config files.
	// Viper defaults (setSDKDefaults) and environment variables (KIT_*)
	// are still applied. Use this for fully programmatic configuration.
	SkipConfig bool

	// List of tools to include, when empty, include all available core
	// tools.
	CoreToolList []string

	// DisableCoreTools, when true, prevents loading any core tools.
	// Use with Tools or ExtraTools to provide only custom tools.
	// If both DisableCoreTools is true and Tools is empty, the agent
	// will have no tools (useful for simple chat completions).
	DisableCoreTools bool

	// ShellTimeout sets the default per-call timeout (in seconds) for the
	// shell tool, applied when the model does not specify one. Zero falls back
	// to the environment, then the "shell-timeout" config value, then
	// "bash-timeout", then the built-in default (120s).
	ShellTimeout int

	// ShellMaxTimeout caps the maximum timeout (in seconds) a shell tool call
	// may request via its timeout argument. Zero falls back to the environment,
	// then the "shell-max-timeout" config value, then "bash-max-timeout", then
	// the built-in default (600s).
	ShellMaxTimeout int

	// Shell is the shell the shell tool runs a command string through, plus
	// its own leading arguments, e.g. []string{"bash"} or
	// []string{"busybox", "ash"}. Nil falls back to the "shell" config value,
	// then the built-in default ["bash"]. Set this to run on images that do
	// not ship bash.
	Shell []string

	// WorkDir is the directory the built-in file and shell tools resolve
	// relative paths against and run commands in. "" = the process working
	// directory. Set it when one process serves several projects, for
	// example one Kit per client session. Subagents inherit it. It has no
	// effect on tools supplied through Tools.
	WorkDir string

	// CoreToolOptions are applied to the built-in core tools after the
	// options Kit derives from its own settings, so they win on conflict.
	// Use them for tool behavior that has no Options field, such as
	// [WithFileSystem], [WithCommandRunner], or [WithTodoStore]. A store
	// supplied via [WithTodoStore] takes precedence over the default
	// session-backed todo store; when none is supplied, the session store is used
	// (or an in-memory store if no session is active). Subagents inherit them.
	// They have no effect on tools supplied through Tools.
	CoreToolOptions []ToolOption

	// ImageMaxEdge caps the width and height, in pixels, of an image the
	// read tool attaches to a message. An image above this size is scaled
	// down before it is sent. Zero falls back to the "image-max-edge"
	// config value, then the built-in default (1568 px, which matches the
	// point above which providers downscale an image themselves).
	ImageMaxEdge int

	// ImageMaxBytes caps the encoded size, in bytes, of an image the read
	// tool attaches to a message. An image above this size is scaled down,
	// and re-encoded as JPEG if lossless encoding cannot meet the budget.
	// Zero falls back to the "image-max-bytes" config value, then the
	// built-in default (3500000).
	ImageMaxBytes int

	// ImageNoResize makes the read tool reject an oversized image instead
	// of scaling it down. False falls back to the "image-no-resize" config
	// value, then the built-in default (resize).
	ImageNoResize bool

	// CodeMode configures code mode: one tool that runs a JavaScript
	// program which calls the other tools and returns a small result. Code
	// mode is on by default. Set CodeMode.Disabled or set the
	// "codemode.enabled" config value to false to disable it. Zero fields
	// fall back to the "codemode" config section.
	CodeMode *CodeModeOptions

	// Session configuration
	SessionDir  string // Base directory for session discovery (default: cwd)
	SessionPath string // Open a specific session file by path
	Continue    bool   // Continue the most recent session for SessionDir
	NoSession   bool   // Ephemeral mode — in-memory session, no persistence

	// Skills
	Skills    []string // Explicit skill files/dirs to load (empty = auto-discover)
	SkillsDir string   // Direct skills directory to scan (overrides auto-discovery; scanned as-is)
	// AlwaysOfferSkillActivation keeps the built-in activate_skill tool offered
	// with an empty catalogue. It does not enable discovery; combine with
	// NoSkills or Isolated for application-managed skills. See WithSkillActivation.
	AlwaysOfferSkillActivation bool
	NoSkills                   bool // Disable skill loading entirely (auto-discovery and explicit)

	// SkillsDisable names skills (by Name) to exclude from the model-facing
	// catalog. Disabled skills remain available via the /<name> slash command.
	SkillsDisable []string

	// SkillTrustPrompt is an optional callback invoked the first time Kit
	// auto-discovers project-local skills (under <project>/.agents/skills or
	// <project>/.kit/skills) in a directory that is not yet on the trust
	// allowlist. It receives the project directory and the number of skills
	// found, and returns a TrustDecision controlling whether the skills load.
	//
	// When nil, project-local skills are loaded without prompting (historical
	// behaviour). Directories trusted via TrustProject are persisted to
	// ~/.config/kit/trusted-projects.json and not prompted again.
	SkillTrustPrompt func(projectDir string, skillCount int) TrustDecision

	// NoExtensions disables Yaegi extension loading entirely.
	NoExtensions bool

	// NoContextFiles disables automatic loading of project context files
	// (e.g. AGENTS.md) from the working directory.
	NoContextFiles bool

	// NoAgents disables discovery of named agent definitions (built-ins and
	// .agents/agents/ / .kit/agents/ / ~/.config/kit/agents/ files). When
	// set, the subagent tool advertises no named agents and
	// [SubagentConfig].Agent cannot resolve.
	NoAgents bool

	// Bare disables every form of automatic context discovery, so starting
	// Kit inside a directory does not implicitly load that directory's
	// instructions, tooling or configuration. It suppresses:
	//
	//   - project context files (AGENTS.md)
	//   - skills, from both project and user directories
	//   - extensions, from every source: project, user and system directories
	//   - named agent definitions
	//   - project-local .kit.yml (see [ConfigInitOptions])
	//
	// Explicitly supplied values are unaffected: [Options.Skills],
	// [Options.SystemPrompt] and extensions named via the "extension" config
	// key (or the -e CLI flag) all still apply. Core tools remain enabled and
	// the working directory is unchanged; combine with
	// [Options.DisableCoreTools] to remove filesystem access as well.
	//
	// Subagents spawned by a bare Kit inherit Bare, so delegated work cannot
	// reintroduce the project context the parent excluded.
	Bare bool

	// MCPConfig provides a pre-loaded MCP configuration. When set,
	// LoadAndValidateConfig is skipped during Kit creation — avoiding
	// viper access entirely. This is set automatically for in-process
	// subagents (inheriting the parent's loaded config) and can be used
	// by SDK consumers who build config programmatically.
	MCPConfig *Config

	// InProcessMCPServers registers mcp-go servers that run in the same
	// process. Each key is the server name (used to prefix tool names, e.g.
	// "docs__search"). The value must be a *[server.MCPServer].
	//
	// In-process servers bypass subprocess spawning and network I/O entirely.
	// Kit does not take ownership of the servers — the caller is responsible
	// for any cleanup after [Kit.Close].
	//
	// Example:
	//
	//	mcpSrv := server.NewMCPServer("my-tools", "1.0.0",
	//	    server.WithToolCapabilities(true),
	//	)
	//	mcpSrv.AddTool(mcp.NewTool("search", ...), handler)
	//
	//	host, _ := kit.New(ctx, &kit.Options{
	//	    InProcessMCPServers: map[string]*kit.MCPServer{
	//	        "docs": mcpSrv,
	//	    },
	//	})
	InProcessMCPServers map[string]*MCPServer

	// Providers registers provider factories for this Kit instance, keyed by
	// provider name (case-insensitive, must not contain "/"). A model string
	// "name/model" is then built by the factory instead of a built-in
	// provider. Use this to bundle an in-process inference backend, a test
	// double, or a proxy with your application.
	//
	// Instance factories take precedence over factories registered with
	// [RegisterProvider] and over the built-in providers. Subagents spawned
	// by this Kit inherit them. Kit does not take ownership of resources the
	// factories hold outside of [ProviderResult.Closer].
	//
	// [New] copies the map, so later changes to it (or to a reused Options
	// value) do not affect the Kit. [New] returns an error for an empty
	// name, a name with "/", a nil factory, or two names that differ only in
	// case, such as "Local" and "local".
	//
	// Example:
	//
	//	host, _ := kit.New(ctx, &kit.Options{
	//	    Model: "local/qwen3-8b",
	//	    Providers: map[string]kit.ProviderFactory{
	//	        "local": func(ctx context.Context, cfg *kit.ProviderConfig, model string) (*kit.ProviderResult, error) {
	//	            m, err := myBackend.LanguageModel(ctx, model)
	//	            return &kit.ProviderResult{Model: m}, err
	//	        },
	//	    },
	//	})
	Providers map[string]ProviderFactory

	// DecisionProviders registers decision provider factories for this Kit
	// instance, keyed by provider name with the same rules as Providers.
	// [Kit.Decide] (and so ctx.Decide in extensions) then sends requests
	// for "name/<model>" to the model that the factory creates instead of
	// to a provider of the model database. Instance factories take
	// precedence over factories registered with [RegisterDecisionProvider].
	// Subagents spawned by this Kit inherit them. [New] copies the map.
	//
	// Example:
	//
	//	host, _ := kit.New(ctx, &kit.Options{
	//	    DecisionModel: "local/my-decider",
	//	    DecisionProviders: map[string]kit.DecisionProviderFactory{
	//	        "local": func(ctx context.Context, cfg *kit.ProviderConfig, model string) (kit.DecisionModel, error) {
	//	            return myBackend.DecisionModel(ctx, model)
	//	        },
	//	    },
	//	})
	DecisionProviders map[string]DecisionProviderFactory

	// Compaction
	// AutoCompact enables proactive compaction before turns that near the
	// context limit. Independent of this setting, the turn loop always
	// compacts reactively and replays the turn once when a provider call
	// fails with a context-overflow error.
	AutoCompact       bool
	CompactionOptions *CompactionOptions // Config for auto-compaction (nil = defaults)

	// Debug enables debug logging for the SDK. When DebugLogger is nil this
	// flag selects between the default no-op SimpleDebugLogger (Debug=false)
	// and the built-in console/buffered logger (Debug=true). When DebugLogger
	// is non-nil this flag is ignored — the supplied logger's
	// IsDebugEnabled() controls whether downstream code emits messages.
	Debug bool

	// DebugLogger, if non-nil, routes low-level debug output from the engine
	// and the MCP tool plumbing to a caller-supplied implementation. This is
	// the SDK escape hatch for embedders that want to forward debug output
	// into their own logging system (zap, slog, log/charm, an in-app TUI
	// panel, etc.) instead of the built-in console logger.
	//
	// When nil (default) the Debug bool controls whether the built-in logger
	// is installed. When non-nil this logger is used unconditionally and the
	// Debug bool is ignored; the supplied logger's IsDebugEnabled() reports
	// whether downstream code should bother formatting messages.
	DebugLogger DebugLogger

	// MCPAuthHandler handles OAuth authorization for remote MCP servers.
	// When set, remote transports (streamable HTTP, SSE) are configured
	// with OAuth support. If the server returns a 401, the handler is
	// invoked to let the user authorize.
	//
	// If nil, OAuth is disabled: remote MCP servers requiring authorization
	// will fail to connect and the underlying authorization-required error
	// is surfaced to the caller. The SDK deliberately does not construct a
	// default handler — doing so would bind a local TCP port and trigger
	// presentation I/O (browser open, stderr writes) without the consumer
	// opting in, which is wrong for library, daemon, or web-app embedders.
	//
	// CLI consumers: pass [NewCLIMCPAuthHandler] to get the standard
	// "open browser + print status" behavior.
	//
	// Custom UX: implement [MCPAuthHandler] directly, or use
	// [DefaultMCPAuthHandler] and set its OnAuthURL hook to plug in your
	// own presentation (TUI modal, QR code, web redirect, etc.).
	MCPAuthHandler MCPAuthHandler

	// MCPTokenStoreFactory, if non-nil, is called to create a token store for
	// each remote MCP server that requires OAuth. The factory receives the
	// server's URL and returns a [MCPTokenStore] implementation.
	//
	// When nil (default), tokens are persisted to a JSON file at
	// $XDG_CONFIG_HOME/.kit/mcp_tokens.json (or ~/.config/.kit/mcp_tokens.json).
	//
	// Use this to store tokens in a database, encrypt them, keep them
	// in-memory, or write them to a custom file path.
	MCPTokenStoreFactory MCPTokenStoreFactory

	// OnMCPServerLoaded, if non-nil, is called when each MCP server finishes
	// loading during Kit initialization. The callback receives the server name,
	// tool count, and any error. Called from a background goroutine; safe to
	// call app.NotifyMCPServerLoaded() from within the callback to display
	// real-time progress in the TUI.
	OnMCPServerLoaded func(serverName string, toolCount int, err error)

	// MCPTaskMode overrides the per-server [MCPTaskMode] for task-augmented
	// tools/call execution. Keys are MCP server names. Servers not present
	// in the map fall back to the TasksMode field of MCPServerConfig (or
	// MCPTaskModeAuto when that is empty). See the MCP Tasks spec for the
	// underlying semantics:
	// https://modelcontextprotocol.io/specification/2025-11-25/basic/utilities/tasks
	MCPTaskMode map[string]MCPTaskMode

	// MCPTaskTimeout is the maximum wall-clock duration to wait for a
	// task-augmented tool call to reach a terminal state. Independent of
	// any per-call context deadline; whichever fires first wins. Zero
	// means use the default (15 minutes).
	MCPTaskTimeout time.Duration

	// MCPTaskTTL is the TTL hint sent in TaskParams for every
	// task-augmented tools/call. Zero omits the TTL and lets the server
	// pick its own retention policy.
	MCPTaskTTL time.Duration

	// MCPTaskPollInterval is the fallback interval between tasks/get
	// requests when the server does not suggest one. Zero means use the
	// default (1 second).
	MCPTaskPollInterval time.Duration

	// MCPTaskMaxPollInterval caps the polling interval (a server-supplied
	// pollInterval can otherwise grow without bound). Zero means use the
	// default (5 seconds).
	MCPTaskMaxPollInterval time.Duration

	// MCPTaskProgress, if non-nil, is invoked once when a task is accepted
	// and on every status transition observed by the polling loop. The
	// final invocation always carries a terminal status. Implementations
	// must not block; long work should run on a goroutine.
	MCPTaskProgress MCPTaskProgressHandler

	// CLI is optional CLI-specific configuration. SDK users leave this nil.
	CLI *CLIOptions

	// SessionManager allows custom session storage backends.
	// If nil (default), Kit uses the built-in file-based TreeManager.
	// When provided, SessionPath, Continue, and NoSession options are ignored.
	SessionManager SessionManager
}

// CLIOptions holds fields only relevant to the CLI binary. SDK users should
// not need these; they are separated to keep the main Options struct clean.
type CLIOptions struct {
	// MCPConfig is a pre-loaded MCP config. When set, LoadAndValidateConfig
	// is skipped during Kit creation.
	MCPConfig *Config
	// ShowSpinner shows a loading spinner for Ollama models.
	ShowSpinner bool
	// SpinnerFunc provides the spinner implementation (nil = no spinner).
	SpinnerFunc SpinnerFunc
	// UseBufferedLogger buffers debug messages for later display.
	UseBufferedLogger bool
	// ProgressReaderFunc wraps an io.Reader with a progress display for
	// long-running operations such as Ollama model pulls. The returned
	// io.ReadCloser must be closed when done. When nil, progress is not
	// displayed.
	ProgressReaderFunc func(io.Reader) io.ReadCloser
}

// InitTreeSession creates or opens a tree session based on the given options.
// Both kit.New() and the CLI use this function so session initialisation
// logic lives in one place.
//
// Behaviour based on Options:
//   - NoSession:   in-memory tree session (no persistence)
//   - Bare:        shared bare bucket, not tied to a working directory
//   - Continue:    resume most recent session for SessionDir (or cwd)
//   - SessionPath: open a specific JSONL session file
//   - default:     create a new tree session for SessionDir (or cwd)
func InitTreeSession(opts *Options) (*TreeManager, error) {
	if opts == nil {
		opts = &Options{}
	}

	sessionDir := opts.SessionDir
	if sessionDir == "" {
		sessionDir, _ = os.Getwd()
	}

	// Bare sessions are deliberately not filed under the working directory:
	// the mode exists so the directory does not matter. One shared bucket
	// keeps `--continue` and `--resume` working across directories. An
	// explicit SessionPath still wins, below.
	if opts.Bare {
		sessionDir = session.BareSessionKey
	}

	if opts.NoSession {
		return session.InMemoryTreeSession(sessionDir), nil
	}

	if opts.Continue {
		return session.ContinueRecent(sessionDir)
	}

	if opts.SessionPath != "" {
		return session.OpenTreeSession(opts.SessionPath)
	}

	// Default: create a new tree session for the working directory.
	return session.CreateTreeSession(sessionDir)
}

// New creates a Kit instance using the same initialization as the CLI.
// It loads configuration, initializes MCP servers, creates the LLM model, and
// sets up the agent for interaction. Returns an error if initialization fails.
//
// Config isolation: New constructs a per-instance configuration store and
// applies [Options] to it. Two Kits constructed in the same process are
// therefore fully isolated — neither overwrites the other's model, thinking
// level, or generation parameters, and runtime mutators ([Kit.SetModel],
// [Kit.SetThinkingLevel]) only affect the owning instance. This makes subagent
// spawning and multi-Kit embedding safe without any external synchronization.
//
// CLI integration: when Options.CLI is non-nil the Kit shares the
// process-global configuration store instead of allocating a fresh one, so
// the CLI's flag bindings remain in effect. SDK callers leave Options.CLI nil
// and always get an isolated store.
//
// For an ergonomic functional-options front door, see [NewAgent].
func New(ctx context.Context, opts *Options) (*Kit, error) {
	if opts == nil {
		opts = &Options{}
	}
	// Snapshot the instance provider factories so later changes to the
	// caller's map (or a reused Options value) cannot affect this Kit.
	providers, err := models.NormalizeProviderFactories(opts.Providers)
	if err != nil {
		return nil, fmt.Errorf("invalid Options.Providers: %w", err)
	}

	decisionProviders, err := normalizeDecisionProviders(opts.DecisionProviders)
	if err != nil {
		return nil, fmt.Errorf("invalid Options.DecisionProviders: %w", err)
	}

	v, rc, err := resolveConfig(opts, providers, decisionProviders)
	if err != nil {
		return nil, err
	}
	// ---- config snapshot complete — heavy I/O below ----

	mcpConfig, err := resolveMCPConfig(v, opts)
	if err != nil {
		return nil, err
	}

	hooks := newHookSet()

	// skillToolKit is assigned once the Kit exists (below) so the
	// activate_skill provider resolves skills mutated after construction.
	var skillToolKit atomic.Pointer[Kit]
	noSkills := opts.NoSkills || v.GetBool("no-skills")
	if noSkills {
		mcpConfig = withoutRemoteSkills(mcpConfig)
	}
	extraTools := withSkillTool(opts.ExtraTools, rc.loadedSkills, skillToolKit.Load, opts.AlwaysOfferSkillActivation, !noSkills)

	setupOpts := buildAgentSetupOptions(v, opts, rc, mcpConfig, extraTools, hooks)

	onLoaded := setupOpts.OnMCPServerLoaded
	setupOpts.OnMCPServerLoaded = func(name string, count int, err error) {
		if k := skillToolKit.Load(); k != nil && err == nil {
			k.refreshRemoteSkills()
		}
		if onLoaded != nil {
			onLoaded(name, count, err)
		}
	}
	// Create agent using shared setup with the hook tool wrapper.
	agentResult, err := kitsetup.SetupAgent(ctx, setupOpts)
	if err != nil {
		return nil, err
	}

	sessionManager, err := initSessionManager(opts)
	if err != nil {
		_ = agentResult.Agent.Close()
		return nil, err
	}

	toolCfg := core.ApplyOptions(opts.CoreToolOptions)

	k := &Kit{
		agent:                 agentResult.Agent,
		session:               sessionManager,
		modelString:           rc.modelString,
		endpointProvider:      endpointProviderFor(v, rc.modelString),
		modelMode:             v.GetString("model_mode"),
		shell:                 append([]string(nil), rc.shell...),
		workDir:               opts.WorkDir,
		coreToolOptions:       append([]ToolOption(nil), opts.CoreToolOptions...),
		explicitTodoStore:     toolCfg.TodoStore,
		coreToolList:          append([]string{}, rc.toolList...),
		customTools:           append([]Tool(nil), opts.Tools...),
		events:                newEventBus(),
		autoCompact:           opts.AutoCompact,
		compactionOpts:        opts.CompactionOptions,
		contextFiles:          rc.contextFiles,
		skills:                skills.CloneAll(rc.loadedSkills),
		namedAgents:           rc.namedAgents,
		extRunner:             agentResult.ExtRunner,
		bufferedLogger:        agentResult.BufferedLogger,
		authHandler:           setupOpts.AuthHandler,
		opts:                  opts,
		providers:             providers,
		decisionProviders:     decisionProviders,
		httpTransport:         opts.HTTPTransport,
		mcpConfig:             mcpConfig,
		v:                     v,
		hasCustomSystemPrompt: rc.hasCustomSystemPrompt,
		systemPromptSource:    rc.systemPromptSource,
		basePrompt:            rc.basePrompt,
		globalBasePrompt:      rc.globalBasePrompt,
		beforeToolCall:        hooks.beforeToolCall,
		afterToolResult:       hooks.afterToolResult,
		beforeTurn:            hooks.beforeTurn,
		afterTurn:             hooks.afterTurn,
		contextPrepare:        hooks.contextPrepare,
		beforeCompact:         hooks.beforeCompact,
		prepareStep:           hooks.prepareStep,
		stepContext:           hooks.stepContext,
		runtimeExtraTools:     append([]Tool(nil), extraTools...),
		subagentDepth:         opts.SubagentDepth,
		maxSubagents:          rc.maxSubagents,
		maxNestedSubagents:    rc.maxNestedSubagents,
		onSubagentSlotWait:    opts.onSubagentSlotWait,
	}
	// The agent setup above built the model with the same factory lookup.
	k.activeModelFromFactory = k.factoryBacked(rc.modelString)

	// Late-bind the session ID supplier onto the provider config. The agent
	// (and its HTTP transport) already hold this same ProviderConfig pointer,
	// and the transport reads SessionIDFunc per request — so binding here,
	// after the Kit instance exists, is picked up by every subsequent LLM
	// call (e.g. the x-opencode-session header for opencode providers).
	rc.providerConfig.SessionIDFunc = k.GetSessionID

	// Ensure the agent's extra-tool list reflects the current extension tools
	// plus the runtime native tools captured above.
	k.recomposeExtraTools()

	// Point the activate_skill provider closure at the live Kit instance.
	k.noRemoteSkills = noSkills
	disabled := opts.SkillsDisable
	if len(disabled) == 0 {
		disabled = v.GetStringSlice("skill-disable")
	}
	k.remoteDisabled = make(map[string]bool)
	for _, name := range disabled {
		k.remoteDisabled[name] = true
	}
	skillToolKit.Store(k)
	k.refreshRemoteSkills()

	k.initExtensions(agentResult.ExtRunner, rc.cwd)

	return k, nil
}

// GetContextFiles returns the context files (e.g. AGENTS.md) currently active
// on this Kit instance. The returned slice is a snapshot — mutating it does
// not affect Kit state. Returns nil when no context files are loaded.
func (m *Kit) GetContextFiles() []*ContextFile {
	m.runtimeMu.RLock()
	defer m.runtimeMu.RUnlock()
	if len(m.contextFiles) == 0 {
		return nil
	}
	out := make([]*ContextFile, len(m.contextFiles))
	copy(out, m.contextFiles)
	return out
}

// GetSkills returns the skills currently active on this Kit instance. The
// returned slice is a snapshot — mutating it does not affect Kit state.
// Returns nil when no skills are loaded.
func (m *Kit) GetSkills() []*Skill {
	m.runtimeMu.RLock()
	defer m.runtimeMu.RUnlock()
	if len(m.skills)+len(m.remoteSkills) == 0 {
		return nil
	}
	return skills.CloneAll(m.catalogueLocked())
}

// ---------------------------------------------------------------------------
// Context file loading
// ---------------------------------------------------------------------------

// loadContextFiles discovers and loads project context files (AGENTS.md) from
// the working directory. Returns nil if no context file is found.
func loadContextFiles(cwd string) []*ContextFile {
	path := filepath.Join(cwd, "AGENTS.md")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return []*ContextFile{{
		Path:    path,
		Content: strings.TrimSpace(string(data)),
	}}
}

// ---------------------------------------------------------------------------
// Skill command expansion
// ---------------------------------------------------------------------------

// expandSkillCommand checks whether prompt is a user-explicit skill
// activation of the form "/<skill-name> [args]" (the agentskills.io slash
// convention). If the name matches a loaded skill it re-reads the skill file,
// strips its YAML frontmatter, wraps the body in a <skill_content> block with
// location metadata and a bundled-resource listing, and appends any trailing
// user args. Returns the original text unchanged when the prompt is not a
// slash command or no skill has that name.
//
// User-explicit activation is not subject to disable-model-invocation or the
// SkillsDisable list: those only hide a skill from the model-facing catalog.
func (m *Kit) expandSkillCommand(ctx context.Context, prompt string) (string, error) {
	name, args, ok := ParseSkillCommand(prompt)
	if !ok {
		return prompt, nil
	}
	if m.agent != nil && !m.noRemoteSkills {
		if err := m.agent.WaitForDiscovery(ctx); err != nil {
			return "", err
		}
	}
	selected := m.findSkill(name)
	if selected == nil {
		return prompt, nil
	}
	loaded, err := m.resolveSkill(ctx, selected)
	if err != nil {
		if selected.MCPServer == "" {
			return prompt, nil
		}
		return "", fmt.Errorf("activate %s: %w", name, err)
	}

	var buf strings.Builder
	buf.WriteString(skills.FormatActivation(loaded))
	if args != "" {
		buf.WriteString("\n\n")
		buf.WriteString(args)
	}
	return buf.String(), nil
}

// ParseSkillCommand splits a user prompt of the form "/<name> [args]" into
// its skill name and trailing args. The name ends at the first whitespace
// character (space, tab or newline — multi-line TUI input puts the request
// on the next line), and args is the remainder with surrounding whitespace
// trimmed. ok is false when prompt does not start with a slash or has an
// empty name. The caller decides whether name refers to an actual skill;
// this only performs the syntactic split.
func ParseSkillCommand(prompt string) (name, args string, ok bool) {
	if !strings.HasPrefix(prompt, "/") {
		return "", "", false
	}
	body := prompt[1:]
	if idx := strings.IndexFunc(body, unicode.IsSpace); idx >= 0 {
		name, args = body[:idx], body[idx:]
	} else {
		name = body
	}
	if name == "" {
		return "", "", false
	}
	return name, strings.TrimSpace(args), true
}

// ---------------------------------------------------------------------------
// Skills loading
// ---------------------------------------------------------------------------

// loadSkills loads skills based on Options. If explicit paths are provided
// they are loaded directly. If SkillsDir is set it is treated as a direct
// skills directory (scanned as-is, not as a parent of .agents/.kit). Otherwise
// auto-discovery runs against the standard scopes rooted at SessionDir.
func loadSkills(opts *Options) ([]*skills.Skill, error) {
	if len(opts.Skills) > 0 {
		return loadExplicitSkills(opts.Skills)
	}

	// An explicit --skills-dir is a direct skills directory: scan it as-is
	// rather than appending .agents/skills and .kit/skills beneath it.
	if opts.SkillsDir != "" {
		return skills.LoadSkillsFromDir(opts.SkillsDir)
	}

	// Auto-discover from the standard scopes rooted at the session directory.
	// Project-local skills are injected into the system prompt, so they are
	// gated on a trust decision when a SkillTrustPrompt is configured.
	//
	// Bare mode stops here: only skills named explicitly on the command line
	// (handled above) load, so no directory contributes instructions merely
	// because Kit happens to be running inside it.
	if opts.Bare {
		return nil, nil
	}
	cwd := opts.SessionDir
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	user := skills.LoadUserSkills()
	project := skills.LoadProjectSkills(cwd)
	if len(project) > 0 && !projectSkillsTrusted(opts, cwd, len(project)) {
		project = nil
	}
	return skills.Combine(user, project), nil
}

// loadExplicitSkills loads skills from a list of explicit paths. Each path
// can be a file or a directory.
func loadExplicitSkills(paths []string) ([]*skills.Skill, error) {
	seen := make(map[string]bool)
	var all []*skills.Skill

	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			return nil, fmt.Errorf("skill path %s: %w", p, err)
		}

		if info.IsDir() {
			dirSkills, err := skills.LoadSkillsFromDir(p)
			if err != nil {
				return nil, err
			}
			for _, s := range dirSkills {
				if !seen[s.Path] {
					seen[s.Path] = true
					all = append(all, s)
				}
			}
		} else {
			abs, _ := filepath.Abs(p)
			if !seen[abs] {
				seen[abs] = true
				s, err := skills.LoadSkill(p)
				if err != nil {
					return nil, err
				}
				all = append(all, s)
			}
		}
	}

	return all, nil
}

// ---------------------------------------------------------------------------
// TurnResult
// ---------------------------------------------------------------------------

// TurnResult contains the full result of a prompt turn, including usage
// statistics and the updated conversation. Use PromptResult() instead of
// Prompt() when you need access to this data.
type TurnResult struct {
	// PartialText contains unfinished assistant text. It is not part of Messages.
	PartialText string
	// AttemptID identifies the generation that produced this result.
	AttemptID string
	// Incomplete is true when the turn failed before completion.
	Incomplete bool
	// Response is the assistant's final text response.
	Response string

	// StopReason indicates why the turn ended. Derived from the LLM
	// provider's finish reason: FinishReasonStop, FinishReasonLength (max
	// output tokens reached), FinishReasonToolCalls, FinishReasonContentFilter,
	// FinishReasonError, FinishReasonOther, FinishReasonUnknown.
	StopReason string

	// SessionID is the UUID of the session this turn belongs to.
	SessionID string

	// TotalUsage is the aggregate token usage across all steps in the turn
	// (includes tool-calling loop iterations). Nil if the provider didn't
	// report usage.
	TotalUsage *LLMUsage

	// FinalUsage is the token usage from the last API call only. For context
	// window fill, sum all categories: InputTokens + CacheReadTokens +
	// CacheCreationTokens + OutputTokens. With prompt caching, InputTokens
	// alone understates the context (cached tokens are reported separately).
	// Nil if unavailable.
	FinalUsage *LLMUsage

	// Messages is the full updated conversation after the turn, including
	// any tool call/result messages added during the agent loop.
	// Each message carries role and plain-text content.
	Messages []LLMMessage

	// FinalValue is set when a tool returned a [ToolOutput] with Halt=true
	// during the turn. The dynamic type is whatever the tool handler placed
	// in [ToolOutput.FinalValue]. Nil when no tool halted the turn.
	FinalValue any

	// HaltedByTool is the name of the tool that returned Halt=true, or empty
	// if the turn ended for any other reason.
	HaltedByTool string

	// Stream contains every delta event observed during the turn in emit
	// order. It is populated regardless of streaming mode (in non-streaming
	// mode it carries the coarse-grained events the provider reported).
	// PromptResult and the other turn-returning entry points always block
	// until end-of-turn, so Stream is complete when they return.
	Stream []StreamEvent
}

// StreamEventKind classifies a [StreamEvent] captured during a turn.
type StreamEventKind string

// Stream event kinds captured in [TurnResult.Stream].
const (
	StreamEventTextDelta      StreamEventKind = "text_delta"
	StreamEventReasoningStart StreamEventKind = "reasoning_start"
	StreamEventReasoningDelta StreamEventKind = "reasoning_delta"
	StreamEventReasoningEnd   StreamEventKind = "reasoning_end"
	StreamEventToolCallChunk  StreamEventKind = "tool_call_chunk"
)

// StreamEvent is a single delta observed during a turn, captured in
// [TurnResult.Stream]. It lets embedders assert streamed ordering
// deterministically without re-implementing an OnMessageUpdate collector.
type StreamEvent struct {
	// Kind classifies the event.
	Kind StreamEventKind

	// Text carries the assistant text for StreamEventTextDelta.
	Text string

	// Reasoning carries the reasoning text for StreamEventReasoningDelta.
	Reasoning string

	// ToolName is the tool name for StreamEventToolCallChunk.
	ToolName string

	// ToolID is the tool call ID for StreamEventToolCallChunk.
	ToolID string

	// Args carries the (accumulating) tool-call argument JSON for
	// StreamEventToolCallChunk.
	Args string
}

// ---------------------------------------------------------------------------
// In-process subagent
// ---------------------------------------------------------------------------

// SubagentConfig configures an in-process subagent spawned via Kit.Subagent().
type SubagentConfig struct {
	// Prompt is the task/instruction for the subagent (required).
	Prompt string

	// Agent optionally names a discovered agent definition (see
	// [Kit.GetAgents]) whose presets — model, system prompt, tool
	// allowlist, temperature, and timeout — apply as defaults. Explicitly
	// set scalar fields on this struct (Model, SystemPrompt, Timeout,
	// Temperature) override the definition's values. Tools is the
	// exception: when the definition declares a tool allowlist, Tools acts
	// as the base set and is intersected with the allowlist — it can narrow
	// the agent's tool access but never widen it. An unknown name is an
	// error.
	Agent string

	// Model overrides the parent's model (e.g. "anthropic/claude-haiku-3-5-20241022").
	// Empty string uses the parent's current model.
	Model string

	// SystemPrompt provides domain-specific instructions for the subagent.
	// Empty string uses a minimal default prompt.
	SystemPrompt string

	// Tools overrides the tool set available to the subagent.
	// If nil and the subagent is created via the SDK (Kit.Subagent()), the
	// default set (the parent's enabled core tools, built with the parent's
	// effective shell) is used. When nested delegation is enabled (the
	// default, with MaxNestedSubagents >= 0), depth-1 subagents receive the
	// "subagent" tool so they can spawn child subagents up to depth 2; for
	// nested subagents at depth >= 1, or when MaxNestedSubagents=-1 disables
	// nested delegation, the "subagent" tool is excluded to prevent runaway
	// recursion. A parent with core tools disabled gives the subagent no core
	// tools, and a parent that set Options.Tools gives the subagent those tools.
	// An empty non-nil set gives the subagent no core tools.
	//
	// When spawned internally by the agent loop, the parent's active tool
	// set is inherited instead (see GetToolsForSubagent()), which carries
	// over extension tools and MCP tools while applying the same depth-based
	// inclusion and MaxNestedSubagents=-1 exclusion for the "subagent" tool.
	// Pass m.GetToolsForSubagent() explicitly to opt into inheritance from
	// SDK call sites.
	//
	// When Agent names a definition with a tool allowlist, this set is
	// intersected with that allowlist rather than overriding it — see the
	// Agent field documentation.
	Tools []Tool

	// NoSession, when true, uses an in-memory ephemeral session. When false
	// (default), the subagent's session is persisted and can be loaded for
	// replay/inspection. A parent with Options.NoSession always gives its
	// subagents an in-memory session.
	NoSession bool

	// SessionID resumes an existing subagent session instead of creating a
	// new one. Set it to the SessionID returned by a previous Subagent call
	// (SubagentResult.SessionID, also surfaced as subagent_session_id in the
	// subagent tool's result text and client metadata) so follow-up prompts
	// reuse the subagent's accumulated context instead of re-establishing it
	// from scratch. Mutually exclusive with NoSession. An unknown ID is an error.
	SessionID string

	// ParentSessionID overrides the parent session UUID recorded in the
	// child session's header. Empty (default) uses the calling Kit's active
	// session ID when one exists. The recorded link enables session-tree
	// navigation of delegated work (subagent runs nested under the parent).
	// Only applied when a new child session is created; resumed sessions
	// (SessionID set) keep their original parent link.
	ParentSessionID string

	// Timeout limits execution time. Zero means 5 minute default.
	Timeout time.Duration

	// Temperature overrides the sampling temperature for the subagent.
	// Nil inherits the parent's effective setting.
	Temperature *float32

	// ThinkingLevel overrides the reasoning effort for the subagent. Values
	// are model-specific and case-sensitive; see [SupportedThinkingLevels].
	// A level that the subagent's model does not support is an error.
	//
	// Empty inherits the parent's level. If the subagent's model does not
	// support that level, the subagent uses the level that the configuration
	// gives to its model, or "off" when there is none. It does not move to
	// the nearest level. [SubagentResult] reports the level that was used.
	ThinkingLevel string

	// OnEvent, when set, receives all events from the subagent's event bus.
	// This enables the parent to stream subagent tool calls, text chunks,
	// etc. in real time.
	OnEvent func(Event)

	// runID is the registry ID for this run. The subagent tool sets it to
	// the tool call ID. Empty means a random ID.
	runID string
}

// SubagentResult contains the outcome of an in-process subagent execution.
// Errors are returned as the error return value of Subagent(), not in this struct.
type SubagentResult struct {
	// Response is the subagent's final text response.
	Response string
	// SessionID is the subagent's session identifier (for replay).
	SessionID string
	// StopReason is the LLM's finish reason for the subagent's final turn.
	StopReason string
	// Usage contains token usage from the subagent's run.
	Usage *LLMUsage
	// Elapsed is the total execution time.
	Elapsed time.Duration
	// Model is the resolved "provider/model" string of the subagent. It is
	// set as soon as the model is known, also when the run fails.
	Model string
	// ThinkingLevel is the reasoning level that the subagent used, including
	// a level from the per-model configuration. "off" means that Kit asked
	// for no reasoning effort. It is empty when the subagent did not start.
	ThinkingLevel string
	// UnsupportedThinkingLevel is the parent's thinking level when the
	// subagent's model does not support it. The subagent then used
	// ThinkingLevel in its place. It is empty when the subagent used the
	// parent's level or an explicit [SubagentConfig].ThinkingLevel.
	UnsupportedThinkingLevel string
}

// inheritProviderConfig copies the parent's effective provider/runtime
// configuration from its isolated config store onto child Options. The caller
// also copies HTTPTransport, which cannot be stored in the config store. Used by
// Kit.Subagent so the child — which owns a separate store and re-loads only
// .kit.yml / KIT_* on its own — still observes provider credentials, the
// thinking level, and sampler/token overrides the parent acquired via
// programmatic Options or runtime setters (e.g. SetThinkingLevel).
//
// max-tokens and the sampling parameters are only propagated when the parent
// explicitly set them (IsSet), preserving the tri-state precedence so per-model
// defaults still apply on the child when the parent left them unset. A nil
// child or store is a no-op.
func inheritProviderConfig(child *Options, v *viper.Viper) {
	if child == nil || v == nil {
		return
	}
	child.UserAgent = v.GetString("internal-user-agent")
	child.ProviderAPIKey = v.GetString("provider-api-key")
	child.ProviderURL = v.GetString("provider-url")
	child.ProviderWire = v.GetString("provider-wire")
	child.TLSSkipVerify = v.GetBool("tls-skip-verify")
	child.ThinkingLevel = v.GetString("thinking-level")
	if v.IsSet("max-tokens") {
		child.MaxTokens = v.GetInt("max-tokens")
	}
	if v.IsSet("temperature") {
		t := float32(v.GetFloat64("temperature"))
		child.Temperature = &t
	}
	if v.IsSet("top-p") {
		p := float32(v.GetFloat64("top-p"))
		child.TopP = &p
	}
	if v.IsSet("top-k") {
		k := int32(v.GetInt("top-k"))
		child.TopK = &k
	}
	if v.IsSet("frequency-penalty") {
		fp := float32(v.GetFloat64("frequency-penalty"))
		child.FrequencyPenalty = &fp
	}
	if v.IsSet("presence-penalty") {
		pp := float32(v.GetFloat64("presence-penalty"))
		child.PresencePenalty = &pp
	}
}

// checkSubagentThinkingLevel rejects an explicit thinking level that the
// subagent's model does not support, before the child is set up. The check
// uses the model catalog only: a model that the catalog does not know passes,
// and so does a model from a provider factory, which validates its own
// models. Provider creation in the child stays the authority.
func (m *Kit) checkSubagentThinkingLevel(model, level string) error {
	if level == "" {
		return nil
	}
	provider, modelName, err := ParseModelString(model)
	if err != nil {
		return nil
	}
	// The same lookup as provider creation: a factory on the instance, then
	// a process-wide one. hasInstanceProvider is not sufficient here, because
	// it does not see a process-wide factory when the instance has none.
	if models.HasProviderFactory(&models.ProviderConfig{ProviderFactories: m.providers}, provider) {
		return nil
	}
	if IsThinkingLevelSupported(provider, modelName, level) {
		return nil
	}
	return fmt.Errorf("subagent model %s does not support thinking level %q; supported: %v",
		model, level, SupportedThinkingLevels(provider, modelName))
}

// inheritIsolationOptions copies the parent's context-isolation settings onto
// child Options so a subagent inherits the parent's discovery boundary.
// Without it a bare parent spawns a child that re-runs project discovery and
// loads the AGENTS.md, skills and extensions the parent deliberately refused.
//
// Kept as a helper rather than an inline assignment so that any future
// isolation field is propagated by editing one place, and so the behaviour is
// testable without spawning a real subagent. A nil child or parent is a no-op.
func inheritIsolationOptions(child, parent *Options) {
	if child == nil || parent == nil {
		return
	}
	child.Bare = parent.Bare
	// The separate switches that Isolated sets. Only propagate "off": a
	// parent that did not disable a feature must not enable it on a child
	// that disabled it.
	child.SkipConfig = child.SkipConfig || parent.SkipConfig
	child.NoContextFiles = child.NoContextFiles || parent.NoContextFiles
	child.NoSkills = child.NoSkills || parent.NoSkills
	child.NoExtensions = child.NoExtensions || parent.NoExtensions
	child.NoAgents = child.NoAgents || parent.NoAgents
	// An ephemeral parent must not write session files for its children.
	child.NoSession = child.NoSession || parent.NoSession
}

// toolsIncludeMCP reports whether the provided tool set already contains any
// of the parent's loaded MCP tools (matched by prefixed name). Used to decide
// whether a spawned subagent needs to re-load MCP servers or can rely on the
// inherited tools. Returns false when there are no MCP tool names to match.
func toolsIncludeMCP(tools []Tool, mcpNames []string) bool {
	if len(mcpNames) == 0 || len(tools) == 0 {
		return false
	}
	mcpSet := make(map[string]struct{}, len(mcpNames))
	for _, n := range mcpNames {
		mcpSet[n] = struct{}{}
	}
	for _, t := range tools {
		if _, ok := mcpSet[t.Info().Name]; ok {
			return true
		}
	}
	return false
}

// Subagent spawns an in-process child Kit instance to perform a task. The
// child gets its own session, event bus, and agent loop but shares the
// parent's config (API keys, provider settings) and defaults to the parent's
// model when SubagentConfig.Model is empty.
//
// This is the recommended way to run subagents in the SDK — no subprocess,
// no kit binary dependency, native Go types for results.
// subagentDefaultTools is the tool set a subagent receives when its
// configuration names none: the parent's enabled core tools, built with the
// parent's effective shell, so that a child on an image without bash keeps
// working. When nested delegation is enabled (the default, with
// MaxNestedSubagents >= 0), depth-1 subagents receive the subagent tool so
// they can spawn nested child subagents up to depth 2; subagents at
// depth >= 1 or when MaxNestedSubagents=-1 disables nested delegation have
// the subagent tool excluded to prevent runaway recursion. A parent that
// disabled or limited its core tools (DisableCoreTools, CoreToolList) cannot
// give a child more. When the parent replaced its core tools with
// Options.Tools, the child gets those same tools (applying the same nested
// delegation rule for subagent), not the built-in ones.
func (m *Kit) subagentDefaultTools() []Tool {
	includeSubagent := m.subagentDepth < 1 && m.effectiveMaxNestedSubagents() >= 0
	if len(m.customTools) > 0 {
		tools := make([]Tool, 0, len(m.customTools))
		for _, t := range m.customTools {
			// A subagent never gets the parent's code mode tool: that
			// instance tracks the parent's tool set.
			if name := t.Info().Name; name != CodeModeToolName {
				if name == "subagent" && !includeSubagent {
					continue
				}
				tools = append(tools, t)
			}
		}
		return tools
	}
	toolOpts := []ToolOption{WithShell(m.shell)}
	if m.workDir != "" {
		toolOpts = append(toolOpts, WithWorkDir(m.workDir))
	}
	toolOpts = append(toolOpts, m.coreToolOptions...)
	var tools []Tool
	if includeSubagent {
		tools = AllTools(toolOpts...)
	} else {
		tools = SubagentTools(toolOpts...)
	}
	if m.coreToolList == nil {
		return tools
	}
	return filterToolsByName(tools, m.coreToolList)
}

// Subagent runs a child agent with the supplied prompt and configuration.
// The context controls the child run unless it is already canceled on entry:
// in that case Kit replaces it with context.Background() and the child may start,
// bounded by cfg.Timeout (five minutes by default). Do not use pre-call
// cancellation to prevent child work. Check the error before using the result.
func (m *Kit) Subagent(ctx context.Context, cfg SubagentConfig) (*SubagentResult, error) {
	if cfg.Prompt == "" {
		return nil, fmt.Errorf("subagent prompt is required")
	}
	if cfg.SessionID != "" && cfg.NoSession {
		return nil, fmt.Errorf("subagent SessionID and NoSession are mutually exclusive")
	}
	if cfg.SessionID != "" && m.opts != nil && m.opts.NoSession {
		return nil, fmt.Errorf("cannot resume subagent session: the parent uses an in-memory session (NoSession), so its subagents do too")
	}

	// Enforce subagent spawn configuration:
	// - Depth >= 2: nested subagents cannot spawn further subagents.
	// - Depth 0: check if subagents are disabled (maxSubagents < 0).
	// - Depth 1: check if nested subagents are disabled (maxNestedSubagents < 0).
	if m.subagentDepth >= 2 {
		return nil, fmt.Errorf("nested subagents cannot spawn further subagents (maximum depth reached)")
	}
	if m.subagentDepth == 0 && m.effectiveMaxSubagents() < 0 {
		return nil, fmt.Errorf("subagents are disabled (max-subagents < 0)")
	}
	if m.subagentDepth == 1 && m.effectiveMaxNestedSubagents() < 0 {
		return nil, fmt.Errorf("nested subagents are disabled (max-nested-subagents < 0)")
	}

	start := time.Now()

	// Resolve a resumable session up front: map the session UUID to its
	// JSONL file so the child opens the existing session instead of creating
	// a fresh one. Failing fast here gives the calling agent an actionable
	// error (e.g. a mistyped ID) before any expensive child init.
	var resumePath string
	if cfg.SessionID != "" {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, fmt.Errorf("cannot resume subagent session: %w", err)
		}
		resumePath, err = session.FindSessionPathByID(cwd, cfg.SessionID)
		if err != nil {
			return nil, fmt.Errorf("cannot resume subagent session: %w", err)
		}
	}

	// Resolve a named agent definition: its model, system prompt, tool
	// allowlist, temperature, and timeout act as defaults that explicitly
	// set cfg fields override. agentRestricted records whether an allowlist
	// was applied — the child must then not re-load MCP servers, which
	// would add tools beyond the allowlist.
	agentRestricted := false
	if cfg.Agent != "" {
		var err error
		agentRestricted, err = m.resolveAgentDefinition(&cfg)
		if err != nil {
			return nil, err
		}
	}

	// Default timeout.
	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = 5 * time.Minute
	}

	// Pre-flight check: if the incoming context is already dead, don't
	// waste time attempting init. This catches the case where the parent
	// generation loop's context was cancelled (e.g. user ESC, step cancel)
	// between when the LLM requested the subagent tool and when this code
	// runs. We replace it with a fresh context carrying only the timeout,
	// since the subagent should be independently bounded.
	if ctx.Err() != nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// KillSubagent cancels this context with ErrSubagentKilled as the cause.
	ctx, kill := context.WithCancelCause(ctx)
	defer kill(nil)
	// killedErr replaces err with ErrSubagentKilled when the user killed
	// the run, so callers get a clear reason instead of context.Canceled.
	killedErr := func(err error) error {
		if errors.Is(context.Cause(ctx), ErrSubagentKilled) {
			return ErrSubagentKilled
		}
		return err
	}

	// Resolve model: fall back to parent's model, and inherit the parent's
	// provider when only a bare model name is given (e.g. "claude-haiku"
	// instead of "anthropic/claude-haiku"). This avoids provider guessing.
	parentModel := m.GetModelString()
	model := cfg.Model
	if model == "" {
		model = parentModel
	} else if !strings.Contains(model, "/") {
		// Bare model name — prepend parent's provider.
		if parts := strings.SplitN(parentModel, "/", 2); len(parts) == 2 {
			model = parts[0] + "/" + model
		}
	}

	// Early validation: check model format and provider before doing any
	// expensive work (MCP init, system prompt composition, etc.). This
	// gives the calling agent immediate feedback it can act on — e.g.
	// correcting a typo — instead of waiting for a full Kit.New() cycle
	// that silently falls back to the parent model.
	if model != parentModel && !m.hasInstanceProvider(model) {
		if err := models.GetGlobalRegistry().ValidateModelString(model); err != nil {
			return nil, fmt.Errorf("invalid subagent model %q: %w", model, err)
		}
	}
	// An explicit thinking level gets the same early check. An inherited
	// level does not: the child resolves it against its model.
	if err := m.checkSubagentThinkingLevel(model, cfg.ThinkingLevel); err != nil {
		return nil, err
	}

	// Default system prompt.
	systemPrompt := cfg.SystemPrompt
	if systemPrompt == "" {
		systemPrompt = "You are a helpful coding assistant. Complete the task efficiently and thoroughly."
	}

	// Default tools: the parent's default tool set (subagentDefaultTools),
	// built with the parent's effective shell.
	tools := cfg.Tools
	if tools == nil {
		tools = m.subagentDefaultTools()
	}

	// Decide whether the child should re-load MCP servers. When the caller
	// passes an explicit tool set that ALREADY contains the parent's loaded
	// MCP tools (the internal agent-loop spawner does this via
	// GetToolsForSubagent), re-loading MCP would spin up a second set of MCP
	// server connections in the child. The inherited MCP AgentTools are
	// closures bound to the PARENT's live tool manager, so the child can call
	// them directly through the parent's existing connections — no re-load
	// needed. Detect that case and suppress the child's MCP loading.
	//
	// Note: we must pass a non-nil config with no MCPServers rather than nil.
	// A nil MCPConfig makes New() fall back to loading .kit.yml from disk,
	// which would re-spawn exactly the servers we are trying to avoid. An
	// explicit empty config takes the "pre-loaded" branch in New() and loads
	// zero servers.
	childMCPConfig := m.mcpConfig
	if agentRestricted || (cfg.Tools != nil && toolsIncludeMCP(tools, m.GetMCPToolNames())) {
		if m.mcpConfig != nil {
			cp := *m.mcpConfig
			cp.MCPServers = nil
			childMCPConfig = &cp
		} else {
			childMCPConfig = &config.Config{}
		}
	}

	// Create child Kit instance. Pass the parent's loaded MCP config to
	// avoid re-loading and re-validating config for the child.
	// Streaming is enabled explicitly — without it, non-streaming can hit
	// provider-level differences (e.g. Anthropic non-streaming timeouts with
	// extended thinking). The child gets its own config store, so this does not
	// affect any other concurrent caller.
	streamOn := true
	maxSubs := m.effectiveMaxSubagents()
	maxNested := m.effectiveMaxNestedSubagents()
	childOpts := &Options{
		Model:              model,
		SystemPrompt:       systemPrompt,
		Tools:              tools,
		CoreToolOptions:    append([]ToolOption(nil), m.coreToolOptions...),
		NoSession:          cfg.NoSession,
		SessionPath:        resumePath,
		Quiet:              true,
		Streaming:          &streamOn,
		MCPConfig:          childMCPConfig,
		DisableCoreTools:   len(tools) == 0,
		SubagentDepth:      m.subagentDepth + 1,
		MaxSubagents:       &maxSubs,
		MaxNestedSubagents: &maxNested,
		onSubagentSlotWait: m.onSubagentSlotWait,
	}

	// Inherit the parent's effective provider/runtime configuration. Since #40
	// each Kit owns an isolated config store, so the child's New() only re-loads
	// .kit.yml / KIT_* on its own — values the parent picked up from
	// programmatic Options or runtime setters (e.g. SetThinkingLevel) would
	// otherwise be lost.
	inheritProviderConfig(childOpts, m.v)
	childOpts.HTTPTransport = m.httpTransport
	// The endpoint overrides belong to the parent's bound provider. A child
	// on a different provider resolves its own endpoint and credentials.
	if !m.endpointOverridesApply(model) {
		childOpts.ProviderAPIKey = ""
		childOpts.ProviderURL = ""
		childOpts.ProviderWire = ""
	}
	// A per-subagent temperature (explicit or from a named agent definition)
	// overrides whatever the parent's config store provided.
	if cfg.Temperature != nil {
		childOpts.Temperature = cfg.Temperature
	}
	// The parent's thinking level was selected for the parent's model. Mark
	// it as inherited, so that a child model that cannot take it uses its
	// own configured default (or no effort) and does not fail to start. An
	// explicit per-subagent level stays strict.
	childOpts.thinkingLevelInherited = true
	if cfg.ThinkingLevel != "" {
		childOpts.ThinkingLevel = cfg.ThinkingLevel
		childOpts.thinkingLevelInherited = false
	}
	// Propagate the parent's MCP task configuration so a child subagent
	// invoking long-running MCP tools observes the same per-server modes,
	// timeouts, and progress callback as the parent. Without this, child
	// agents would silently fall back to MCPTaskModeAuto with default
	// polling and no progress feedback even when the parent had configured
	// custom values.
	inheritMCPTaskOptions(childOpts, m.opts)
	// Propagate context isolation. A bare parent must not spawn a child that
	// re-discovers the working directory: the child would load AGENTS.md,
	// skills and extensions the parent deliberately refused, reintroducing
	// exactly the context (and the arbitrary extension code) bare mode exists
	// to keep out.
	inheritIsolationOptions(childOpts, m.opts)
	// Propagate instance provider factories so a child can use the same
	// application-provided backends as the parent.
	childOpts.Providers = m.providers
	childOpts.DecisionProviders = m.decisionProviders

	// Register the run so that it can be listed and killed.
	runID, unregister := m.subagents.add(RunningSubagent{
		ID:        cfg.runID,
		Prompt:    cfg.Prompt,
		Agent:     cfg.Agent,
		Model:     model,
		StartedAt: start,
	}, kill)
	defer unregister()
	parentSessionPath := m.GetSessionPath()
	parentSessionID := m.GetSessionID()
	registryParentID := cfg.ParentSessionID
	if registryParentID == "" {
		registryParentID = parentSessionID
	}
	m.subagents.update(runID, func(s *SubagentRun) { s.ParentSessionID = registryParentID })

	// report holds what the caller learns about the child's setup, also when
	// the run fails: the model, and after New the thinking level.
	report := SubagentResult{Model: model}
	failed := func() *SubagentResult {
		r := report
		r.Elapsed = time.Since(start)
		return &r
	}

	// Acquire concurrency slot (queues if max-subagents or max-nested-subagents is reached).
	release, err := m.acquireSubagentSlot(ctx)
	if err != nil {
		finalErr := err
		if kerr := killedErr(err); kerr != err {
			finalErr = kerr
		}
		status := "failed"
		if errors.Is(finalErr, ErrSubagentKilled) {
			status = "stopped"
		} else if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			status = "timed_out"
		}
		m.subagents.update(runID, func(s *SubagentRun) { s.Status = status; s.Error = finalErr.Error(); s.FinishedAt = time.Now() })
		if errors.Is(finalErr, ErrSubagentKilled) {
			return failed(), finalErr
		}
		return failed(), fmt.Errorf("failed to acquire subagent slot: %w", finalErr)
	}
	defer release()
	m.subagents.update(runID, func(s *SubagentRun) { s.Status = "running" })

	child, err := New(ctx, childOpts)
	if err != nil {
		finalErr := err
		if kerr := killedErr(err); kerr != err {
			finalErr = kerr
		}
		status := "failed"
		if errors.Is(finalErr, ErrSubagentKilled) {
			status = "stopped"
		} else if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			status = "timed_out"
		}
		m.subagents.update(runID, func(s *SubagentRun) { s.Status = status; s.Error = finalErr.Error(); s.FinishedAt = time.Now() })
		if errors.Is(finalErr, ErrSubagentKilled) {
			return failed(), finalErr
		}
		return failed(), fmt.Errorf("failed to create subagent: %w", finalErr)
	}
	defer func() { _ = child.Close() }()
	m.subagents.update(runID, func(s *SubagentRun) { s.SessionID = child.GetSessionID(); s.Status = "running" })
	if resolved := child.GetModelString(); resolved != "" {
		report.Model = resolved
	}
	report.ThinkingLevel = child.GetThinkingLevel()
	if inherited := childOpts.ThinkingLevel; childOpts.thinkingLevelInherited && inherited != "" && inherited != report.ThinkingLevel {
		// The child's model does not take the parent's level, so the child
		// replaced it. Tell the caller, so that the change is not silent.
		report.UnsupportedThinkingLevel = inherited
	}

	// Link the child session to the parent so delegated work can be traced
	// from either direction: the parent receives the child's session ID in
	// the result (and as subagent_session_id tool metadata), and the child's
	// header records the parent session. Only newly created sessions are
	// stamped — resumed sessions keep their original parent link.
	if cfg.SessionID == "" {
		parentID := cfg.ParentSessionID
		if parentID == "" && parentSessionPath != "" {
			// Only auto-link when the parent session is persisted — a link
			// to an ephemeral in-memory parent session would never resolve.
			parentID = parentSessionID
		}
		if parentID != "" {
			if ts := child.GetTreeSession(); ts != nil {
				if err := ts.SetParentLink(parentSessionPath, parentID, cfg.Prompt); err != nil {
					log.Printf("Warning: failed to link subagent session to parent: %v", err)
				}
			}
		}
	}

	// Forward events to parent if requested.
	child.Subscribe(func(e Event) {
		m.subagents.addEvent(runID, e)
		if cfg.OnEvent != nil {
			cfg.OnEvent(e)
		}
	})

	// Clear any inherited parent TodoStore from the context so the child's
	// generate path creates and injects its own session-backed store for its
	// own session (or uses its inherited explicit store).
	childCtx := core.ContextWithTodoStore(ctx, nil)

	// Run the prompt.
	result, err := child.PromptResult(childCtx, cfg.Prompt)
	elapsed := time.Since(start)

	if err != nil {
		finalErr := killedErr(err)
		status := "failed"
		if errors.Is(finalErr, ErrSubagentKilled) {
			status = "stopped"
		} else if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			status = "timed_out"
		}
		m.subagents.update(runID, func(s *SubagentRun) { s.Status = status; s.Error = finalErr.Error(); s.FinishedAt = time.Now() })
		return failed(), finalErr
	}
	m.subagents.update(runID, func(s *SubagentRun) { s.Status = "completed"; s.FinishedAt = time.Now() })

	subResult := report
	subResult.Response = result.Response
	subResult.SessionID = child.GetSessionID()
	subResult.StopReason = result.StopReason
	subResult.Elapsed = elapsed
	if result.TotalUsage != nil {
		subResult.Usage = result.TotalUsage
	}

	return &subResult, nil
}

// ---------------------------------------------------------------------------
// Shared generation helpers
// ---------------------------------------------------------------------------

// effectiveTodoStore returns the TodoStore to use for generation:
// 1. Explicit store from CoreToolOptions.WithTodoStore (highest precedence)
// 2. Session-backed store if a session is active
// 3. nil (tool will fall back to its internal in-memory store)
func (m *Kit) effectiveTodoStore() core.TodoStore {
	if m.explicitTodoStore != nil {
		return m.explicitTodoStore
	}
	if m.session != nil {
		return newSessionTodoStore(m.session)
	}
	return nil
}

// generate calls the agent's generation loop with event-emitting handlers.
// All prompt modes (Prompt, Steer, FollowUp, PromptWithOptions) share this
// single code path so callback wiring is never duplicated.
func (m *Kit) generate(ctx context.Context, messages []fantasy.Message) (*agent.GenerateWithLoopResult, error) {
	ctx = core.WithJobService(ctx, &turnJobService{kit: m})
	if core.TodoStoreFromContext(ctx) == nil {
		if store := m.effectiveTodoStore(); store != nil {
			ctx = core.ContextWithTodoStore(ctx, store)
		}
	}
	// Capture the per-turn stream collector (set by runTurn) so streamed
	// deltas are recorded into TurnResult.Stream in emit order.
	collector := streamCollectorFromContext(ctx)
	// Create a per-turn steer channel and attach it to the context so the
	// agent's PrepareStep can inject steering messages between steps.
	// Messages that were injected while no turn was active (for example
	// during turn setup or compaction) are moved into the new channel so
	// the agent sees them at the first step of this turn.
	m.steerMu.Lock()
	pending := m.leftoverSteer
	m.leftoverSteer = nil
	steerCh := make(chan agent.SteerMessage, steerChBuffer+len(pending))
	for _, sm := range pending {
		steerCh <- sm
	}
	m.steerCh = steerCh
	m.steerMu.Unlock()
	defer func() {
		// Close the turn for new steer messages and keep any unconsumed
		// ones in leftoverSteer so DrainSteer() (or the next turn) can
		// deliver them. InjectSteerWithFiles sends only while holding
		// steerMu, so no message can land in steerCh after this point.
		//
		// While the turn is active, leftoverSteer only holds messages that
		// did not fit in the full channel. Those are newer than the channel
		// contents, so they go after them.
		m.steerMu.Lock()
		defer m.steerMu.Unlock()
		m.steerCh = nil
		var unconsumed []agent.SteerMessage
		for {
			select {
			case msg := <-steerCh:
				unconsumed = append(unconsumed, msg)
			default:
				m.leftoverSteer = append(unconsumed, m.leftoverSteer...)
				return
			}
		}
	}()
	ctx = agent.ContextWithSteerCh(ctx, steerCh)
	ctx = agent.ContextWithSteerConsumed(ctx, func(count int) {
		m.events.emit(SteerConsumedEvent{Count: count})
	})

	// Inject the in-process subagent spawner into the context so the
	// subagent core tool can create child Kit instances without
	// importing pkg/kit (which would create an import cycle).
	ctx = core.WithSubagentSpawner(ctx, func(
		spawnCtx context.Context, req core.SubagentSpawnRequest,
	) (*core.SubagentSpawnResult, error) {
		// Build OnEvent: dispatch to per-tool-call listeners if any are
		// registered via SubscribeSubagent(). Listeners are cleaned up
		// after the subagent completes.
		var onEvent func(Event)
		if listeners := m.getSubagentListenerSet(req.ToolCallID); listeners != nil {
			onEvent = listeners.emit
		}
		result, err := m.Subagent(spawnCtx, SubagentConfig{
			Prompt:        req.Prompt,
			Agent:         req.Agent,
			Model:         req.Model,
			SystemPrompt:  req.SystemPrompt,
			Timeout:       req.Timeout,
			SessionID:     req.SessionID,
			ThinkingLevel: req.ThinkingLevel,
			OnEvent:       onEvent,
			Tools:         m.GetToolsForSubagent(),
			runID:         req.ToolCallID,
		})
		m.cleanupSubagentListeners(req.ToolCallID)
		killed := errors.Is(err, ErrSubagentKilled)
		if result == nil {
			return &core.SubagentSpawnResult{Error: err, Killed: killed}, err
		}
		sr := &core.SubagentSpawnResult{
			Response:                 result.Response,
			Error:                    err,
			Killed:                   killed,
			SessionID:                result.SessionID,
			Elapsed:                  result.Elapsed,
			Model:                    result.Model,
			ThinkingLevel:            result.ThinkingLevel,
			UnsupportedThinkingLevel: result.UnsupportedThinkingLevel,
		}
		if result.Usage != nil {
			sr.InputTokens = result.Usage.InputTokens
			sr.OutputTokens = result.Usage.OutputTokens
		}
		return sr, err
	})

	// inThinkTag is the <think> tag parser state of OnStreamingResponse. A
	// step resume discards the failed step's text, so it resets this too.
	var inThinkTag bool
	return m.agent.GenerateWithCallbacks(ctx, messages, agent.GenerateCallbacks{
		OnToolCall: func(toolCallID, toolName, toolArgs string) {
			m.events.emit(ToolCallEvent{
				ToolCallID: toolCallID, ToolName: toolName, ToolKind: toolKindFor(toolName),
				ToolArgs: toolArgs, ParsedArgs: toolargs.Parse(toolArgs),
			})
		},
		OnToolExecution: func(toolCallID, toolName, toolArgs string, isStarting bool) {
			if isStarting {
				m.events.emit(ToolExecutionStartEvent{ToolCallID: toolCallID, ToolName: toolName, ToolKind: toolKindFor(toolName), ToolArgs: toolArgs})
			} else {
				m.events.emit(ToolExecutionEndEvent{ToolCallID: toolCallID, ToolName: toolName, ToolKind: toolKindFor(toolName)})
			}
		},
		OnToolResult: func(toolCallID, toolName, toolArgs, resultText, metadata string, isError bool) {
			evt := ToolResultEvent{
				ToolCallID: toolCallID, ToolName: toolName, ToolKind: toolKindFor(toolName),
				ToolArgs: toolArgs, ParsedArgs: toolargs.Parse(toolArgs),
				Result: resultText, IsError: isError,
			}
			if metadata != "" {
				var meta ToolResultMetadata
				if err := json.Unmarshal([]byte(metadata), &meta); err == nil {
					evt.Metadata = &meta
				}
			}
			m.events.emit(evt)
		},
		OnResponse: func(content string) {
			m.events.emit(ResponseEvent{Content: content})
		},
		OnToolCallContent: func(content string) {
			m.events.emit(ToolCallContentEvent{Content: content})
		},
		// <think> tag filtering: models like Qwen/DeepSeek wrap reasoning inside
		// <think>...</think> tags in the regular text stream. We intercept those
		// spans here and re-route them as ReasoningDeltaEvent/ReasoningCompleteEvent
		// so callers always receive clean, tag-free text and structured reasoning.
		OnStreamingResponse: func() func(chunk string) {
			const (
				thinkOpen  = "<think>"
				thinkClose = "</think>"
			)
			return func(chunk string) {
				remaining := chunk
				for remaining != "" {
					if inThinkTag {
						i := strings.Index(remaining, thinkClose)
						if i == -1 {
							m.events.emit(ReasoningDeltaEvent{Delta: remaining})
							collector.add(StreamEvent{Kind: StreamEventReasoningDelta, Reasoning: remaining})
							return
						}
						if i > 0 {
							m.events.emit(ReasoningDeltaEvent{Delta: remaining[:i]})
							collector.add(StreamEvent{Kind: StreamEventReasoningDelta, Reasoning: remaining[:i]})
						}
						inThinkTag = false
						m.events.emit(ReasoningCompleteEvent{})
						collector.add(StreamEvent{Kind: StreamEventReasoningEnd})
						remaining = remaining[i+len(thinkClose):]
					} else {
						i := strings.Index(remaining, thinkOpen)
						if i == -1 {
							m.events.emit(MessageUpdateEvent{Chunk: remaining})
							collector.add(StreamEvent{Kind: StreamEventTextDelta, Text: remaining})
							return
						}
						if i > 0 {
							m.events.emit(MessageUpdateEvent{Chunk: remaining[:i]})
							collector.add(StreamEvent{Kind: StreamEventTextDelta, Text: remaining[:i]})
						}
						inThinkTag = true
						collector.add(StreamEvent{Kind: StreamEventReasoningStart})
						remaining = remaining[i+len(thinkOpen):]
					}
				}
			}
		}(),
		OnReasoningDelta: func(delta string) {
			m.events.emit(ReasoningDeltaEvent{Delta: delta})
			collector.add(StreamEvent{Kind: StreamEventReasoningDelta, Reasoning: delta})
		},
		OnReasoningComplete: func() {
			m.events.emit(ReasoningCompleteEvent{})
			collector.add(StreamEvent{Kind: StreamEventReasoningEnd})
		},
		OnToolOutput: func(toolCallID, toolName, chunk string, isStderr bool) {
			m.events.emit(ToolOutputEvent{
				ToolCallID: toolCallID,
				ToolName:   toolName,
				Chunk:      chunk,
				IsStderr:   isStderr,
			})
		},
		// Persist step messages incrementally so that progress survives
		// crashes and long-running turns don't lose work.
		//
		// The whole step goes through appendMessages so that a session
		// manager implementing [StepAppender] can commit the assistant
		// message and its tool results atomically. Without that, a crash
		// between the two writes orphans the tool call.
		OnStepMessagesChecked: func(stepMessages []fantasy.Message) (int, error) {
			return appendMessages(ctx, m.session, stepMessages)
		},
		OnStepUsage: func(inputTokens, outputTokens, cacheReadTokens, cacheCreationTokens int64) {
			if m.v.GetBool("debug") {
				log.Printf("DEBUG Kit.generate emitting StepUsageEvent: input=%d output=%d cacheRead=%d cacheCreate=%d",
					inputTokens, outputTokens, cacheReadTokens, cacheCreationTokens,
				)
			}
			m.events.emit(StepUsageEvent{
				InputTokens:      uint64(inputTokens),
				OutputTokens:     uint64(outputTokens),
				CacheReadTokens:  uint64(cacheReadTokens),
				CacheWriteTokens: uint64(cacheCreationTokens),
			})
		},
		// Password prompt handler for sudo commands
		OnPasswordPrompt: func(prompt string) (string, bool) {
			responseCh := make(chan PasswordPromptResponse, 1)
			m.events.emit(PasswordPromptEvent{
				Prompt:     prompt,
				ResponseCh: responseCh,
			})
			// emit is synchronous: every listener has already run (and, per the
			// PasswordPromptEvent contract, replied) by the time it returns. If
			// no reply is buffered there is no responder — headless embedders,
			// or no subscriber at all — and blocking would wedge the bash tool
			// (and the whole agent turn) forever. Treat that as cancelled.
			select {
			case resp := <-responseCh:
				return resp.Password, resp.Cancelled
			default:
				return "", true
			}
		},
		// Tool call argument streaming
		OnToolCallStart: func(toolCallID, toolName string) {
			m.events.emit(ToolCallStartEvent{
				ToolCallID: toolCallID,
				ToolName:   toolName,
				ToolKind:   toolKindFor(toolName),
			})
			collector.add(StreamEvent{Kind: StreamEventToolCallChunk, ToolID: toolCallID, ToolName: toolName})
		},
		OnToolCallDelta: func(toolCallID, delta string) {
			m.events.emit(ToolCallDeltaEvent{
				ToolCallID: toolCallID,
				Delta:      delta,
			})
			collector.add(StreamEvent{Kind: StreamEventToolCallChunk, ToolID: toolCallID, Args: delta})
		},
		OnToolCallEnd: func(toolCallID string) {
			m.events.emit(ToolCallEndEvent{
				ToolCallID: toolCallID,
			})
		},

		// New callbacks for previously unwired agent lifecycle events.
		OnStepStart: func(stepNumber int, model string) {
			// Output from here on belongs to this step. A step resume
			// removes it from TurnResult.Stream.
			collector.markStep()
			m.events.emit(StepStartEvent{StepNumber: stepNumber, Model: model})
		},
		OnStepFinish: func(stepNumber int, hasToolCalls bool, finishReason string, usage fantasy.Usage, model string) {
			m.events.emit(StepFinishEvent{
				StepNumber:   stepNumber,
				HasToolCalls: hasToolCalls,
				Model:        model,
				FinishReason: finishReason,
				Usage:        usage,
			})
		},
		OnTextStart: func(id string) {
			m.events.emit(TextStartEvent{ID: id})
		},
		OnTextEnd: func(id string) {
			m.events.emit(TextEndEvent{ID: id})
		},
		OnReasoningStart: func(id string) {
			m.events.emit(ReasoningStartEvent{ID: id})
		},
		OnWarnings: func(warnings []string) {
			m.events.emit(WarningsEvent{Warnings: warnings})
		},
		OnSource: func(sourceType, id, url, title string) {
			m.events.emit(SourceEvent{
				SourceType: sourceType,
				ID:         id,
				URL:        url,
				Title:      title,
			})
		},
		OnStreamFinish: func(usage fantasy.Usage, finishReason string) {
			m.events.emit(StreamFinishEvent{
				Usage:        usage,
				FinishReason: finishReason,
			})
		},
		OnError: func(err error) {
			m.events.emit(ErrorEvent{Error: err})
		},
		OnRetryScheduled: func(attempt int, err error, delay time.Duration) {
			m.events.emit(RetryEvent{Attempt: attempt, Error: err, Delay: delay})
		},
		OnStepResume: func(stepNumber, resume int, err error, delay time.Duration) {
			collector.discardStep()
			inThinkTag = false
			m.events.emit(StepResumeEvent{StepNumber: stepNumber, Resume: resume, Error: err, Delay: delay})
		},
		// PrepareStep hook — compose with steering (handled in agent layer)
		// and then run SDK consumer hooks.
		RequestSnapshot: func() (string, []fantasy.AgentTool) {
			m.catalogueMu.Lock()
			defer m.catalogueMu.Unlock()
			return m.agent.RequestSnapshot()
		},
		OnStepContext: func() agent.StepContextHandler {
			if !m.stepContext.hasHooks() {
				return nil
			}
			return func(ctx context.Context, step int, model string) context.Context {
				return m.stepContext.chain(StepContextHook{Context: ctx, StepNumber: step, Model: model},
					func(input StepContextHook, result context.Context) StepContextHook {
						input.Context = result
						return input
					}).Context
			}
		}(),
		OnPrepareStep: func() agent.PrepareStepHandler {
			if !m.prepareStep.hasHooks() {
				return nil
			}
			return func(ctx context.Context, stepNumber int, messages []fantasy.Message) *agent.PrepareStepUpdate {
				hookResult := m.prepareStep.run(PrepareStepHook{
					Context:    ctx,
					StepNumber: stepNumber,
					Messages:   messages,
				})
				if hookResult == nil ||
					(hookResult.Error == nil && hookResult.Messages == nil &&
						hookResult.ToolChoice == nil &&
						hookResult.Tools == nil) {
					return nil
				}
				return &agent.PrepareStepUpdate{
					Error:      hookResult.Error,
					Messages:   hookResult.Messages,
					ToolChoice: hookResult.ToolChoice,
					Tools:      hookResult.Tools,
				}
			}
		}(),
	})
}

// persistGenerationRemainder persists messages produced by generation that
// were not already persisted incrementally by the onStepMessages callback.
// sentCount is the number of input messages sent to the LLM (the prefix of
// result.ConversationMessages to skip). Safe to call with a nil result.
//
// Writes retain ctx values but use a detached, bounded deadline so completed
// work can survive turn cancellation. See the Cancellation section on [StepAppender].
func (m *Kit) persistGenerationRemainder(ctx context.Context, result *agent.GenerateWithLoopResult, sentCount int) error {
	if result == nil || len(result.ConversationMessages) <= sentCount {
		return nil
	}
	newMessages := result.ConversationMessages[sentCount:]
	if result.PersistedMessageCount >= len(newMessages) {
		return nil
	}
	// The remainder can span a complete assistant + tool-result pair, so it is
	// persisted as one group to keep [StepAppender] implementations atomic.
	// Do not retry a failed write within the same turn. A legacy backend may
	// have committed an unconfirmed write; retrying it can duplicate history.
	if result.PersistenceError != nil {
		return result.PersistenceError
	}
	n, err := appendMessages(ctx, m.session, newMessages[result.PersistedMessageCount:])
	result.PersistedMessageCount += n
	result.PersistenceError = err
	return err
}

// runTurn is the shared lifecycle for every prompt mode:
//  1. Run BeforeTurn hooks (can modify prompt, inject messages).
//  2. Persist pre-generation messages to the tree session.
//  3. Build context from the tree (walks leaf-to-root for current branch).
//  4. Emit turn/message start events.
//  5. Run generation (messages are persisted incrementally per step).
//  6. Persist any remaining messages not covered by incremental persistence.
//  7. Emit turn/message end events.
//  8. Run AfterTurn hooks.
//
// During generation, each completed step's messages are persisted immediately
// via the onStepMessages callback. Tool calls are always persisted as
// call/response pairs (assistant + tool messages together). Reasoning and
// text-only assistant messages are persisted as soon as their step completes.
// This ensures long-running turns don't lose progress on crash or cancellation.
//
// promptLabel is the human-readable label emitted in TurnStartEvent.Prompt.
// prompt is the raw user text passed to BeforeTurn hooks.
func (m *Kit) runTurn(ctx context.Context, promptLabel string, prompt string, preMessages []fantasy.Message) (*TurnResult, error) {
	release, err := m.acquireTurn(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	return m.runTurnLocked(ctx, promptLabel, prompt, preMessages)
}

func (m *Kit) runTurnLocked(ctx context.Context, promptLabel string, prompt string, preMessages []fantasy.Message) (*TurnResult, error) {
	state, initErr := m.initJobs()
	if initErr != nil {
		return nil, initErr
	}
	ctx, cancelTurn := context.WithCancel(ctx)
	defer cancelTurn()
	stopLifetime := context.AfterFunc(state.lifetime, cancelTurn)
	defer stopLifetime()

	// Expand /<skill-name> commands — reads the skill file, wraps it in a
	// <skill_content> block, and appends any trailing user args.
	if expanded, err := m.expandSkillCommand(ctx, prompt); err != nil {
		return nil, err
	} else if expanded != prompt {
		prompt = expanded
		// Replace the last user message in preMessages with the expanded text,
		// preserving any file parts (e.g. clipboard images).
		for i := len(preMessages) - 1; i >= 0; i-- {
			if preMessages[i].Role == fantasy.MessageRoleUser {
				files := extractFileParts(preMessages[i])
				preMessages[i] = fantasy.NewUserMessage(expanded, files...)
				break
			}
		}
	}

	// Run BeforeTurn hooks — can modify the prompt, inject system/context messages.
	if hookResult := m.beforeTurn.run(BeforeTurnHook{Prompt: prompt}); hookResult != nil {
		// Override prompt text in the last user message, preserving
		// any file parts (e.g. clipboard images).
		if hookResult.Prompt != nil {
			for i := len(preMessages) - 1; i >= 0; i-- {
				if preMessages[i].Role == fantasy.MessageRoleUser {
					files := extractFileParts(preMessages[i])
					preMessages[i] = fantasy.NewUserMessage(*hookResult.Prompt, files...)
					break
				}
			}
		}
		// Inject messages before the original preMessages.
		var injected []fantasy.Message
		if hookResult.SystemPrompt != nil {
			injected = append(injected, fantasy.NewSystemMessage(*hookResult.SystemPrompt))
		}
		if hookResult.InjectText != nil {
			injected = append(injected, fantasy.NewUserMessage(*hookResult.InjectText))
		}
		if len(injected) > 0 {
			preMessages = append(injected, preMessages...)
		}
	}

	// Persist pre-generation messages to session.
	if _, err := appendMessages(ctx, m.session, preMessages); err != nil {
		m.events.emit(TurnEndEvent{Error: err})
		m.afterTurn.run(AfterTurnHook{Error: err})
		return &TurnResult{SessionID: m.GetSessionID(), Messages: m.session.GetMessages(), Incomplete: true}, err
	}

	if accepted, ok := ctx.Value(jobAcceptanceKey{}).(func()); ok {
		accepted()
	}

	// Auto-compact if enabled and conversation is near the context limit.
	if m.autoCompact && m.ShouldCompact() {
		_, _ = m.compactInternal(ctx, m.compactionOpts, "", true) // best-effort, automatic
	}

	// Build context from the session so only the current branch is sent.
	messages, _, _ := m.session.BuildContext()

	// Run ContextPrepare hooks — extensions can filter, reorder, or inject messages.
	if hookResult := m.contextPrepare.run(ContextPrepareHook{Messages: messages}); hookResult != nil && hookResult.Messages != nil {
		messages = hookResult.Messages
	}

	sentCount := len(messages)

	// Attach a per-turn stream collector and halt holder so generate's
	// callbacks can capture delta events (TurnResult.Stream) and tools can
	// signal loop termination (TurnResult.FinalValue / HaltedByTool).
	collector := &streamCollector{}
	holder := &haltHolder{}
	ctx = context.WithValue(ctx, streamCollectorKey{}, collector)
	ctx = context.WithValue(ctx, haltHolderKey{}, holder)

	m.events.emit(TurnStartEvent{Prompt: promptLabel})
	m.events.emit(MessageStartEvent{})

	result, err := m.generate(ctx, messages)

	// Reactive compaction (issue #85): when the provider rejected the
	// request because the context window was exceeded, compact the
	// conversation and replay the turn once instead of failing. This is the
	// safety net for token-estimate drift and huge mid-turn tool results
	// that the proactive ShouldCompact() check cannot catch. A single-retry
	// guard (no loop) prevents compact/overflow cycles.
	if isContextOverflow(err) && (result == nil || result.PartialText == "") {
		// Persist completed-step messages from the failed attempt first so
		// compaction and the rebuilt context include them — the replay then
		// resumes from where the turn overflowed rather than restarting.
		persistErr := m.persistGenerationRemainder(ctx, result, sentCount)

		if persistErr != nil {
			err = errors.Join(err, persistErr)
		} else if retryMessages, retryErr := m.prepareOverflowRetry(ctx); retryErr != nil {
			// Recovery impossible — wrap the original provider error with
			// the recovery failure. ClassifyProviderError below still maps
			// the chain to ErrContextOverflow, so the errors.Is contract
			// holds even when the provider error was raw text.
			err = fmt.Errorf("conversation too large to compact — context-overflow recovery failed (%v): %w", retryErr, err)
		} else {
			// Discard stream deltas captured during the failed attempt so
			// TurnResult.Stream reflects only the replay.
			collector.drain()
			sentCount = len(retryMessages)
			result, err = m.generate(ctx, retryMessages)
			if isContextOverflow(err) {
				err = fmt.Errorf("conversation too large to compact — still exceeds the model context window after compaction: %w", err)
			}
		}
	}

	err = errors.Join(err, m.persistGenerationRemainder(ctx, result, sentCount))
	if err != nil {
		partial := &TurnResult{SessionID: m.GetSessionID(), Incomplete: true, Stream: collector.drain()}
		if result != nil {
			partial.Messages = result.ConversationMessages
			partial.PartialText = result.PartialText
			partial.AttemptID = result.AttemptID
			usage := result.TotalUsage
			partial.TotalUsage = &usage
			if result.FinalResponse != nil {
				partial.Response = result.FinalResponse.Content.Text()
			}
			if result.PartialText != "" {
				if appender, ok := m.session.(IncompleteOutputAppender); ok {
					writeCtx, cancel := persistenceContext(ctx)
					_, writeErr := appender.AppendIncompleteOutput(writeCtx, IncompleteOutput{AttemptID: result.AttemptID, Text: result.PartialText, Incomplete: true})
					cancel()
					if writeErr != nil {
						err = errors.Join(err, fmt.Errorf("persist incomplete output: %w", writeErr))
					}
				}
			}
		} else {
			partial.Messages = messages
		}
		if halted, toolName, value := holder.snapshot(); halted {
			partial.HaltedByTool = toolName
			partial.FinalValue = value
		}
		m.events.emit(TurnEndEvent{Error: err})
		m.afterTurn.run(AfterTurnHook{Error: err})
		return partial, ClassifyProviderError(err)
	}

	responseText := result.FinalResponse.Content.Text()

	// Store the API-reported token count so GetContextStats() matches the
	// built-in status bar. The context window is filled by all token
	// categories: non-cached input, cache reads, cache writes, and output.
	// With Anthropic prompt caching, InputTokens can be near-zero while
	// CacheReadTokens/CacheCreationTokens hold the bulk of the context.
	// The messages of the turn are in the session at this point (see
	// persistGenerationRemainder above), so the estimate that
	// setContextBaseline records covers the same conversation as the count.
	if result.FinalResponse != nil {
		u := result.FinalResponse.Usage
		m.setContextBaseline(int(u.InputTokens) + int(u.CacheReadTokens) + int(u.CacheCreationTokens) + int(u.OutputTokens))
	}

	stopReason := result.StopReason

	m.events.emit(MessageEndEvent{Content: responseText})
	m.events.emit(TurnEndEvent{Response: responseText, StopReason: stopReason})

	// Run AfterTurn hooks.
	m.afterTurn.run(AfterTurnHook{Response: responseText})

	// Build TurnResult with usage stats.
	turnResult := &TurnResult{
		Response:   responseText,
		AttemptID:  result.AttemptID,
		StopReason: stopReason,
		SessionID:  m.GetSessionID(),
		Messages:   result.ConversationMessages,
	}
	totalUsage := result.TotalUsage
	turnResult.TotalUsage = &totalUsage
	if result.FinalResponse != nil {
		finalUsage := result.FinalResponse.Usage
		turnResult.FinalUsage = &finalUsage
	}

	// Surface captured stream deltas and any tool-driven halt signal.
	turnResult.Stream = collector.drain()
	if halted, toolName, value := holder.snapshot(); halted {
		turnResult.HaltedByTool = toolName
		turnResult.FinalValue = value
	}

	return turnResult, nil
}

// ---------------------------------------------------------------------------
// Prompt modes
// ---------------------------------------------------------------------------

// Prompt sends a message to the agent and returns the response. The agent may
// use tools as needed to generate the response. The conversation history is
// automatically maintained in the tree session. Lifecycle events are emitted
// to all registered subscribers. Returns an error if generation fails.
func (m *Kit) Prompt(ctx context.Context, message string) (string, error) {
	result, err := m.runTurn(ctx, message, message, []fantasy.Message{
		fantasy.NewUserMessage(message),
	})
	if err != nil {
		return "", err
	}
	return result.Response, nil
}

// Steer injects a system-level instruction and triggers a new agent turn.
// Use Steer to dynamically adjust agent behavior mid-conversation without a
// visible user message — for example, changing tone, focus, or constraints.
//
// Under the hood, Steer appends a system message (the instruction) followed by
// a synthetic user message so the agent acknowledges and follows the directive.
// Both messages are persisted to the session.
func (m *Kit) Steer(ctx context.Context, instruction string) (string, error) {
	result, err := m.runTurn(ctx, "[steer] "+instruction, instruction, []fantasy.Message{
		fantasy.NewSystemMessage(instruction),
		fantasy.NewUserMessage("Please acknowledge and follow the above instruction."),
	})
	if err != nil {
		return "", err
	}
	return result.Response, nil
}

// FollowUp continues the conversation without explicit new user input.
// If text is empty, "Continue." is used as the prompt. Use FollowUp when the
// agent's previous response was truncated or you want the agent to elaborate.
//
// Returns an error if there are no previous messages in the session.
func (m *Kit) FollowUp(ctx context.Context, text string) (string, error) {
	// Verify there is conversation history to follow up on.
	if len(m.session.GetMessages()) == 0 {
		return "", fmt.Errorf("cannot follow up: no previous messages")
	}

	if text == "" {
		text = "Continue."
	}

	result, err := m.runTurn(ctx, "[follow-up]", text, []fantasy.Message{
		fantasy.NewUserMessage(text),
	})
	if err != nil {
		return "", err
	}
	return result.Response, nil
}

// SteerMessage is a queued mid-turn steering message (text plus optional
// file attachments) as returned by DrainSteer.
type SteerMessage = agent.SteerMessage

// steerChBuffer is the base capacity of the per-turn steer channel.
const steerChBuffer = 16

// InjectSteer sends a steering message into the currently active agent turn.
// The message will be injected as a user message between steps (after the
// current tool execution finishes, before the next LLM call). The injected
// message stays in the conversation for all later steps and is saved to the
// session. If no turn is active, the message is kept and delivered at the
// first step of the next turn, or returned by DrainSteer. Use
// Prompt()/Steer() to start a new turn from the idle state.
//
// InjectSteer is safe to call from any goroutine. Multiple calls queue
// messages in order; all pending steer messages are drained and injected
// together at the next step boundary.
//
// This is the preferred way to redirect an agent mid-turn without cancelling
// in-progress tool execution.
func (m *Kit) InjectSteer(message string) {
	m.InjectSteerWithFiles(message, nil)
}

// InjectSteerWithFiles sends a steering message with optional file attachments
// (e.g. pasted images) into the currently active agent turn. Behaves like
// InjectSteer but includes file parts in the injected user message.
func (m *Kit) InjectSteerWithFiles(message string, files []LLMFilePart) {
	msg := agent.SteerMessage{Text: message, Files: files}
	m.steerMu.Lock()
	defer m.steerMu.Unlock()
	if m.steerCh != nil {
		select {
		case m.steerCh <- msg:
			return
		default:
			// Channel full: keep the message as a leftover so it is
			// never dropped. It is delivered after this turn.
		}
	}
	// No active turn (or channel full): keep the message so the next
	// turn or DrainSteer() delivers it.
	m.leftoverSteer = append(m.leftoverSteer, msg)
}

// IsGenerating returns true if an agent turn is currently in progress.
// Use this to decide between InjectSteer (mid-turn) and Prompt (new turn).
func (m *Kit) IsGenerating() bool {
	m.steerMu.Lock()
	defer m.steerMu.Unlock()
	return m.steerCh != nil
}

// DrainSteer removes and returns all unconsumed steer messages. Called after
// a turn completes so the app layer can process any steer messages that
// arrived after the last PrepareStep fired (e.g. during a text-only response
// with no tool calls, or after the agent finished its last step), or that
// were injected while no turn was active.
func (m *Kit) DrainSteer() []SteerMessage {
	m.steerMu.Lock()
	defer m.steerMu.Unlock()

	// If a turn is still active, drain the live channel first. While a
	// turn is active, leftoverSteer only holds messages that did not fit
	// in the full channel, so they are newer than the channel contents.
	var msgs []agent.SteerMessage
	if m.steerCh != nil {
	drain:
		for {
			select {
			case msg := <-m.steerCh:
				msgs = append(msgs, msg)
			default:
				break drain
			}
		}
	}
	msgs = append(msgs, m.leftoverSteer...)
	m.leftoverSteer = nil
	if len(msgs) == 0 {
		return nil
	}
	return msgs
}

// PromptOptions configures a single PromptWithOptions call.
type PromptOptions struct {
	// SystemMessage is prepended as a system message before the user prompt.
	// Use it to inject per-call instructions or context without permanently
	// modifying the agent's system prompt.
	SystemMessage string

	// Model overrides the agent's configured model for this call only. Empty
	// string means "use the agent's default". The previous model is restored
	// after the call returns.
	Model string

	// ThinkingLevel overrides the agent's reasoning level for this call only
	// (e.g. "off", "low", "medium", "high"). Empty string means "use the
	// agent's default". The previous level is restored after the call.
	ThinkingLevel string

	// ExtraTools are added to the effective tool set for this call only and
	// removed afterwards.
	ExtraTools []Tool

	// ProviderURL overrides the provider base URL for this call only. Useful
	// for multi-tenant embedders that resolve endpoints per request. The
	// previous value is restored after the call.
	ProviderURL string

	// ProviderAPIKey overrides the provider credential for this call only.
	// The previous value is restored after the call.
	ProviderAPIKey string
}

// applyPromptOptions applies the per-call overrides in opts to the shared
// agent state and returns a restore function that reverts every change. It
// holds promptOptsMu for the lifetime of the override window (the returned
// restore releases it), so concurrent option-driven prompts are serialized.
// On error nothing is changed and the lock is released.
func (m *Kit) applyPromptOptions(ctx context.Context, opts PromptOptions) (func(), error) {
	needsModelRebuild := opts.Model != "" || opts.ThinkingLevel != "" ||
		opts.ProviderURL != "" || opts.ProviderAPIKey != ""
	if !needsModelRebuild && len(opts.ExtraTools) == 0 {
		return func() {}, nil
	}

	m.promptOptsMu.Lock()
	var restores []func()
	restore := func() {
		for _, restore := range slices.Backward(restores) {
			restore()
		}
		m.promptOptsMu.Unlock()
	}

	// Extra tools (additive) — restored by re-setting the prior slice.
	if len(opts.ExtraTools) > 0 {
		prev := m.agent.GetExtraTools()
		merged := make([]Tool, 0, len(prev)+len(opts.ExtraTools))
		merged = append(merged, prev...)
		merged = append(merged, opts.ExtraTools...)
		m.agent.SetExtraTools(merged)
		restores = append(restores, func() { m.agent.SetExtraTools(prev) })
	}

	if needsModelRebuild {
		prevModel := m.modelString
		prevThinkingSet := m.v.IsSet("thinking-level")
		prevThinking := m.v.GetString("thinking-level")
		prevURLSet := m.v.IsSet("provider-url")
		prevURL := m.v.GetString("provider-url")
		prevKeySet := m.v.IsSet("provider-api-key")
		prevKey := m.v.GetString("provider-api-key")
		prevEndpointProvider := m.endpointProvider

		if opts.ThinkingLevel != "" {
			m.v.Set("thinking-level", opts.ThinkingLevel)
		}
		if opts.ProviderURL != "" {
			m.v.Set("provider-url", opts.ProviderURL)
		}
		if opts.ProviderAPIKey != "" {
			m.v.Set("provider-api-key", opts.ProviderAPIKey)
		}

		targetModel := opts.Model
		if targetModel == "" {
			targetModel = prevModel
		}
		// A per-call endpoint override is for the model of this call, so bind
		// it to that model's provider for the duration of the call.
		if opts.ProviderURL != "" || opts.ProviderAPIKey != "" {
			m.endpointProvider = endpointProviderFor(m.v, targetModel)
		}
		// promptOptsMu is already held here and in the restore below, so
		// call setModelLocked: SetModel would take the lock again and block.
		if err := m.setModelLocked(ctx, targetModel); err != nil {
			// Revert config keys we may have set, then unwind prior restores.
			m.endpointProvider = prevEndpointProvider
			restoreViperString(m.v, "thinking-level", prevThinking, prevThinkingSet)
			restoreViperString(m.v, "provider-url", prevURL, prevURLSet)
			restoreViperString(m.v, "provider-api-key", prevKey, prevKeySet)
			restore()
			return nil, err
		}
		restores = append(restores, func() {
			m.endpointProvider = prevEndpointProvider
			restoreViperString(m.v, "thinking-level", prevThinking, prevThinkingSet)
			restoreViperString(m.v, "provider-url", prevURL, prevURLSet)
			restoreViperString(m.v, "provider-api-key", prevKey, prevKeySet)
			// Use a fresh context: the rollback must complete even if the
			// caller's ctx was canceled or expired during the call, otherwise
			// the per-call model override would leak into subsequent calls.
			_ = m.setModelLocked(context.Background(), prevModel)
		})
	}

	return restore, nil
}

// restoreViperString restores a config key to its prior value, clearing it
// back to the unset state when it was not explicitly set before.
func restoreViperString(v *viper.Viper, key, prev string, wasSet bool) {
	if wasSet {
		v.Set(key, prev)
		return
	}
	v.Set(key, "")
}

// PromptWithOptions sends a message with per-call configuration. It behaves
// like Prompt but applies the overrides in opts (system message, model,
// thinking level, provider credentials, extra tools) for this call only,
// restoring the agent's prior state afterwards.
func (m *Kit) PromptWithOptions(ctx context.Context, msg string, opts PromptOptions) (string, error) {
	result, err := m.PromptResultWithOptions(ctx, msg, opts)
	if err != nil {
		return "", err
	}
	return result.Response, nil
}

// PromptResultWithOptions is the [TurnResult]-returning counterpart of
// PromptWithOptions. Like all turn-returning entry points it blocks until
// end-of-turn, so the returned TurnResult (including TurnResult.Stream) is
// complete when it returns. Per-call overrides in opts are applied for this
// call only and the agent's prior state is restored before returning.
func (m *Kit) PromptResultWithOptions(ctx context.Context, msg string, opts PromptOptions) (*TurnResult, error) {
	release, err := m.acquireTurn(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	restore, err := m.applyPromptOptions(ctx, opts)
	if err != nil {
		return nil, err
	}
	defer restore()

	var preMessages []fantasy.Message
	if opts.SystemMessage != "" {
		preMessages = append(preMessages, fantasy.NewSystemMessage(opts.SystemMessage))
	}
	preMessages = append(preMessages, fantasy.NewUserMessage(msg))

	return m.runTurnLocked(ctx, msg, msg, preMessages)
}

// PromptResult sends a message and returns the full turn result including
// usage statistics and conversation messages. Use this instead of Prompt()
// when you need more than just the response text. On a generation or storage
// error, it can return a non-nil incomplete result together with the error.
// PartialText is excluded from Messages and future model history.
//
// PromptResult blocks until end-of-turn regardless of whether streaming is
// enabled. When streaming is enabled, every delta observed during the turn is
// also captured in order in [TurnResult.Stream], so callers can assert
// streamed ordering deterministically without an OnMessageUpdate collector.
func (m *Kit) PromptResult(ctx context.Context, message string) (*TurnResult, error) {
	return m.runTurn(ctx, message, message, []fantasy.Message{
		fantasy.NewUserMessage(message),
	})
}

// ContinueResult resumes model generation from the installed session's current
// conversation without adding a user message. It returns the full turn result
// and uses the same hooks, events, streaming, persistence, and cancellation
// behavior as PromptResult. BeforeTurn hooks receive an empty prompt; prompt
// replacements have no effect, but explicit message injections still apply.
//
// ContinueResult returns an error if the current branch has no conversation
// content beyond system messages. The host must resolve pending saved tool calls
// and verify uncertain external effects before continuing; this method does not
// replay saved tool calls. New tool calls generated by the model run normally.
func (m *Kit) ContinueResult(ctx context.Context) (*TurnResult, error) {
	messages, _, _ := m.session.BuildContext()
	for _, message := range messages {
		if message.Role == fantasy.MessageRoleSystem {
			continue
		}
		for _, part := range message.Content {
			if text, ok := fantasy.AsMessagePart[fantasy.TextPart](part); ok && strings.TrimSpace(text.Text) == "" {
				continue
			}
			return m.runTurn(ctx, "[continue]", "", nil)
		}
	}
	return nil, fmt.Errorf("continue: no usable saved conversation on the current branch")
}

// PromptResultWithFiles sends a multimodal message (text + images) and returns
// the full turn result. The files parameter carries binary file data (e.g.
// clipboard images) that are included alongside the text in the user message.
func (m *Kit) PromptResultWithFiles(ctx context.Context, message string, files []LLMFilePart) (*TurnResult, error) {
	return m.runTurn(ctx, message, message, []fantasy.Message{
		fantasy.NewUserMessage(message, files...),
	})
}

// PromptResultWithMessages submits multiple user messages in a single turn.
// All messages are persisted to the session and sent to the agent together.
// The agent will respond once to the combined context of all messages.
// Returns the full turn result including usage statistics and conversation messages.
func (m *Kit) PromptResultWithMessages(ctx context.Context, messages []string) (*TurnResult, error) {
	if len(messages) == 0 {
		return nil, fmt.Errorf("no messages provided")
	}

	// Build prompt label from all messages
	promptLabel := strings.Join(messages, " | ")
	if len(promptLabel) > 100 {
		promptLabel = promptLabel[:100] + "..."
	}

	// Build LLM messages from all strings
	var preMessages []fantasy.Message
	for _, msg := range messages {
		preMessages = append(preMessages, fantasy.NewUserMessage(msg))
	}

	return m.runTurn(ctx, promptLabel, messages[len(messages)-1], preMessages)
}

// ClearSession resets the session's leaf pointer to the root, starting
// a fresh conversation branch.
func (m *Kit) ClearSession() {
	if m.session != nil {
		_ = m.session.Branch("")
	}
}

// GetModelString returns the current model string identifier (e.g.,
// "anthropic/claude-sonnet-4-5-20250929" or "openai/gpt-4") being used by the agent.
// It is safe to call while SetModel runs on another goroutine.
func (m *Kit) GetModelString() string {
	m.modelMu.RLock()
	defer m.modelMu.RUnlock()
	return m.modelString
}

// GetModelInfo returns detailed information about the current model
// (capabilities, pricing, limits). Returns nil if the model is not in the
// registry — this is expected for new models or custom fine-tunes.
func (m *Kit) GetModelInfo() *ModelInfo {
	provider, modelID, err := ParseModelString(m.GetModelString())
	if err != nil {
		return nil
	}
	return LookupModel(provider, modelID)
}

// IsReasoningModel returns true if the current model supports extended thinking / reasoning.
func (m *Kit) IsReasoningModel() bool {
	info := m.GetModelInfo()
	return info != nil && info.Reasoning
}

// GetThinkingLevel returns the resolved current thinking level, including
// per-model defaults. It returns "off" when no thinking level is configured.
func (m *Kit) GetThinkingLevel() string {
	return m.agent.GetThinkingLevel()
}

// SetThinkingLevel changes the thinking level and recreates the agent with
// the new thinking budget. Returns an error if provider recreation fails.
//
// With message-level caching, both thinking and caching work together.
// Caching reduces costs by 60-90% for repeated context.
//
// Named efforts are preserved exactly. An unsupported effort for a model with
// published graded levels returns an error before provider recreation.
func (m *Kit) SetThinkingLevel(ctx context.Context, level string) error {
	m.promptOptsMu.Lock()
	defer m.promptOptsMu.Unlock()
	provider, modelName, err := ParseModelString(m.modelString)
	if err != nil {
		return err
	}
	if !IsThinkingLevelSupported(provider, modelName, level) {
		return fmt.Errorf("model %s does not support thinking level %q; supported: %v", m.modelString, level, m.SupportedThinkingLevels())
	}
	previous := m.v.GetString("thinking-level")
	m.v.Set("thinking-level", level)
	m.v.Set("internal-thinking-level-inherited", false)
	if err := m.setModelLocked(ctx, m.modelString); err != nil {
		m.v.Set("thinking-level", previous)
		return err
	}
	return nil
}

// SupportedThinkingLevels returns the reasoning levels the currently selected
// model accepts. See [SupportedThinkingLevels] for how the list is derived.
//
// Returns the full vocabulary when no model is selected yet.
func (m *Kit) SupportedThinkingLevels() []string {
	provider, modelName, err := ParseModelString(m.GetModelString())
	if err != nil {
		return ThinkingLevels()
	}
	return SupportedThinkingLevels(provider, modelName)
}

// GetTools returns all tools available to the agent (core + MCP + extensions).
func (m *Kit) GetTools() []Tool {
	return m.agent.GetTools()
}

// MaxTokens returns the effective max output tokens currently configured for
// the agent. This is the value actually sent to the LLM provider on each
// request, after CLI/env/config resolution, per-model overrides, model-aware
// right-sizing, and any Anthropic thinking-budget adjustments.
//
// Returns 0 when the active provider suppresses the max_output_tokens
// parameter (e.g. OpenAI Codex OAuth) or when no model is configured yet.
// A non-zero value is the number that will cause a FinishReasonLength
// truncation if the model tries to generate beyond it.
func (m *Kit) MaxTokens() int {
	if m.agent == nil {
		return 0
	}
	return m.agent.GetMaxTokens()
}

// MaxOutputLimit returns the catalog-reported output ceiling for the current
// model in tokens, or 0 when the model isn't in the registry (custom models,
// new releases, Ollama, etc.). Pair with MaxTokens() to detect when the agent
// is configured well below what the model supports and surface a hint to the
// user.
func (m *Kit) MaxOutputLimit() int {
	info := m.GetModelInfo()
	if info == nil {
		return 0
	}
	return info.Limit.Output
}

// extractFileParts returns all FilePart entries from a message's Content.
// Used to preserve image attachments when replacing user message text.
func extractFileParts(msg fantasy.Message) []fantasy.FilePart {
	var files []fantasy.FilePart
	for _, part := range msg.Content {
		if fp, ok := part.(fantasy.FilePart); ok {
			files = append(files, fp)
		}
	}
	return files
}

// Close cleans up resources including MCP server connections, model resources,
// and the tree session file handle. Should be called when the Kit instance is
// no longer needed. Returns an error if cleanup fails.
//
// Close is equivalent to CloseContext(context.Background()). Use
// [Kit.CloseContext] when shutdown must be bounded by a deadline.
func (m *Kit) Close() error {
	return m.CloseContext(context.Background())
}

// CloseContext starts cleanup once and waits until it completes or ctx ends.
// Cleanup continues in the background after a caller timeout. Later calls wait
// for the same cleanup and return its result. Jobs and active turns are
// cancelled before session and agent resources are released.
func (m *Kit) CloseContext(ctx context.Context) error {
	m.closeOnce.Do(func() {
		m.jobsMu.Lock()
		m.jobsClosed = true
		state := m.jobState
		m.closeDone = make(chan struct{})
		m.jobsMu.Unlock()
		if state != nil {
			state.cancel()
		}
		go func() {
			defer close(m.closeDone)
			if state != nil {
				m.closeErr = errors.Join(m.closeErr, state.manager.Close())
			}
			release, err := m.acquireTurnForClose(context.Background())
			if err != nil {
				m.closeErr = errors.Join(m.closeErr, err)
				return
			}
			defer release()
			if m.extRunner != nil && m.extRunner.HasHandlers(extensions.SessionShutdown) {
				_, err := m.extRunner.Emit(extensions.SessionShutdownEvent{})
				m.closeErr = errors.Join(m.closeErr, err)
			}
			if m.session != nil {
				m.closeErr = errors.Join(m.closeErr, m.session.Close())
			}
			if closer, ok := m.authHandler.(interface{ Close() error }); ok {
				m.closeErr = errors.Join(m.closeErr, closer.Close())
			}
			if m.agent != nil {
				m.closeErr = errors.Join(m.closeErr, m.agent.Close())
			}
		}()
	})
	select {
	case <-m.closeDone:
		return m.closeErr
	case <-ctx.Done():
		return fmt.Errorf("close kit: %w", ctx.Err())
	}
}

// Conversion helpers are defined in adapter.go.

// IsOAuth reports whether the active model uses a subscription OAuth credential.
// It is false for API keys and providers without an active credential.
func (m *Kit) IsOAuth() bool { return m.agent.IsOAuth() }
