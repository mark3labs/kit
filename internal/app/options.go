package app

import (
	"context"

	"github.com/mark3labs/kit/internal/config"
	"github.com/mark3labs/kit/internal/session"
	kit "github.com/mark3labs/kit/pkg/kit"
)

// UsageUpdater is the interface the app layer uses to record token usage after
// each agent step. It is satisfied by *ui.UsageTracker (which lives in
// internal/ui) without creating an import cycle — the concrete type is wired
// in cmd/root.go, which can import both packages.
type UsageUpdater interface {
	// UpdateUsage records actual token counts returned by the provider.
	// The counts come from fantasy's TotalUsage (aggregate across all steps
	// in a multi-step tool-calling run) and are used for session cost tracking.
	UpdateUsage(inputTokens, outputTokens, cacheReadTokens, cacheWriteTokens int)
	// EstimateAndUpdateUsage falls back to text-based token estimation when
	// the provider does not return exact counts.
	EstimateAndUpdateUsage(inputText, outputText string)
	// SetContextTokens records the approximate current context window fill
	// level. This should be the sum of ALL token categories from the last
	// API call: InputTokens + CacheReadTokens + CacheCreationTokens +
	// OutputTokens. With Anthropic prompt caching, InputTokens can be
	// near-zero while CacheReadTokens holds the bulk of the context.
	SetContextTokens(tokens int)
	// SetUsageUnreported records whether the active provider failed to
	// report token usage on the most recent turn (e.g. an OpenAI-compatible
	// proxy that omits `usage` from the final streaming chunk). When true,
	// the UI shows an honest "⚠ usage not reported by provider" notice
	// instead of a misleading bare zero. Called once per turn from
	// updateUsageFromTurnResult.
	SetUsageUnreported(unreported bool)
	// StartTurn marks a turn boundary, clearing the per-turn usage
	// accumulator while preserving session totals. A turn issues one LLM
	// request per tool-loop iteration and UpdateUsage sums them, so this
	// must be called before dispatching a prompt or the previous turn's
	// tokens leak into the next one.
	StartTurn()
}

// Options configures an App instance.
type Options struct {
	// Kit is the SDK instance. executeStep() delegates to kit.PromptResult()
	// and events flow through SDK subscriptions. Required in production;
	// tests may use PromptFunc instead.
	Kit *kit.Kit

	// PromptFunc overrides Kit.PromptResult for testing. When set,
	// executeStep calls this directly, bypassing SDK event subscription
	// and usage tracking. Must not be set in production.
	PromptFunc func(ctx context.Context, prompt string) (*kit.TurnResult, error)

	// RunJobsFunc replaces the bounded headless SDK job drain in tests.
	RunJobsFunc func(context.Context) (*kit.TurnResult, error)

	// RunReadyJobsFunc replaces the nonblocking interactive SDK drain in tests.
	RunReadyJobsFunc func(context.Context) (*kit.TurnResult, error)

	// GoalContinueFunc replaces Kit.ContinueResult in tests: it runs the
	// model on the session's current context without adding a user message.
	// Goal continuations use it. Must not be set in production.
	GoalContinueFunc func(ctx context.Context) (*kit.TurnResult, error)

	// GoalJudgeFunc replaces Kit.ExecuteCompletion in tests: the goal
	// reviewer's one-shot, tool-less completion. Must not be set in
	// production.
	GoalJudgeFunc func(ctx context.Context, req kit.CompleteRequest) (kit.CompleteResponse, error)

	// GoalCompactFunc replaces the compaction the goal reviewer triggers
	// when its request overflows the context, in tests. Must not be set in
	// production.
	GoalCompactFunc func(ctx context.Context) error

	// TreeSession is the tree-structured JSONL session manager. When non-nil,
	// conversation history is persisted as an append-only JSONL tree and tree
	// navigation (/tree, /fork) is enabled.
	TreeSession *session.TreeManager

	// DaemonSessionID is the captured local daemon session ID, if any.
	DaemonSessionID string

	// MCPConfig is the full MCP configuration used for session continuation and
	// slash command resolution.
	MCPConfig *config.Config

	// ModelName is the display name of the model (e.g. "claude-sonnet-4-5").
	ModelName string

	// ServerNames holds the names of loaded MCP servers, used for slash command
	// autocomplete.
	ServerNames []string

	// ToolNames holds the names of available tools, used for slash command
	// autocomplete.
	ToolNames []string

	// StreamingEnabled controls whether the agent uses streaming responses.
	StreamingEnabled bool

	// Quiet suppresses all output except the final response (non-interactive mode).
	Quiet bool

	// Debug enables verbose debug logging.
	Debug bool

	// UsageTracker is an optional callback for recording token usage after each
	// agent step. When non-nil, the app layer calls UpdateUsage (or
	// EstimateAndUpdateUsage as a fallback) using the usage data returned by the
	// agent. Satisfied by *ui.UsageTracker; wired in cmd/root.go.
	UsageTracker UsageUpdater
}
