package extensions

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ErrAgentBusy is returned (wrapped) when an extension API call that requires
// the agent to be idle cannot proceed because the agent is still processing a
// turn or post-turn hooks. Most notably, ctx.NewSession waits for idle
// internally; if its wait deadline elapses it returns an error that wraps
// this sentinel.
//
// Extensions can detect the condition with errors.Is:
//
//	if err := ctx.NewSession(prompt); err != nil {
//	    if errors.Is(err, ext.ErrAgentBusy) {
//	        // agent never settled — fall back to a queued message instead
//	    }
//	}
var ErrAgentBusy = errors.New("agent is busy")

// ---------------------------------------------------------------------------
// Internal types (used by runner, NOT exposed to Yaegi)
// ---------------------------------------------------------------------------

// Event is the interface satisfied by all event types internally.
type Event interface {
	Type() EventType
}

// Result is the interface satisfied by all result types internally.
type Result interface {
	isResult()
}

// HandlerFunc is the internal handler signature used by the runner.
type HandlerFunc func(event Event, ctx Context) Result

// ---------------------------------------------------------------------------
// Context (exposed to Yaegi — concrete struct, no interfaces)
// ---------------------------------------------------------------------------

// Context provides runtime information to handlers about the current session.
type Context struct {
	SessionID   string
	CWD         string
	Model       string
	Interactive bool

	// Print outputs plain text to the user. In interactive mode this
	// routes through BubbleTea's scrollback (tea.Println); in
	// non-interactive mode it writes to stdout. Extensions must use
	// this instead of fmt.Println, which is swallowed by BubbleTea.
	Print func(string)

	// PrintInfo outputs text as a styled system message block (bordered,
	// themed). Use this for informational notices the user should see.
	PrintInfo func(string)

	// PrintError outputs text as a styled error block (red border, bold).
	// Use this for error messages or warnings.
	PrintError func(string)

	// Toast shows a short notice in a corner of the screen for a moment. It
	// adds nothing to the conversation, so it suits a confirmation that the
	// user does not have to read again, such as "Saved" or "Plan mode ON".
	// The notice is one line: line breaks become spaces and long text is cut.
	// The same text again keeps the notice up, it does not add a second one.
	// In non-interactive mode it is written to stderr as an info message.
	//
	// Example:
	//
	//   ctx.Toast("Copied 3 files")
	Toast func(string)

	// PrintBlock outputs text as a custom styled block with caller-chosen
	// border color and optional subtitle. Example:
	//
	//   ctx.PrintBlock(ext.PrintBlockOpts{
	//       Text:        "Deployment complete!",
	//       BorderColor: "#a6e3a1",
	//       Subtitle:    "my-extension",
	//   })
	PrintBlock func(PrintBlockOpts)

	// SendMessage injects a message into the conversation and triggers a
	// new agent turn. If the agent is currently busy the message is queued
	// and processed after the current turn completes.
	//
	// This is safe to call from goroutines. Common pattern:
	//
	//   go func() {
	//       out, _ := exec.Command("kit", "-p", task).Output()
	//       ctx.SendMessage("Subagent result:\n" + string(out))
	//   }()
	SendMessage func(string)

	// CancelAndSend cancels the current agent turn (if running), clears
	// the message queue, and sends a new message that executes as soon as
	// cancellation completes. If the agent is idle, the message executes
	// immediately. This is the "steer" delivery mode.
	//
	// Use this for directive changes that should interrupt the current
	// operation, e.g. switching modes or redirecting the agent.
	//
	// Example:
	//
	//   ctx.CancelAndSend("Stop what you're doing and focus on the tests")
	CancelAndSend func(string)

	// Abort cancels the current agent turn (if running) and clears the
	// message queue. Unlike CancelAndSend, no new message is injected —
	// the agent simply stops. Safe to call when idle (no-op).
	//
	// Example:
	//
	//   ctx.Abort()  // stop whatever the agent is doing
	Abort func()

	// IsIdle returns true when the agent is not processing a turn.
	// Extensions can use this to decide whether to dispatch immediately
	// or queue work for later.
	//
	// Example:
	//
	//   if ctx.IsIdle() {
	//       ctx.SendMessage("start new task")
	//   }
	IsIdle func() bool

	// Compact triggers context compaction, summarising older messages to
	// free context window space. Returns an error if compaction cannot
	// start (e.g. agent is busy or app is closed). The actual compaction
	// runs asynchronously; use OnComplete/OnError callbacks in
	// CompactConfig to observe the result.
	//
	// Example:
	//
	//   err := ctx.Compact(ext.CompactConfig{
	//       OnComplete: func() { ctx.PrintInfo("Compaction done") },
	//       OnError:    func(errMsg string) { ctx.PrintError("Compact failed: " + errMsg) },
	//   })
	Compact func(CompactConfig) error

	// SendMultimodalMessage injects a message with file attachments (images,
	// documents) into the conversation and triggers a new agent turn. Files
	// are described by FilePart structs containing the raw bytes, filename,
	// and MIME type. If the agent is busy the message is queued.
	//
	// Example:
	//
	//   data, _ := os.ReadFile("photo.jpg")
	//   ctx.SendMultimodalMessage("Describe this image", []ext.FilePart{
	//       {Filename: "photo.jpg", Data: data, MediaType: "image/jpeg"},
	//   })
	SendMultimodalMessage func(text string, files []FilePart)

	// NewSession ends the current session and starts a fresh one (matching
	// the /new slash command). When prompt is non-empty it is submitted as
	// the first user turn of the new session, with @file references
	// expanded the same way they are for normal user input. Pass an empty
	// string to start an empty session.
	//
	// If the agent is currently busy when NewSession is called (for example,
	// from an OnAgentEnd hook that fires before the agent fully settles, or
	// while post-turn formatters/linters are still running), the call blocks
	// until the agent transitions to idle. This avoids the v0.79.0
	// phase-handoff race where NewSession from OnAgentEnd would fail with
	// "agent is busy" because TurnEnd fires before the busy flag clears.
	// The wait has a generous internal timeout; if it elapses the returned
	// error wraps ErrAgentBusy (detectable with errors.Is).
	//
	// Returns an error if the agent does not become idle within the wait
	// window, if a registered BeforeSessionSwitch handler cancels the
	// switch, or if the new session file cannot be created. In
	// non-interactive (ACP / headless) mode this is a no-op that returns
	// an error.
	//
	// Because NewSession blocks, never call it synchronously from HandleKey,
	// editor/widget/message/tool render callbacks, or any other TUI-loop
	// callback. Use a goroutine and handle the error, for example:
	//
	//   go func() {
	//       if err := ctx.NewSession(""); err != nil {
	//           ctx.PrintError(err.Error())
	//       }
	//   }()
	//
	// The same restriction applies to handlers the agent loop is waiting on.
	//
	// Typical pattern — start a fresh session at the end of a phase by
	// reading a handoff file:
	//
	//   api.OnAgentEnd(func(e ext.AgentEndEvent, ctx ext.Context) {
	//       msgs := ctx.GetMessages()
	//       if len(msgs) == 0 {
	//           return
	//       }
	//       last := msgs[len(msgs)-1].Content
	//       if strings.Contains(last, "<HANDOFF_READY>") {
	//           go func() {
	//               _ = ctx.NewSession("Read @HANDOFF.md and continue the next phase.")
	//           }()
	//       }
	//   })
	NewSession func(prompt string) error

	// GetSessionUsage returns aggregated token usage and cost statistics
	// for the current session. This includes total input/output tokens,
	// cache read/write tokens, total cost, and request count.
	//
	// Example:
	//
	//   usage := ctx.GetSessionUsage()
	//   fmt.Sprintf("Tokens: ↑%d ↓%d Cost: $%.3f",
	//       usage.TotalInputTokens, usage.TotalOutputTokens, usage.TotalCost)
	GetSessionUsage func() SessionUsage

	// SetWidget places or updates a persistent widget in the TUI. Widgets
	// remain visible across agent turns until explicitly removed. The
	// widget is identified by WidgetConfig.ID; calling SetWidget with the
	// same ID replaces the previous content.
	//
	// Example:
	//
	//   ctx.SetWidget(ext.WidgetConfig{
	//       ID:        "my-status",
	//       Placement: ext.WidgetAbove,
	//       Content:   ext.WidgetContent{Text: "Build: passing"},
	//       Style:     ext.WidgetStyle{BorderColor: "#a6e3a1"},
	//   })
	SetWidget func(WidgetConfig)

	// RemoveWidget removes a previously placed widget by its ID. No-op if
	// the ID does not exist.
	RemoveWidget func(id string)

	// SetHeader places a custom header at the top of the TUI view, above
	// the stream region. Only one header can be active at a time; calling
	// SetHeader replaces any previous header. The header persists across
	// agent turns until explicitly removed.
	//
	// Example:
	//
	//   ctx.SetHeader(ext.HeaderFooterConfig{
	//       Content: ext.WidgetContent{Text: "Project: my-app | Branch: master"},
	//       Style:   ext.WidgetStyle{BorderColor: "#89b4fa"},
	//   })
	SetHeader func(HeaderFooterConfig)

	// RemoveHeader removes the custom header. No-op if no header is set.
	RemoveHeader func()

	// SetFooter places a custom footer at the bottom of the TUI view,
	// below the status bar. Only one footer can be active at a time;
	// calling SetFooter replaces any previous footer. The footer persists
	// across agent turns until explicitly removed.
	//
	// Example:
	//
	//   ctx.SetFooter(ext.HeaderFooterConfig{
	//       Content: ext.WidgetContent{Text: "Ready | 3 tasks remaining"},
	//       Style:   ext.WidgetStyle{BorderColor: "#a6e3a1"},
	//   })
	SetFooter func(HeaderFooterConfig)

	// RemoveFooter removes the custom footer. No-op if no footer is set.
	RemoveFooter func()

	// PromptSelect shows a selection list to the user and blocks until
	// they pick an option or cancel (ESC). Returns a cancelled result in
	// non-interactive mode. Safe to call from event handlers and slash
	// command handlers.
	//
	// Example:
	//
	//   result := ctx.PromptSelect(ext.PromptSelectConfig{
	//       Message: "Choose a deployment target:",
	//       Options: []string{"staging", "production", "local"},
	//   })
	//   if !result.Cancelled {
	//       fmt.Println("Selected:", result.Value)
	//   }
	// Never call synchronously from a TUI-loop callback; see NewSession.
	PromptSelect func(PromptSelectConfig) PromptSelectResult

	// PromptConfirm shows a yes/no confirmation to the user and blocks
	// until they respond or cancel. Returns a cancelled result in
	// non-interactive mode.
	//
	// Example:
	//
	//   result := ctx.PromptConfirm(ext.PromptConfirmConfig{
	//       Message:      "Deploy to production?",
	//       DefaultValue: false,
	//   })
	//   if !result.Cancelled && result.Value {
	//       // proceed with deployment
	//   }
	// Never call synchronously from a TUI-loop callback; see NewSession.
	PromptConfirm func(PromptConfirmConfig) PromptConfirmResult

	// PromptInput shows a text input field to the user and blocks until
	// they submit text or cancel. Returns a cancelled result in
	// non-interactive mode.
	//
	// Example:
	//
	//   result := ctx.PromptInput(ext.PromptInputConfig{
	//       Message:     "Enter the release tag:",
	//       Placeholder: "v1.0.0",
	//   })
	//   if !result.Cancelled {
	//       fmt.Println("Tag:", result.Value)
	//   }
	// Never call synchronously from a TUI-loop callback; see NewSession.
	PromptInput func(PromptInputConfig) PromptInputResult

	// PromptMultiSelect shows a multi-selection list to the user, allowing
	// them to toggle options with spacebar and confirm with enter. In
	// non-interactive mode, returns all options as selected.
	//
	// Example:
	//
	//   result := ctx.PromptMultiSelect(ext.PromptMultiSelectConfig{
	//       Message: "Select extensions to install:",
	//       Options: []string{"git", "todo", "weather"},
	//       DefaultSelected: []int{0, 1, 2},  // All selected by default
	//   })
	//   if !result.Cancelled {
	//       fmt.Println("Selected:", result.Values)
	//   }
	// Never call synchronously from a TUI-loop callback; see NewSession.
	PromptMultiSelect func(PromptMultiSelectConfig) PromptMultiSelectResult

	// ShowOverlay displays a modal overlay dialog that blocks until the
	// user dismisses it or selects an action. The overlay renders as a
	// centered (or anchored) bordered box over the TUI. Returns a
	// cancelled result in non-interactive mode.
	//
	// Example:
	//
	//   result := ctx.ShowOverlay(ext.OverlayConfig{
	//       Title:   "Deployment Summary",
	//       Content: ext.WidgetContent{Text: "All 3 services deployed."},
	//       Style:   ext.OverlayStyle{BorderColor: "#a6e3a1"},
	//       Actions: []string{"Continue", "Rollback", "Details"},
	//   })
	//   if !result.Cancelled {
	//       fmt.Println("Selected:", result.Action)
	//   }
	// Never call synchronously from a TUI-loop callback; see NewSession.
	ShowOverlay func(OverlayConfig) OverlayResult

	// SetEditor installs an editor interceptor that wraps the built-in
	// input editor. The interceptor can intercept keys (remap, consume,
	// submit) and modify the rendered output. Only one interceptor is
	// active at a time; calling SetEditor replaces any previous interceptor.
	//
	// Example — vim-like normal mode:
	//
	//   ctx.SetEditor(ext.EditorConfig{
	//       HandleKey: func(key, text string) ext.EditorKeyAction {
	//           switch key {
	//           case "h":
	//               return ext.EditorKeyAction{Type: ext.EditorKeyRemap, RemappedKey: "left"}
	//           case "i":
	//               ctx.ResetEditor()
	//               return ext.EditorKeyAction{Type: ext.EditorKeyConsumed}
	//           }
	//           return ext.EditorKeyAction{Type: ext.EditorKeyPassthrough}
	//       },
	//       Render: func(width int, content string) string {
	//           return "[NORMAL]\n" + content
	//       },
	//   })
	SetEditor func(EditorConfig)

	// ResetEditor removes the active editor interceptor and restores the
	// default built-in editor behavior. No-op if no interceptor is set.
	ResetEditor func()

	// SetUIVisibility controls which built-in TUI chrome elements are
	// visible. By default all elements are shown (zero value = show all).
	// Call this during OnSessionStart to configure the initial layout.
	//
	// Example — minimal chrome:
	//
	//   ctx.SetUIVisibility(ext.UIVisibility{
	//       HideStartupMessage: true,
	//       HideStatusBar:      true,
	//       HideSeparator:      true,
	//       HideInputHint:      true,
	//   })
	SetUIVisibility func(UIVisibility)

	// GetContextStats returns current context-window usage information
	// (estimated tokens, context limit, usage percentage, message count).
	// Useful for building context meters, auto-compaction triggers, etc.
	//
	// Example:
	//
	//   stats := ctx.GetContextStats()
	//   pct := int(stats.UsagePercent * 100)
	//   fmt.Sprintf("[%s%s] %d%%", strings.Repeat("#", pct/10), strings.Repeat("-", 10-pct/10), pct)
	GetContextStats func() ContextStats

	// GetMessages returns the conversation messages on the current branch,
	// ordered from root to leaf. This is a read-only view; extensions
	// cannot modify messages directly.
	//
	// Example:
	//
	//   msgs := ctx.GetMessages()
	//   for _, m := range msgs {
	//       if m.Role == "assistant" {
	//           lastResponse = m.Content
	//       }
	//   }
	GetMessages func() []SessionMessage

	// GetSessionPath returns the file path of the current session's JSONL
	// file. Returns empty string for in-memory (ephemeral) sessions.
	GetSessionPath func() string

	// AppendEntry persists custom extension data in the session tree.
	// The data survives across session restarts and can be retrieved via
	// GetEntries. Use entryType to namespace your data (e.g. "myext:state").
	//
	// AppendEntry is append-only and lives in the conversation tree, which
	// makes it the right tool for audit logs and event histories. For
	// last-write-wins snapshot state — "what's the current value of X?" —
	// prefer SetState / GetState instead. Those primitives store data in a
	// sidecar file outside the conversation tree, are O(1) to read/write,
	// and do not bloat branch reads or duplicate on fork.
	//
	// Example:
	//
	//   data, _ := json.Marshal(myState)
	//   ctx.AppendEntry("myext:state", string(data))
	AppendEntry func(entryType string, data string) (string, error)

	// GetEntries retrieves all persisted extension data entries matching
	// the given type on the current branch, ordered root to leaf. Pass
	// empty string to retrieve all extension data entries.
	//
	// Example — restore state on session resume:
	//
	//   entries := ctx.GetEntries("myext:state")
	//   if len(entries) > 0 {
	//       last := entries[len(entries)-1]
	//       json.Unmarshal([]byte(last.Data), &myState)
	//   }
	GetEntries func(entryType string) []ExtensionEntry

	// SetState stores a key-value pair in session-scoped, last-write-wins
	// extension state. Unlike AppendEntry the value is kept in a sidecar
	// file outside the conversation tree, so:
	//   - reads are O(1) (no branch walk)
	//   - writes don't bloat the session JSONL
	//   - state is not duplicated on fork (branches share the sidecar)
	//   - state is invisible to the LLM
	//
	// Use SetState for snapshot state ("current value of X"); use
	// AppendEntry for audit logs and event histories. Namespace keys with
	// your extension name to avoid collisions (e.g. "myext:budget-cap").
	//
	// State persists for the lifetime of the session. For ephemeral or
	// in-memory sessions the state lives only in memory.
	//
	// Example:
	//
	//   ctx.SetState("myext:budget-cap", "10.00")
	SetState func(key string, value string)

	// GetState returns the value previously stored via SetState. The bool
	// is false when the key was never written. Returns ("", false) when
	// state is unavailable.
	//
	// Example:
	//
	//   if cap, ok := ctx.GetState("myext:budget-cap"); ok {
	//       fmt.Println("current cap:", cap)
	//   }
	GetState func(key string) (string, bool)

	// DeleteState removes a key from session-scoped extension state.
	// No-op when the key is missing.
	DeleteState func(key string)

	// ListState returns all keys currently stored in session-scoped
	// extension state, in unspecified order.
	ListState func() []string

	// SetEditorText sets the text content of the input editor. This can
	// be used to pre-fill the editor with suggested text (e.g. extracted
	// questions, handoff prompts). The cursor is moved to the end.
	//
	// Example:
	//
	//   ctx.SetEditorText("Please review the changes in src/main.go")
	SetEditorText func(text string)

	// SetStatus places or updates a keyed entry in the TUI status bar.
	// Multiple entries from different extensions coexist; each is identified
	// by a unique key. Lower priority values render further left.
	//
	// Example:
	//
	//   ctx.SetStatus("myext:branch", "master", 50)
	SetStatus func(key string, text string, priority int)

	// RemoveStatus removes a keyed status bar entry. No-op if the key
	// does not exist.
	RemoveStatus func(key string)

	// GetOption returns the value of a named extension option. Options are
	// resolved in priority order:
	//   1. Runtime override (via SetOption)
	//   2. Environment variable: KIT_OPT_<NAME> (uppercase, dashes → underscores)
	//   3. Config file: options.<name> in .kit.yml
	//   4. Default value registered by the extension
	//
	// Returns empty string if the option was not registered.
	//
	// Example:
	//
	//   preset := ctx.GetOption("preset")
	//   if preset == "fast" {
	//       ctx.SetModel("anthropic/claude-haiku-3-5-20241022")
	//   }
	GetOption func(name string) string

	// SetOption sets a runtime override for a named extension option. This
	// takes highest priority over env vars, config, and defaults. Useful for
	// persisting user choices during a session.
	SetOption func(name string, value string)

	// SetModel changes the active LLM model at runtime. The model string
	// should be in "provider/model" format (e.g. "anthropic/claude-sonnet-4-5-20250929").
	// Existing tools, system prompt, and session are preserved. Returns an
	// error if the model string is invalid or the provider cannot be created.
	//
	// Example:
	//
	//   err := ctx.SetModel("openai/gpt-4o")
	//   if err != nil {
	//       ctx.PrintError("Failed to switch model: " + err.Error())
	//   }
	SetModel func(modelString string) error

	// GetAvailableModels returns a list of known models from the registry.
	// This is an advisory list — models not in the registry can still be
	// used by specifying their provider/model string directly.
	//
	// Example:
	//
	//   models := ctx.GetAvailableModels()
	//   for _, m := range models {
	//       fmt.Printf("%s/%s (ctx: %dk)\n", m.Provider, m.ModelID, m.ContextLimit/1000)
	//   }
	GetAvailableModels func() []ModelInfoEntry

	// EmitCustomEvent publishes a named event that other extensions can
	// subscribe to via api.OnCustomEvent(). Data is an arbitrary string
	// (JSON-encode complex payloads). Handlers run synchronously in
	// registration order.
	//
	// Example:
	//
	//   ctx.EmitCustomEvent("plan-mode:toggled", `{"active":true}`)
	EmitCustomEvent func(name string, data string)

	// GetAllTools returns information about all tools available to the agent,
	// including core tools (shell, read, write, etc.), MCP server tools, and
	// extension-registered tools. Each entry includes the tool's enabled status.
	//
	// Example — list read-only tools:
	//
	//   for _, t := range ctx.GetAllTools() {
	//       if t.Source == "core" && t.Enabled {
	//           fmt.Println(t.Name, "-", t.Description)
	//       }
	//   }
	GetAllTools func() []ToolInfo

	// GetSystemPrompt returns the system prompt the agent sends to the
	// model, and the configured source of its base prompt.
	//
	// text is the base prompt composed with AGENTS.md content, skills
	// metadata, the date and the working directory. After a runtime change
	// to the skills or context files, it returns the recomposed prompt. A
	// system prompt returned from OnBeforeAgentStart is not part of it: Kit
	// adds that prompt to the conversation as a separate system message.
	//
	// source is the configured system-prompt value: a file path, or the
	// text itself when the prompt is set inline. It is empty when the
	// built-in default prompt or a per-model prompt is in use.
	//
	// Example:
	//
	//   text, source := ctx.GetSystemPrompt()
	//   if source == "" {
	//       source = "default or per-model prompt"
	//   }
	//   ctx.PrintBlock(ext.PrintBlockOpts{Text: text, Subtitle: source})
	GetSystemPrompt func() (text, source string)

	// SetActiveTools restricts the agent to only the named tools. Tools not
	// in the list are blocked from execution (the LLM receives an error if
	// it tries to call them). Pass nil or an empty slice to re-enable all
	// tools. Tool names are case-sensitive.
	//
	// Example — plan mode (read-only):
	//
	//   ctx.SetActiveTools([]string{"Read", "Glob", "Grep", "LS"})
	SetActiveTools func(names []string)

	// Exit triggers a graceful application shutdown. In interactive mode
	// this sends a quit signal to the TUI; in non-interactive mode it
	// cancels the current operation. Safe to call from any goroutine.
	//
	// Example:
	//
	//   api.RegisterCommand(ext.CommandDef{
	//       Name:        "quit",
	//       Description: "Exit the application",
	//       Execute: func(args string, ctx ext.Context) (string, error) {
	//           ctx.Exit()
	//           return "", nil
	//       },
	//   })
	Exit func()

	// Complete makes a standalone LLM completion call, bypassing the agent
	// tool loop. Use this for summarisation, question extraction, or any
	// sub-task that needs an LLM response without tool access.
	//
	// If Model is empty the current session model is reused (no extra
	// provider creation overhead). Specify a different model string to
	// use a cheaper/faster model for the sub-task.
	//
	// Example — summarise with a fast model:
	//
	//   resp, err := ctx.Complete(ext.CompleteRequest{
	//       Model:  "anthropic/claude-haiku-3-5-20241022",
	//       System: "You are a concise summarisation assistant.",
	//       Prompt: "Summarise this conversation:\n" + text,
	//   })
	//   if err != nil {
	//       ctx.PrintError("completion failed: " + err.Error())
	//       return
	//   }
	//   ctx.PrintInfo(resp.Text)
	//
	// Example — streaming completion:
	//
	//   resp, err := ctx.Complete(ext.CompleteRequest{
	//       Prompt: "Explain quantum computing",
	//       OnChunk: func(chunk string) {
	//           fmt.Print(chunk) // stream to stdout
	//       },
	//   })
	Complete func(CompleteRequest) (CompleteResponse, error)

	// Decide sends typed questions to a decision model and returns
	// probabilities instead of text. Use it to classify, route, score or
	// gate actions. If req.Model is empty the configured decision-model is
	// used; if that is empty too, Decide returns an error that wraps
	// ErrNoDecisionModel. Chat models cannot answer decision requests.
	//
	// Example — gate a shell command:
	//
	//   res, err := ctx.Decide(ext.DecisionRequest{
	//       State:     ext.DecisionState{Text: command},
	//       Questions: []ext.DecisionQuestion{
	//           ext.BooleanQuestion("destructive", "Does this command delete or overwrite data?"),
	//       },
	//   })
	//   if err != nil {
	//       ctx.PrintError("decide: " + err.Error())
	//       return
	//   }
	//   a, err := res.Boolean("destructive")
	//   if err == nil && a.Probability > 0.8 { /* block */ }
	Decide func(DecisionRequest) (DecisionResult, error)

	// GetDecisionModel returns the configured default decision model
	// ("decision-model" in .kit.yml, --decision-model or
	// KIT_DECISION_MODEL). Empty when none is set. The value is live: read
	// it when you need it, do not keep a copy.
	//
	// Example — complain early:
	//
	//   api.OnSessionStart(func(_ ext.SessionStartEvent, ctx ext.Context) {
	//       if ctx.GetDecisionModel() == "" {
	//           ctx.PrintError("my-ext: set decision-model in your kit config")
	//       }
	//   })
	GetDecisionModel func() string

	// GetDecisionModels lists the decision models of the model database,
	// sorted by provider and model ID.
	GetDecisionModels func() []DecisionModelInfo

	// SuspendTUI temporarily releases the terminal from the TUI, runs the
	// provided callback (which may spawn interactive processes like vim or
	// htop), and then restores the TUI. In non-interactive mode the
	// callback runs directly with no terminal changes.
	//
	// The callback has full access to stdin/stdout/stderr while the TUI is
	// suspended. Return from the callback to restore the TUI.
	//
	// Example — launch $EDITOR:
	//
	//   err := ctx.SuspendTUI(func() {
	//       editor := os.Getenv("EDITOR")
	//       if editor == "" { editor = "vim" }
	//       cmd := exec.Command(editor, "file.go")
	//       cmd.Stdin = os.Stdin
	//       cmd.Stdout = os.Stdout
	//       cmd.Stderr = os.Stderr
	//       cmd.Run()
	//   })
	SuspendTUI func(callback func()) error

	// RenderMessage outputs text using a named message renderer registered
	// by an extension via api.RegisterMessageRenderer(). If no renderer
	// with the given name exists, the content is printed as plain text.
	//
	// This allows extensions to define reusable visual styles (borders,
	// colors, formatting) for specific message categories and invoke them
	// by name at runtime.
	//
	// Example:
	//
	//   ctx.RenderMessage("build-status", "All 42 tests passed.")
	RenderMessage func(rendererName string, content string)

	// RegisterTheme adds a named theme to the runtime theme registry.
	// If a theme with the same name already exists it is replaced.
	// The theme becomes available via /theme and ctx.SetTheme().
	//
	// Example:
	//
	//   ctx.RegisterTheme("neon", ext.ThemeColorConfig{
	//       Primary:   ext.ThemeColor{Dark: "#FF00FF"},
	//       Secondary: ext.ThemeColor{Dark: "#00FFFF"},
	//       Success:   ext.ThemeColor{Dark: "#00FF00"},
	//       Warning:   ext.ThemeColor{Dark: "#FFFF00"},
	//       Error:     ext.ThemeColor{Dark: "#FF0000"},
	//       Info:      ext.ThemeColor{Dark: "#00FFFF"},
	//       Text:      ext.ThemeColor{Dark: "#FFFFFF"},
	//       Background: ext.ThemeColor{Dark: "#000000"},
	//   })
	RegisterTheme func(name string, config ThemeColorConfig)

	// SetTheme switches the active color theme by name. The name must
	// match a built-in theme, a user/project theme file, or a theme
	// registered via RegisterTheme. Returns an error if not found.
	//
	// Example:
	//
	//   err := ctx.SetTheme("neon")
	SetTheme func(name string) error

	// ListThemes returns the names of all available themes.
	ListThemes func() []string

	// GetTheme returns the colors of the currently active theme, already
	// resolved for the terminal's light/dark appearance and formatted as
	// "#rrggbb" hex strings.
	//
	// Use it to draw widget content that follows the user's theme instead of
	// hardcoding a palette. Pair it with ThemeColors.ANSI to emit escape
	// sequences:
	//
	//	theme := ctx.GetTheme()
	//	line := theme.ANSI(theme.Accent, "selected")
	//
	// Call it inside the render path rather than caching the result, so a
	// theme switch is picked up on the next frame.
	GetTheme func() ThemeColors

	// ReloadExtensions hot-reloads all extensions from disk. Existing
	// extensions receive a SessionShutdown event, then new code is loaded
	// and receives a SessionStart event. Event handlers, commands,
	// renderers, and shortcuts update immediately; extension-defined tools
	// are NOT updated (they are baked into the agent at creation time).
	//
	// After calling ReloadExtensions the calling extension's code has been
	// replaced; the caller should return promptly.
	//
	// Example:
	//
	//   api.RegisterCommand(ext.CommandDef{
	//       Name: "reload",
	//       Description: "Hot-reload all extensions",
	//       Execute: func(args string, ctx ext.Context) (string, error) {
	//           if err := ctx.ReloadExtensions(); err != nil {
	//               return "", err
	//           }
	//           return "Extensions reloaded", nil
	//       },
	//   })
	ReloadExtensions func() error

	// SpawnSubagent spawns an in-process child Kit instance to perform a
	// task autonomously. The subagent gets its own session, event bus, and
	// agent loop but shares the parent's provider configuration (API keys,
	// model settings). It inherits the parent's active tools minus the
	// subagent tool (no recursion) and does not load extensions. The
	// child's session is persisted by default so it can be inspected or
	// replayed; set config.NoSession for ephemeral runs.
	//
	// When config.Blocking is true, blocks until completion and returns the
	// result directly (handle is nil). When false (default), the subagent
	// runs in a background goroutine and SpawnSubagent returns immediately
	// with a non-nil handle (result is nil); OnComplete and OnEvent fire
	// asynchronously.
	//
	// Example — blocking call:
	//
	//   _, result, err := ctx.SpawnSubagent(ext.SubagentConfig{
	//       Prompt:   "Research authentication patterns in this codebase",
	//       Blocking: true,
	//       Timeout:  2 * time.Minute,
	//   })
	//   if err != nil {
	//       ctx.PrintError("spawn failed: " + err.Error())
	//       return
	//   }
	//   ctx.PrintInfo("Subagent result:\n" + result.Response)
	//
	// Example — background spawn with callbacks:
	//
	//   handle, _, _ := ctx.SpawnSubagent(ext.SubagentConfig{
	//       Prompt: "Write unit tests for UserService",
	//       OnOutput: func(chunk string) {
	//           // Live assistant text streaming
	//       },
	//       OnComplete: func(result ext.SubagentResult) {
	//           ctx.SendMessage("Subagent finished:\n" + result.Response)
	//       },
	//   })
	//   // handle.Kill() to cancel, handle.Wait() to block, handle.Done() to select
	SpawnSubagent func(SubagentConfig) (*SubagentHandle, *SubagentResult, error)

	// -------------------------------------------------------------------------
	// Tree Navigation API (Phase 1 Bridge)
	// -------------------------------------------------------------------------

	// GetTreeNode returns a node by ID with full metadata and children.
	// Returns nil if entry not found.
	GetTreeNode func(entryID string) *TreeNode

	// GetCurrentBranch returns the path from root to current leaf.
	// Each node contains full metadata (unlike GetMessages which flattens).
	GetCurrentBranch func() []TreeNode

	// GetChildren returns direct child IDs of an entry.
	GetChildren func(entryID string) []string

	// NavigateTo branches/forks the session to the specified entry ID.
	// Equivalent to SDK's Branch() but for extensions.
	NavigateTo func(entryID string) TreeNavigationResult

	// SummarizeBranch uses LLM to summarize a branch range.
	// Returns summary text or error string (empty if success).
	SummarizeBranch func(fromID, toID string) string

	// CollapseBranch replaces a branch range with a summary entry.
	// This is the "fresh context" primitive for context window management.
	CollapseBranch func(fromID, toID, summary string) TreeNavigationResult

	// -------------------------------------------------------------------------
	// Skill Loading API (Phase 2 Bridge)
	// -------------------------------------------------------------------------

	// LoadSkill loads a single skill file from path.
	// Parses YAML frontmatter, returns skill with content ready for injection.
	LoadSkill func(path string) (*Skill, string)

	// LoadSkillsFromDir discovers and loads all skills from a directory.
	LoadSkillsFromDir func(dir string) SkillLoadResult

	// DiscoverSkills finds skills in standard locations.
	// Checks ~/.agents/skills/, ~/.config/kit/skills/, <project>/.agents/skills/,
	// and <project>/.kit/skills/.
	DiscoverSkills func() SkillLoadResult

	// InjectSkillAsContext sends a skill's content as a system message.
	// Looks up skill by name from discovered skills.
	InjectSkillAsContext func(skillName string) string

	// InjectRawSkillAsContext loads and immediately injects a skill file.
	InjectRawSkillAsContext func(path string) string

	// GetAvailableSkills returns all currently loaded/discovered skills.
	GetAvailableSkills func() []Skill

	// -------------------------------------------------------------------------
	// Template Parsing API (Phase 3 Bridge)
	// -------------------------------------------------------------------------

	// ParseTemplate extracts {{variables}} from template content.
	ParseTemplate func(name, content string) PromptTemplate

	// RenderTemplate substitutes variables into template content.
	RenderTemplate func(tpl PromptTemplate, vars map[string]string) string

	// ParseArguments parses command-line style arguments.
	ParseArguments func(input string, pattern ArgumentPattern) ParseResult

	// SimpleParseArguments parses $1, $2, $@ style arguments.
	// Returns slice where [0]=full input, [1]=$1, [2]=$2, ... [n]=$@
	SimpleParseArguments func(input string, count int) []string

	// EvaluateModelConditional checks if condition matches current model.
	// Condition supports wildcards: * matches any, ? matches single char.
	EvaluateModelConditional func(condition string) bool

	// RenderWithModelConditionals processes <if-model> blocks in content.
	RenderWithModelConditionals func(content string) string

	// -------------------------------------------------------------------------
	// Model Resolution API (Phase 4 Bridge)
	// -------------------------------------------------------------------------

	// ResolveModelChain attempts each model in order until one is available.
	ResolveModelChain func(preferences []string) ModelResolutionResult

	// GetModelCapabilities returns capabilities for a specific model,
	// including its context/output limits and token pricing. Pass an empty
	// string for the model currently in use. The second return value is an
	// error message, empty on success.
	GetModelCapabilities func(model string) (ModelCapabilities, string)

	// CheckModelAvailable verifies if a model string is valid.
	CheckModelAvailable func(model string) bool

	// GetCurrentProvider returns just the provider part of current model.
	GetCurrentProvider func() string

	// GetCurrentModelID returns just the model ID part of current model.
	GetCurrentModelID func() string

	// GetTerminalSize returns the current terminal width and height in columns
	// and rows. Both are 0 outside the interactive TUI (headless, ACP, script
	// mode), so guard before dividing or subtracting.
	//
	// Content passed to SetFooter, SetHeader and SetWidget is rendered at full
	// terminal width with no truncation: a wider line wraps and silently
	// consumes an extra row of scrollback. Measure with this before handing
	// text to those calls.
	//
	// This is a function, not a field, so that it reports the live size. A
	// long-lived goroutine that captured a Context still observes resizes,
	// whereas a struct field would freeze at the value copied when the
	// handler was invoked.
	GetTerminalSize func() (int, int)

	// GetThinkingLevel returns the active extended-thinking effort level:
	// a model-specific named effort, preserved exactly. "off" omits the effort;
	// "none" is a literal provider effort.
	//
	// Pair with GetModelCapabilities("").Reasoning to tell "reasoning is
	// switched off" apart from "this model cannot reason at all".
	GetThinkingLevel func() string
}

// ---------------------------------------------------------------------------
// Session types (exposed to Yaegi — concrete structs for session access)
// ---------------------------------------------------------------------------

// SessionMessage represents a conversation message exposed to extensions.
// This is a simplified, read-only view of the internal message structures.
type SessionMessage struct {
	// ID is the unique entry identifier in the session tree.
	ID string
	// ParentID links this entry to its parent in the tree.
	ParentID string
	// Role is the message role: "user", "assistant", "tool", or "system".
	Role string
	// Content is the text content of the message (tool calls and results
	// are serialized as text summaries).
	Content string
	// Model is the model that generated this message (empty for user messages).
	Model string
	// Provider is the provider used (empty for user messages).
	Provider string
	// Timestamp is the RFC3339-formatted creation time.
	Timestamp string
}

// ---------------------------------------------------------------------------
// Tree navigation types (exposed to Yaegi — concrete structs)
// ---------------------------------------------------------------------------

// TreeNode represents a node in the session tree for navigation.
// Extensions use this to traverse conversation history and implement
// features like "fresh context" loops and branch summarization.
type TreeNode struct {
	// ID is the unique entry identifier.
	ID string
	// ParentID links this entry to its parent (empty if root).
	ParentID string
	// Type is the entry type: "message", "branch_summary", "model_change", "extension_data", "tool_execution".
	Type string
	// Role is the message role for message entries: "user", "assistant", "system", "tool".
	Role string
	// Content is the text content or summary.
	Content string
	// Model is the model that generated this (for assistant messages).
	Model string
	// Provider is the provider used.
	Provider string
	// Timestamp is the RFC3339-formatted creation time.
	Timestamp string
	// Children is the list of child entry IDs for tree traversal.
	Children []string
}

// TreeNavigationResult reports success or failure of tree operations.
type TreeNavigationResult struct {
	// Success is true if the operation completed.
	Success bool
	// Error describes what went wrong (empty if success).
	Error string
}

// ---------------------------------------------------------------------------
// Skill types (exposed to Yaegi — concrete structs)
// ---------------------------------------------------------------------------

// Skill represents a loaded skill file with parsed YAML frontmatter.
type Skill struct {
	// MCPServer identifies the source of a remote skill. Its Path is empty.
	MCPServer string
	// MCPURI identifies the remote instructions.
	MCPURI string
	// Name is the human-readable identifier.
	Name string
	// Description summarizes what this skill provides.
	Description string
	// Content is the markdown body (frontmatter stripped).
	Content string
	// Path is the absolute filesystem path.
	Path string
	// License is an optional SPDX license identifier (agentskills.io field).
	License string
	// Compatibility is an optional note describing targeted environments
	// (agentskills.io field).
	Compatibility string
	// Metadata is an optional bag of arbitrary string key/value pairs
	// (agentskills.io field).
	Metadata map[string]string
	// AllowedTools optionally restricts which tools the skill may use
	// (experimental agentskills.io field).
	AllowedTools string
	// DisableModelInvocation hides the skill from the model-facing catalog
	// while keeping it available via explicit activation (agentskills.io field).
	DisableModelInvocation bool
	// Tags are optional labels for categorization. Kit extension.
	Tags []string
	// When controls automatic inclusion: "always", "on-demand", or file-glob.
	// Kit extension.
	When string
}

// SkillLoadResult reports skills loaded from a directory.
type SkillLoadResult struct {
	// Skills is the list of loaded skills.
	Skills []Skill
	// Error describes loading failures (empty if success).
	Error string
}

// ---------------------------------------------------------------------------
// Template parsing types (exposed to Yaegi — concrete structs)
// ---------------------------------------------------------------------------

// PromptTemplate represents a parsed template with variable placeholders.
type PromptTemplate struct {
	// Name is the template identifier.
	Name string
	// Content is the original template content.
	Content string
	// Variables are the extracted {{variable}} names.
	Variables []string
}

// ArgumentPattern defines how to parse command arguments.
type ArgumentPattern struct {
	// Positional names for $1, $2, etc.
	Positional []string
	// Rest is the variable name for $@ (all remaining).
	Rest string
	// Flags maps flag names to variable names (e.g., "--loop" -> "loop").
	Flags map[string]string
}

// ParseResult reports argument parsing outcome.
type ParseResult struct {
	// Vars maps variable names to values for positional args.
	Vars map[string]string
	// Flags maps flag names to values.
	Flags map[string]string
	// Rest is remaining unparsed text.
	Rest string
	// Error describes parsing failures (empty if success).
	Error string
}

// ModelConditional represents an <if-model> block for evaluation.
type ModelConditional struct {
	// Condition is the model pattern (e.g., "claude-*", "anthropic/*").
	Condition string
	// Content is rendered if condition matches.
	Content string
	// Else is rendered if condition doesn't match.
	Else string
}

// ---------------------------------------------------------------------------
// Model resolution types (exposed to Yaegi — concrete structs)
// ---------------------------------------------------------------------------

// ModelCapabilities describes what a model supports.
type ModelCapabilities struct {
	// Provider is the provider ID (e.g., "anthropic").
	Provider string
	// ModelID is the model identifier (e.g., "claude-sonnet-4-20250929").
	ModelID string
	// ContextLimit is the maximum context window in tokens.
	ContextLimit int
	// OutputLimit is the maximum output tokens.
	OutputLimit int
	// Reasoning indicates if the model supports reasoning/thinking.
	Reasoning bool
	// Streaming indicates if the model supports streaming.
	Streaming bool
	// Pricing holds the model's per-million-token costs. Pricing.Known is
	// false when the registry has no cost data for the model.
	Pricing ModelPricing
}

// ModelPricing describes a model's token costs, expressed in US dollars per
// one million tokens (the unit used by the models.dev registry). Extensions
// use it to compute costs or savings that Kit does not report directly —
// for example the value of prompt-cache reads:
//
//	caps, _ := ctx.GetModelCapabilities("")
//	usage := ctx.GetSessionUsage()
//	if caps.Pricing.Known && caps.Pricing.HasCacheRead {
//	    saved := float64(usage.TotalCacheReadTokens) *
//	        (caps.Pricing.Input - caps.Pricing.CacheRead) / 1_000_000
//	}
//
// Costs for a raw token count are therefore tokens * rate / 1_000_000.
type ModelPricing struct {
	// Input is the cost per million input (prompt) tokens.
	Input float64
	// Output is the cost per million output (completion) tokens.
	Output float64
	// CacheRead is the cost per million tokens read from the prompt cache.
	// Only meaningful when HasCacheRead is true.
	CacheRead float64
	// CacheWrite is the cost per million tokens written to the prompt cache.
	// Only meaningful when HasCacheWrite is true.
	CacheWrite float64
	// HasCacheRead is true when the model publishes a cache-read rate.
	// When false, the provider either does not support prompt caching or the
	// registry has no rate for it — do not assume CacheRead is 0.
	HasCacheRead bool
	// HasCacheWrite is true when the model publishes a cache-write rate.
	HasCacheWrite bool
	// Known is true when the registry supplied pricing for this model. When
	// false every other field is zero and costs cannot be computed; this is
	// normal for local models and custom OpenAI-compatible endpoints.
	Known bool
}

// ModelResolutionResult reports model chain resolution outcome.
type ModelResolutionResult struct {
	// Model is the selected model in "provider/model" format.
	Model string
	// Capabilities describes the selected model.
	Capabilities ModelCapabilities
	// Attempted lists models tried before success.
	Attempted []string
	// Error describes resolution failures (empty if success).
	Error string
}

// ExtensionEntry represents persisted extension data stored in the session.
// Extensions use AppendEntry to save custom state and GetEntries to retrieve
// it on session resume.
type ExtensionEntry struct {
	// ID is the unique entry identifier.
	ID string
	// EntryType is the extension-defined type string (e.g. "plan-mode:state").
	EntryType string
	// Data is the extension-defined payload (JSON or plain text).
	Data string
	// Timestamp is the RFC3339-formatted creation time.
	Timestamp string
}

// ---------------------------------------------------------------------------
// Context filtering types (exposed to Yaegi — concrete structs)
// ---------------------------------------------------------------------------

// ContextMessage represents a single message in the LLM context window.
// Used by OnContextPrepare to let extensions inspect and modify the messages
// that will be sent to the LLM.
type ContextMessage struct {
	// Index is the position of this message in the original context array
	// (0-based). When returning messages from a ContextPrepareResult,
	// messages with Index >= 0 reuse the original LLM message at that
	// position (preserving tool calls, reasoning, and other complex parts).
	// Set Index to -1 for newly injected messages (created from Role + Content).
	Index int

	// Role is the message role: "user", "assistant", "system", or "tool".
	Role string

	// Content is the text content of the message. For assistant messages
	// with tool calls, this includes a text summary of the calls.
	Content string
}

// ---------------------------------------------------------------------------
// LLM completion types (exposed to Yaegi — concrete structs)
// ---------------------------------------------------------------------------

// CompleteRequest configures a standalone LLM completion call. Extensions use
// this with ctx.Complete() to make direct LLM calls without the agent tool loop.
type CompleteRequest struct {
	// Model is the model to use in "provider/model" format (e.g.
	// "anthropic/claude-haiku-3-5-20241022"). Empty string uses the current
	// session model, avoiding extra provider creation overhead.
	Model string

	// Prompt is the user input text sent to the model.
	Prompt string

	// System is an optional system prompt. Empty uses no system prompt.
	System string

	// Messages is optional conversation history. If provided, Prompt is
	// appended as the final user message.
	Messages []SessionMessage

	// MaxTokens limits the response length (0 = provider default).
	MaxTokens int

	// OnChunk is called for each streaming text delta. When set, the
	// completion is performed in streaming mode. When nil, the call blocks
	// until the full response is available.
	OnChunk func(chunk string)
}

// CompleteResponse contains the LLM response and usage metadata from a
// standalone completion call.
type CompleteResponse struct {
	// Text is the complete response text.
	Text string

	// InputTokens is the number of tokens in the request.
	InputTokens int

	// OutputTokens is the number of tokens in the response.
	OutputTokens int

	// Model is the actual model used (useful when CompleteRequest.Model was empty).
	Model string
}

// ---------------------------------------------------------------------------
// Status bar types (exposed to Yaegi — concrete structs)
// ---------------------------------------------------------------------------

// StatusBarEntry represents a keyed entry in the TUI status bar. Extensions
// can set multiple independent entries that render alongside the built-in
// model name and token usage display.
type StatusBarEntry struct {
	// Key uniquely identifies this entry (e.g. "myext:git-branch").
	Key string
	// Text is the rendered content shown in the status bar.
	Text string
	// Priority controls ordering. Lower values render further left.
	// Built-in entries (model, usage) have implicit priority 100-110.
	Priority int
}

// CompactConfig configures a programmatic context compaction request.
type CompactConfig struct {
	// CustomInstructions is optional text appended to the summary prompt
	// (e.g. "Focus on the API design decisions"). Empty uses the default.
	CustomInstructions string
	// OnComplete is called when compaction finishes successfully.
	// May be nil if the caller doesn't need notification.
	OnComplete func()
	// OnError is called when compaction fails. The argument is the error message.
	// May be nil if the caller doesn't need notification.
	OnError func(errMsg string)
}

// FilePart describes a file attachment for multimodal messages. Extensions
// use this with SendMultimodalMessage to attach images or documents.
type FilePart struct {
	// Filename is the name of the file (e.g. "photo.jpg").
	Filename string
	// Data is the raw file content.
	Data []byte
	// MediaType is the MIME type (e.g. "image/jpeg", "application/pdf").
	MediaType string
}

// SessionUsage contains aggregated token usage and cost statistics for
// the current session. Extensions use this with GetSessionUsage() to
// report usage information.
type SessionUsage struct {
	// TotalInputTokens is the sum of input tokens across all requests.
	TotalInputTokens int
	// TotalOutputTokens is the sum of output tokens across all requests.
	TotalOutputTokens int
	// TotalCacheReadTokens is the sum of cache read tokens.
	TotalCacheReadTokens int
	// TotalCacheWriteTokens is the sum of cache write tokens.
	TotalCacheWriteTokens int
	// TotalCost is the total cost in USD across all requests.
	// Always 0 when IsOAuth is true, and also 0 when the active model has no
	// pricing in the registry — check IsOAuth to tell the two apart.
	TotalCost float64
	// RequestCount is the number of LLM requests made in this session.
	RequestCount int
	// IsOAuth is true when the active provider credential is an OAuth token
	// (e.g. a Claude subscription) rather than a per-token billed API key.
	// Under OAuth the user is not charged per request, so TotalCost is
	// deliberately reported as 0. Extensions that render cost should check
	// this flag to distinguish "free under subscription" from "$0.00 spent".
	IsOAuth bool
}

// PrintBlockOpts configures a custom styled block for PrintBlock.
type PrintBlockOpts struct {
	// Text is the main content to display.
	Text string
	// BorderColor is a hex color string (e.g. "#a6e3a1") for the left border.
	// Defaults to the theme's system color if empty.
	BorderColor string
	// Subtitle is optional text shown below the content in muted style
	// (e.g. extension name, timestamp). Empty means no subtitle line.
	Subtitle string
	// Markdown, when true, renders Text as styled markdown, as
	// WidgetContent.Markdown does for widgets. Interactive TUI only;
	// elsewhere Text is printed as it is.
	Markdown bool
}

// ---------------------------------------------------------------------------
// API — the object passed to each extension's Init function.
//
// Instead of a generic On(EventType, HandlerFunc) that uses interfaces,
// we expose event-specific methods with concrete function signatures.
// This avoids Yaegi's genInterfaceWrapper crash entirely — no interfaces
// cross the Yaegi boundary.
// ---------------------------------------------------------------------------

// API is passed to each extension's Init function. Extensions use it to
// register typed event handlers, custom tools, and slash commands.
type API struct {
	// Event-specific registration functions (wired by the loader).
	onToolCall                func(func(ToolCallEvent, Context) *ToolCallResult)
	onToolCallInputStart      func(func(ToolCallInputStartEvent, Context))
	onToolCallInputDelta      func(func(ToolCallInputDeltaEvent, Context))
	onToolCallInputEnd        func(func(ToolCallInputEndEvent, Context))
	onToolExecStart           func(func(ToolExecutionStartEvent, Context))
	onToolExecEnd             func(func(ToolExecutionEndEvent, Context))
	onToolOutput              func(func(ToolOutputEvent, Context))
	onToolResult              func(func(ToolResultEvent, Context) *ToolResultResult)
	onInput                   func(func(InputEvent, Context) *InputResult)
	onBeforeAgentStart        func(func(BeforeAgentStartEvent, Context) *BeforeAgentStartResult)
	onAgentStart              func(func(AgentStartEvent, Context))
	onAgentEnd                func(func(AgentEndEvent, Context))
	onMessageStart            func(func(MessageStartEvent, Context))
	onMessageUpdate           func(func(MessageUpdateEvent, Context))
	onMessageEnd              func(func(MessageEndEvent, Context))
	onSessionStart            func(func(SessionStartEvent, Context))
	onSessionShutdown         func(func(SessionShutdownEvent, Context))
	registerToolFn            func(ToolDef)
	registerCmdFn             func(CommandDef)
	registerToolRendererFn    func(ToolRenderConfig)
	onModelChange             func(func(ModelChangeEvent, Context))
	onThinkingLevelChange     func(func(ThinkingLevelChangeEvent, Context))
	onTerminalResize          func(func(TerminalResizeEvent, Context))
	onTurnStateChange         func(func(TurnStateChangeEvent, Context))
	onMCPToolsReady           func(func(MCPToolsReadyEvent, Context))
	onContextPrepare          func(func(ContextPrepareEvent, Context) *ContextPrepareResult)
	onBeforeFork              func(func(BeforeForkEvent, Context) *BeforeForkResult)
	onBeforeSessionSwitch     func(func(BeforeSessionSwitchEvent, Context) *BeforeSessionSwitchResult)
	onBeforeCompact           func(func(BeforeCompactEvent, Context) *BeforeCompactResult)
	onCustomEvent             func(name string, handler func(string))
	registerOption            func(OptionDef)
	registerShortcutFn        func(ShortcutDef, func(Context))
	registerMessageRendererFn func(MessageRendererConfig)
	onSubagentStart           func(func(SubagentStartEvent, Context))
	onSubagentChunk           func(func(SubagentChunkEvent, Context))
	onSubagentEnd             func(func(SubagentEndEvent, Context))
	onStepStart               func(func(StepStartEvent, Context))
	onStepFinish              func(func(StepFinishEvent, Context))
	onReasoningStart          func(func(ReasoningStartEvent, Context))
	onWarnings                func(func(WarningsEvent, Context))
	onSource                  func(func(SourceEvent, Context))
	onError                   func(func(ErrorEvent, Context))
	onRetry                   func(func(RetryEvent, Context))
	onStepResume              func(func(StepResumeEvent, Context))
	onPrepareStep             func(func(PrepareStepEvent, Context) *PrepareStepResult)
	onLLMUsage                func(func(LLMUsageEvent, Context))
}

// OnToolCall registers a handler that fires before a tool executes.
// Return a non-nil ToolCallResult with Block=true to prevent execution.
//
// The event's ToolName is the tool's registered name. The command-execution
// tool is registered as "shell"; before its shell became configurable it was
// registered as "bash", so a handler that should run on either version of
// KIT matches both:
//
//	if tc.ToolName != "shell" && tc.ToolName != "bash" { return nil }
//
// The bundled extension examples match both names for that reason.
func (a *API) OnToolCall(handler func(ToolCallEvent, Context) *ToolCallResult) {
	a.onToolCall(handler)
}

// OnToolCallInputStart registers a handler that fires when the LLM begins
// generating tool call arguments. The tool name is known but the full
// argument JSON is still being streamed. Useful for showing a "running"
// indicator immediately without waiting for the full arguments.
func (a *API) OnToolCallInputStart(handler func(ToolCallInputStartEvent, Context)) {
	a.onToolCallInputStart(handler)
}

// OnToolCallInputDelta registers a handler that fires for each streamed
// fragment of tool call arguments as they arrive from the LLM.
func (a *API) OnToolCallInputDelta(handler func(ToolCallInputDeltaEvent, Context)) {
	a.onToolCallInputDelta(handler)
}

// OnToolCallInputEnd registers a handler that fires when tool argument
// streaming is complete, before the tool call is parsed and execution begins.
func (a *API) OnToolCallInputEnd(handler func(ToolCallInputEndEvent, Context)) {
	a.onToolCallInputEnd(handler)
}

// OnToolExecutionStart registers a handler for tool execution start.
func (a *API) OnToolExecutionStart(handler func(ToolExecutionStartEvent, Context)) {
	a.onToolExecStart(handler)
}

// OnToolExecutionEnd registers a handler for tool execution end.
func (a *API) OnToolExecutionEnd(handler func(ToolExecutionEndEvent, Context)) {
	a.onToolExecEnd(handler)
}

// OnToolOutput registers a handler for streaming tool output chunks.
// This fires for each output line as it arrives from tools like the shell tool,
// allowing extensions to observe or process output in real-time.
func (a *API) OnToolOutput(handler func(ToolOutputEvent, Context)) {
	a.onToolOutput(handler)
}

// OnToolResult registers a handler that fires after tool execution.
// Return a non-nil ToolResultResult to modify the output.
func (a *API) OnToolResult(handler func(ToolResultEvent, Context) *ToolResultResult) {
	a.onToolResult(handler)
}

// OnSubagentStart registers a handler that fires when a subagent tool
// call begins executing. Use the ToolCallID to correlate with subsequent
// OnSubagentChunk and OnSubagentEnd events for the same subagent.
func (a *API) OnSubagentStart(handler func(SubagentStartEvent, Context)) {
	a.onSubagentStart(handler)
}

// OnSubagentChunk registers a handler for real-time events from a running
// subagent. ChunkType identifies the kind of event ("text", "tool_call",
// "tool_result", "tool_execution_start", "tool_execution_end", etc.).
// Correlate with OnSubagentStart via the ToolCallID field.
func (a *API) OnSubagentChunk(handler func(SubagentChunkEvent, Context)) {
	a.onSubagentChunk(handler)
}

// OnSubagentEnd registers a handler that fires when a subagent call
// completes. ErrorMsg is non-empty when the subagent failed.
func (a *API) OnSubagentEnd(handler func(SubagentEndEvent, Context)) {
	a.onSubagentEnd(handler)
}

// OnInput registers a handler that fires when user input is received.
// Return a non-nil InputResult to transform or handle the input.
func (a *API) OnInput(handler func(InputEvent, Context) *InputResult) {
	a.onInput(handler)
}

// OnBeforeAgentStart registers a handler that fires before the agent loop.
func (a *API) OnBeforeAgentStart(handler func(BeforeAgentStartEvent, Context) *BeforeAgentStartResult) {
	a.onBeforeAgentStart(handler)
}

// OnAgentStart registers a handler for when the agent loop begins.
func (a *API) OnAgentStart(handler func(AgentStartEvent, Context)) {
	a.onAgentStart(handler)
}

// OnAgentEnd registers a handler for when the agent finishes responding.
func (a *API) OnAgentEnd(handler func(AgentEndEvent, Context)) {
	a.onAgentEnd(handler)
}

// OnMessageStart registers a handler for when an assistant message begins.
func (a *API) OnMessageStart(handler func(MessageStartEvent, Context)) {
	a.onMessageStart(handler)
}

// OnMessageUpdate registers a handler for streaming text chunks.
func (a *API) OnMessageUpdate(handler func(MessageUpdateEvent, Context)) {
	a.onMessageUpdate(handler)
}

// OnMessageEnd registers a handler for when the assistant message is complete.
func (a *API) OnMessageEnd(handler func(MessageEndEvent, Context)) {
	a.onMessageEnd(handler)
}

// OnSessionStart registers a handler for when a session is loaded or created.
func (a *API) OnSessionStart(handler func(SessionStartEvent, Context)) {
	a.onSessionStart(handler)
}

// OnSessionShutdown registers a handler for when the application is closing.
func (a *API) OnSessionShutdown(handler func(SessionShutdownEvent, Context)) {
	a.onSessionShutdown(handler)
}

// OnModelChange registers a handler that fires after the active model is
// changed via ctx.SetModel(). The handler receives the new and previous model
// strings plus the source of the change.
func (a *API) OnModelChange(handler func(ModelChangeEvent, Context)) {
	a.onModelChange(handler)
}

// OnThinkingLevelChange registers a handler that fires after the extended
// thinking effort level changes, whether from the /thinking command, the
// shift+tab shortcut, or an automatic downgrade on model switch.
//
// Example — keep a footer in sync with the effort level:
//
//	api.OnThinkingLevelChange(func(e ext.ThinkingLevelChangeEvent, ctx ext.Context) {
//	    ctx.SetFooter(ext.HeaderFooterConfig{
//	        Content: ext.WidgetContent{Text: "effort: " + e.NewLevel},
//	    })
//	})
func (a *API) OnThinkingLevelChange(handler func(ThinkingLevelChangeEvent, Context)) {
	a.onThinkingLevelChange(handler)
}

// OnTerminalResize registers a handler that fires when the terminal is
// resized, and once at startup with the initial dimensions.
//
// Footer, header, and widget content is rendered at full width without
// truncation, so an over-long line wraps and eats a row of scrollback. Use
// this to re-render chrome at the new width.
//
// Example:
//
//	api.OnTerminalResize(func(e ext.TerminalResizeEvent, ctx ext.Context) {
//	    ctx.SetFooter(ext.HeaderFooterConfig{
//	        Content: ext.WidgetContent{Text: fit(line, e.Width)},
//	    })
//	})
func (a *API) OnTerminalResize(handler func(TerminalResizeEvent, Context)) {
	a.onTerminalResize(handler)
}

// OnTurnStateChange registers a handler that fires when the UI enters or
// leaves its working state.
//
// This covers every busy/idle transition, including shell commands that never
// reach the agent loop and turns that end in cancellation or error — cases
// AgentStart/AgentEnd do not report. Use it to drive a spinner or turn timer.
//
// Example — time every turn:
//
//	api.OnTurnStateChange(func(e ext.TurnStateChangeEvent, ctx ext.Context) {
//	    if e.State == "working" {
//	        started = time.Now()
//	    } else {
//	        elapsed = time.Since(started)
//	    }
//	})
func (a *API) OnTurnStateChange(handler func(TurnStateChangeEvent, Context)) {
	a.onTurnStateChange(handler)
}

// OnMCPToolsReady registers a handler that fires once, when the background
// loading of the configured MCP servers has finished. The event lists the
// servers that loaded, with their tools. It does not fire when no MCP
// servers are configured. Interactive TUI only.
//
// Kit announces each server with a message of its own as the server loads.
// To show one summary instead, set UIVisibility.HideMCPStartupMessages in
// OnSessionStart and print the summary from this handler.
//
// Example - one line for all servers:
//
//	api.OnMCPToolsReady(func(e ext.MCPToolsReadyEvent, ctx ext.Context) {
//	    var names []string
//	    for _, s := range e.Servers {
//	        names = append(names, fmt.Sprintf("%s (%d)", s.Name, len(s.Tools)))
//	    }
//	    ctx.PrintInfo("MCP: " + strings.Join(names, ", "))
//	})
func (a *API) OnMCPToolsReady(handler func(MCPToolsReadyEvent, Context)) {
	a.onMCPToolsReady(handler)
}

// OnContextPrepare registers a handler that fires after the context window is
// built from the session tree (including compaction) and before the messages
// are sent to the LLM. The handler can inspect the context and return a
// modified message set to filter, reorder, or inject messages.
//
// Return nil to leave the context unchanged. Return a non-nil result with
// a Messages slice to replace the context window entirely. Messages with a
// non-negative Index reuse the original message at that position (preserving
// tool calls, reasoning parts, etc.); messages with Index < 0 are created
// fresh from Role + Content.
//
// Example — inject a RAG context message:
//
//	api.OnContextPrepare(func(e ext.ContextPrepareEvent, ctx ext.Context) *ext.ContextPrepareResult {
//	    ragContext := fetchRelevantDocs(e.Messages[len(e.Messages)-1].Content)
//	    injected := ext.ContextMessage{Index: -1, Role: "system", Content: ragContext}
//	    msgs := append([]ext.ContextMessage{injected}, e.Messages...)
//	    return &ext.ContextPrepareResult{Messages: msgs}
//	})
func (a *API) OnContextPrepare(handler func(ContextPrepareEvent, Context) *ContextPrepareResult) {
	a.onContextPrepare(handler)
}

// RegisterTool adds a custom tool that the LLM can invoke.
func (a *API) RegisterTool(tool ToolDef) {
	a.registerToolFn(tool)
}

// RegisterCommand adds a slash command available in interactive mode.
func (a *API) RegisterCommand(cmd CommandDef) {
	a.registerCmdFn(cmd)
}

// RegisterOption declares a named configuration option. The option can be set
// via environment variables (KIT_OPT_<NAME>) or config file (options.<name>).
// Multiple extensions can register options with the same name; the last default
// wins.
func (a *API) RegisterOption(opt OptionDef) {
	a.registerOption(opt)
}

// RegisterShortcut registers a global keyboard shortcut that fires across
// all app states except modal prompts/overlays. Use modifier combinations
// like "ctrl+p", "alt+t", or "f1" — avoid bare characters that conflict
// with text input. If multiple extensions register the same key, the last
// registration wins. The handler runs in a goroutine so it can call blocking
// APIs like PromptSelect without stalling the TUI event loop.
//
// Keys are normalized at registration, so "Ctrl+Shift+S", "control+shift+s"
// and "shift+ctrl+s" all resolve to the same binding. Both spellings of a
// shifted key work: "shift+a" and "A" match the same press.
//
// Two classes of binding are handled specially:
//
//   - "ctrl+c" is reserved. Kit consumes it for cancel/quit before extensions
//     are consulted, so the registration is rejected with a logged warning
//     rather than silently never firing.
//   - Keys bound by Kit itself ("esc", "ctrl+x", "pgup", "enter", ...) are
//     accepted but log a warning, because the shortcut dispatcher runs first
//     and will shadow the built-in behaviour.
//
// An armed Ctrl+X leader chord takes precedence over shortcuts, so binding a
// chord suffix does not break the built-in chords.
func (a *API) RegisterShortcut(def ShortcutDef, handler func(Context)) {
	if a.registerShortcutFn != nil {
		a.registerShortcutFn(def, handler)
	}
}

// OnCustomEvent registers a handler for a custom inter-extension event.
// The handler receives the data string published by EmitCustomEvent.
// Multiple handlers can subscribe to the same event name; they execute
// in registration order.
func (a *API) OnCustomEvent(name string, handler func(string)) {
	a.onCustomEvent(name, handler)
}

// OnBeforeFork registers a handler that fires before the session tree is
// branched to a different entry point. Return a non-nil BeforeForkResult
// with Cancel=true to prevent the fork.
func (a *API) OnBeforeFork(handler func(BeforeForkEvent, Context) *BeforeForkResult) {
	a.onBeforeFork(handler)
}

// OnBeforeSessionSwitch registers a handler that fires before the session
// is switched to a new branch (e.g. /new command). Return a non-nil
// BeforeSessionSwitchResult with Cancel=true to prevent the switch.
func (a *API) OnBeforeSessionSwitch(handler func(BeforeSessionSwitchEvent, Context) *BeforeSessionSwitchResult) {
	a.onBeforeSessionSwitch(handler)
}

// OnBeforeCompact registers a handler that fires before context compaction
// runs. Return a non-nil BeforeCompactResult with Cancel=true to prevent
// compaction from proceeding.
func (a *API) OnBeforeCompact(handler func(BeforeCompactEvent, Context) *BeforeCompactResult) {
	a.onBeforeCompact(handler)
}

// OnStepStart registers a handler that fires when a new LLM call begins
// within a multi-step agent turn.
func (a *API) OnStepStart(handler func(StepStartEvent, Context)) {
	a.onStepStart(handler)
}

// OnStepFinish registers a handler that fires when a step completes,
// providing step number, finish reason, and decomposed token usage.
func (a *API) OnStepFinish(handler func(StepFinishEvent, Context)) {
	a.onStepFinish(handler)
}

// OnReasoningStart registers a handler that fires when the LLM begins
// reasoning/thinking.
func (a *API) OnReasoningStart(handler func(ReasoningStartEvent, Context)) {
	a.onReasoningStart(handler)
}

// OnWarnings registers a handler that fires when the LLM provider returns
// warnings about the request.
func (a *API) OnWarnings(handler func(WarningsEvent, Context)) {
	a.onWarnings(handler)
}

// OnSource registers a handler that fires when the LLM references a source
// (e.g. from web search tools).
func (a *API) OnSource(handler func(SourceEvent, Context)) {
	a.onSource(handler)
}

// OnError registers a handler that fires when an agent-level error occurs
// during streaming.
func (a *API) OnError(handler func(ErrorEvent, Context)) {
	a.onError(handler)
}

// OnRetry registers a handler that fires when the LLM provider request is
// retried after a transient error.
func (a *API) OnRetry(handler func(RetryEvent, Context)) {
	a.onRetry(handler)
}

// OnStepResume registers a handler that fires when a failed streaming step
// is restarted from the last completed step after a transient error.
func (a *API) OnStepResume(handler func(StepResumeEvent, Context)) {
	a.onStepResume(handler)
}

// OnPrepareStep registers a handler that fires between steps within a
// multi-step agent turn, after steering messages are injected and before
// messages are sent to the LLM. Return a non-nil PrepareStepResult with
// Messages to replace the context window for this step.
func (a *API) OnPrepareStep(handler func(PrepareStepEvent, Context) *PrepareStepResult) {
	a.onPrepareStep(handler)
}

// OnLLMUsage registers a handler that fires after each LLM provider call
// with the token and cost deltas for that single call. Use this for
// per-call usage attribution, real-time budget enforcement, and cost
// dashboards that need to react between calls within a single agent turn.
//
// Handlers receive an LLMUsageEvent describing the call's input/output
// tokens, cache tokens, computed cost, model, and provider. A single agent
// turn typically fires multiple LLMUsageEvents (one per tool-loop
// iteration).
func (a *API) OnLLMUsage(handler func(LLMUsageEvent, Context)) {
	a.onLLMUsage(handler)
}

// RegisterToolRenderer registers a custom renderer for a specific tool's
// display in the TUI. The renderer controls the header (parameter summary)
// and/or body (result display) of the tool's output block. If multiple
// extensions register renderers for the same tool name, the last one wins.
// A ToolName can also be a pattern for a group of tools; see
// ToolRenderConfig.
func (a *API) RegisterToolRenderer(config ToolRenderConfig) {
	a.registerToolRendererFn(config)
}

// RegisterMessageRenderer registers a named message renderer that extensions
// can invoke via ctx.RenderMessage(name, content). Use this to define
// reusable visual styles for branded output, progress reports, or custom
// notification formats. If multiple extensions register the same name, the
// last one wins.
func (a *API) RegisterMessageRenderer(config MessageRendererConfig) {
	if a.registerMessageRendererFn != nil {
		a.registerMessageRendererFn(config)
	}
}

// ---------------------------------------------------------------------------
// Widget types (exposed to Yaegi — concrete structs, no interfaces)
// ---------------------------------------------------------------------------

// WidgetPlacement determines where a widget appears in the TUI layout
// relative to the input area.
type WidgetPlacement string

const (
	// WidgetAbove places the widget above the input area, between the
	// separator and queued messages.
	WidgetAbove WidgetPlacement = "above"

	// WidgetBelow places the widget below the input area, between the
	// input and the status bar.
	WidgetBelow WidgetPlacement = "below"
)

// WidgetContent describes what to render in a widget slot.
//
// Content is resolved in priority order: Render (if non-nil), then Text.
// Render gives the extension the terminal width and takes whatever string it
// returns verbatim, so it can emit arbitrary ANSI, box drawing, sparklines,
// or per-frame animation. Text is the simple declarative form.
type WidgetContent struct {
	// Text is the content to display. Ignored when Render is non-nil.
	Text string

	// Markdown, when true, renders Text as styled markdown instead of
	// plain text. Ignored when Render is non-nil — a Render function is
	// expected to do its own styling.
	Markdown bool

	// Render, if non-nil, produces the widget body on every frame. It
	// receives the width in columns available for content (the gutter and
	// padding are already subtracted) and returns the string to display,
	// which Kit uses verbatim. Returning an empty string hides the widget.
	//
	// Because it runs on every frame it must be cheap and must not block:
	// no network calls, no locks held across the call. Compute in an event
	// handler or goroutine, store the result, and format it here.
	//
	// IMPORTANT (Yaegi): assign an anonymous closure, or declare the target
	// function ABOVE this code. A bare reference to a function declared
	// later in the file silently renders nothing. See the extension docs.
	// Follow the TUI callback rules documented on EditorConfig.HandleKey.
	// Do not print or mutate UI state unconditionally on every render.
	Render func(width int) string

	// FillHeight reserves the rows otherwise used by the transcript. It applies
	// only to WidgetAbove and WidgetBelow, not headers, footers or overlays.
	// Multiple fill widgets share the rows evenly, in placement order (above,
	// then below) and priority order. Earlier widgets receive remainder rows.
	FillHeight bool

	// RenderSized takes priority over Render when FillHeight is active. It
	// receives the content width and allocated height in rows. Kit pads or
	// truncates the output to exactly that height. At zero height it is not
	// called. Like Render, it must not block; use an anonymous closure or
	// declare helper functions before their use in an interpreted extension.
	RenderSized func(width, height int) string

	// RefreshHz requests continuous repainting for an animated widget.
	//
	// Kit's animation clock is demand-driven: it runs while the startup logo
	// or the activity spinner needs it and stops otherwise, so an idle
	// session costs nothing. A widget that only reads state repaints
	// whenever something else already caused a render, which when idle means
	// roughly twice a second (the input cursor blink). That is fine for a
	// counter and visibly choppy for a spinner or a sweeping gradient.
	//
	// Set RefreshHz to the rate the widget wants (1..30) and Kit keeps the
	// shared clock alive and calls Render at approximately that rate. Zero
	// (the default) means static: no clock is held open.
	//
	// This is a real cost. A non-zero value means the app never idles, so
	// ask for the lowest rate that looks right — 4-8Hz for a status pulse,
	// 10-15Hz for a spinner, 30 only for smooth motion.
	RefreshHz int
}

// WidgetStyle configures the visual appearance of a widget.
type WidgetStyle struct {
	// BorderColor is a hex color (e.g. "#a6e3a1") for the left border.
	// Empty uses the theme's default accent color.
	BorderColor string

	// NoBorder disables the left border entirely.
	NoBorder bool
}

// WidgetConfig fully describes a widget for placement in the TUI.
// Extensions identify widgets by ID; calling SetWidget with the same ID
// replaces the previous widget. IDs should be descriptive to avoid
// collisions across extensions (e.g. "myext:token-counter").
type WidgetConfig struct {
	// ID uniquely identifies this widget. Must be non-empty.
	ID string

	// Placement determines where the widget appears (above or below input).
	Placement WidgetPlacement

	// Content describes what to render.
	Content WidgetContent

	// Style configures the appearance.
	Style WidgetStyle

	// Priority controls ordering within a placement slot. Lower values
	// render first. Widgets with equal priority are ordered by insertion
	// time.
	Priority int
}

// ---------------------------------------------------------------------------
// Interactive prompt types (exposed to Yaegi — concrete structs)
// ---------------------------------------------------------------------------

// PromptKind says what an interactive prompt waits for.
//
// When a prompt opens while the agent works, the session cannot continue
// until the user answers. Kit then reports the session to the terminal as
// blocked, with this kind (Program Status Protocol, OSC 7501). A terminal
// that knows the protocol can show a different mark for a session that needs
// an approval and for one that has a question. The kind does not change how
// the prompt looks or works.
type PromptKind string

const (
	// PromptKindQuestion is for a prompt that asks the user for an answer.
	// It is the default.
	PromptKindQuestion PromptKind = "question"
	// PromptKindPermission is for a prompt that asks the user to approve an
	// operation, for example a tool call.
	PromptKindPermission PromptKind = "permission"
	// PromptKindAuth is for a prompt that asks the user for a login, a
	// token or a password.
	PromptKindAuth PromptKind = "auth"
)

// PromptSelectConfig configures a selection prompt that presents the user
// with a list of options to choose from.
type PromptSelectConfig struct {
	// Message is the question or instruction displayed to the user.
	Message string
	// Options is the list of choices the user can select from.
	Options []string
	// Kind says what the prompt waits for. Kit sends it to the terminal
	// as the program status when the prompt opens during a turn, so the
	// user can see why the session stopped (see PromptKind). An empty
	// value is the same as PromptKindQuestion.
	Kind PromptKind
}

// PromptSelectResult is the response from a selection prompt.
type PromptSelectResult struct {
	// Value is the text of the selected option.
	Value string
	// Index is the zero-based index of the selected option.
	Index int
	// Cancelled is true if the user dismissed the prompt (ESC) or
	// the prompt was unavailable (non-interactive mode).
	Cancelled bool
}

// PromptConfirmConfig configures a yes/no confirmation prompt.
type PromptConfirmConfig struct {
	// Message is the question displayed to the user.
	Message string
	// DefaultValue is the pre-selected answer (true = Yes).
	DefaultValue bool
	// Kind says what the prompt waits for. Kit sends it to the terminal
	// as the program status when the prompt opens during a turn, so the
	// user can see why the session stopped (see PromptKind). An empty
	// value is the same as PromptKindQuestion.
	Kind PromptKind
}

// PromptConfirmResult is the response from a confirmation prompt.
type PromptConfirmResult struct {
	// Value is true for "Yes", false for "No".
	Value bool
	// Cancelled is true if the user dismissed the prompt.
	Cancelled bool
}

// PromptInputConfig configures a free-form text input prompt.
type PromptInputConfig struct {
	// Message is the question displayed to the user.
	Message string
	// Placeholder is ghost text shown when the input is empty.
	Placeholder string
	// Default is the pre-filled value in the input field.
	Default string
	// Kind says what the prompt waits for. Kit sends it to the terminal
	// as the program status when the prompt opens during a turn, so the
	// user can see why the session stopped (see PromptKind). An empty
	// value is the same as PromptKindQuestion.
	Kind PromptKind
}

// PromptInputResult is the response from a text input prompt.
type PromptInputResult struct {
	// Value is the text the user entered.
	Value string
	// Cancelled is true if the user dismissed the prompt.
	Cancelled bool
}

// PromptMultiSelectConfig configures a multi-selection prompt that allows
// the user to toggle multiple options and confirm their selection.
type PromptMultiSelectConfig struct {
	// Message is the question or instruction displayed to the user.
	Message string
	// Options is the list of choices the user can select from.
	Options []string
	// DefaultSelected contains indices of options that should be
	// pre-selected when the prompt appears. If nil, all options are selected.
	DefaultSelected []int
	// Kind says what the prompt waits for. Kit sends it to the terminal
	// as the program status when the prompt opens during a turn, so the
	// user can see why the session stopped (see PromptKind). An empty
	// value is the same as PromptKindQuestion.
	Kind PromptKind
}

// PromptMultiSelectResult is the response from a multi-selection prompt.
type PromptMultiSelectResult struct {
	// Values contains the text of selected options.
	Values []string
	// Indices contains the zero-based indices of selected options.
	Indices []int
	// Cancelled is true if the user dismissed the prompt (ESC) or
	// the prompt was unavailable (non-interactive mode).
	Cancelled bool
}

// ---------------------------------------------------------------------------
// Header/Footer types (exposed to Yaegi — concrete structs)
// ---------------------------------------------------------------------------

// HeaderFooterConfig describes a custom header or footer region that replaces
// or augments the default TUI chrome. Extensions use ctx.SetHeader/SetFooter
// to place one; only one header and one footer can be active at a time (the
// latest call wins). Reuses WidgetContent and WidgetStyle for consistency.
type HeaderFooterConfig struct {
	// Content describes what to render.
	Content WidgetContent

	// Style configures the appearance.
	Style WidgetStyle
}

// ---------------------------------------------------------------------------
// UI visibility (exposed to Yaegi — concrete struct)
// ---------------------------------------------------------------------------

// UIVisibility controls which built-in TUI chrome elements are visible.
// The zero value shows everything (backward compatible). Extensions call
// ctx.SetUIVisibility to customise the layout — for example, a "minimal"
// theme can hide the startup banner, status bar, and input hint and replace
// them with a single custom footer.
type UIVisibility struct {
	HideStartupMessage bool // Hide the "Model loaded..." startup block
	HideStatusBar      bool // Hide the "provider · model  Tokens: ..." line
	HideSeparator      bool // Hide the "────────" divider between stream and input
	// HideInputHint is retained for compatibility and has no effect. The
	// submit hint is no longer a separate line below the composer; it lives
	// in the placeholder and disappears as soon as the user types.
	HideInputHint bool
	// HideMCPStartupMessages hides the message Kit prints when an MCP server
	// has loaded. It does not hide failure messages. Pair it with
	// OnMCPToolsReady to show one summary of all servers instead.
	HideMCPStartupMessages bool
	// HideLogo hides the Kit wordmark at the top of the startup block, and
	// its animation. The model line and the list of loaded items stay.
	// HideStartupMessage hides the block, wordmark included.
	HideLogo bool
}

// ---------------------------------------------------------------------------
// Context stats (exposed to Yaegi — concrete struct)
// ---------------------------------------------------------------------------

// ContextStats contains current context-window usage information.
// Extensions can poll this via ctx.GetContextStats() to build usage
// meters, auto-compaction triggers, etc.
type ContextStats struct {
	EstimatedTokens int     // Estimated token count of the current conversation
	ContextLimit    int     // Model's context window size (tokens), 0 if unknown
	UsagePercent    float64 // Fraction of context used (0.0–1.0), 0 if limit unknown
	MessageCount    int     // Number of messages in the conversation
}

// ---------------------------------------------------------------------------
// Overlay types (exposed to Yaegi — concrete structs)
// ---------------------------------------------------------------------------

// OverlayAnchor determines the vertical position of an overlay dialog
// within the TUI view.
type OverlayAnchor string

const (
	// OverlayCenter positions the dialog in the vertical center.
	OverlayCenter OverlayAnchor = "center"

	// OverlayTopCenter positions the dialog near the top of the view.
	OverlayTopCenter OverlayAnchor = "top-center"

	// OverlayBottomCenter positions the dialog near the bottom of the view.
	OverlayBottomCenter OverlayAnchor = "bottom-center"
)

// OverlayStyle configures the visual appearance of an overlay dialog.
type OverlayStyle struct {
	// BorderColor is a hex color (e.g. "#89b4fa") for the dialog border.
	// Empty uses a default blue accent.
	BorderColor string

	// Background is a hex color (e.g. "#1e1e2e") for the dialog background.
	// Empty means no explicit background (inherits terminal default).
	Background string
}

// OverlayConfig fully describes a modal overlay dialog. Extensions call
// ctx.ShowOverlay(config) to display the dialog and block until the user
// dismisses it or selects an action. The dialog renders as a bordered box
// positioned within the TUI, with optional scrollable content and action
// buttons.
//
// Example:
//
//	result := ctx.ShowOverlay(ext.OverlayConfig{
//	    Title:   "Build Results",
//	    Content: ext.WidgetContent{Text: "All 42 tests passed."},
//	    Style:   ext.OverlayStyle{BorderColor: "#a6e3a1"},
//	    Width:   60,
//	    Actions: []string{"Continue", "Show Details"},
//	})
type OverlayConfig struct {
	// Title is displayed at the top of the dialog. Empty means no title.
	Title string

	// Content describes what to render inside the dialog body. The Text
	// field is required; set Markdown=true to render as styled markdown.
	Content WidgetContent

	// Style configures the appearance.
	Style OverlayStyle

	// Width is the dialog width in columns. 0 = 60% of terminal width.
	// Clamped to [30, termWidth-4].
	Width int

	// MaxHeight limits the dialog height in lines. 0 = 80% of terminal
	// height. Content exceeding this height becomes scrollable.
	MaxHeight int

	// Anchor determines vertical positioning. Default is "center".
	Anchor OverlayAnchor

	// Actions, if non-empty, shows selectable action buttons at the
	// bottom of the dialog. The user navigates with left/right arrows
	// and selects with Enter. The selected action's text and index are
	// returned in OverlayResult.
	//
	// If empty, the dialog is a simple info panel dismissed with ESC
	// or Enter (result.Cancelled=false, result.Action="", result.Index=-1).
	Actions []string
}

// OverlayResult is the response from a ShowOverlay call.
type OverlayResult struct {
	// Action is the text of the selected action, or "" if no actions
	// were configured or the dialog was dismissed without selection.
	Action string

	// Index is the zero-based index of the selected action, or -1 if
	// no action was selected.
	Index int

	// Cancelled is true if the user dismissed the dialog with ESC.
	Cancelled bool
}

// ---------------------------------------------------------------------------
// Model info types (exposed to Yaegi — concrete structs)
// ---------------------------------------------------------------------------

// ModelInfoEntry represents a known model from the registry. Used by
// GetAvailableModels to let extensions discover which models are available.
type ModelInfoEntry struct {
	// Provider is the provider ID (e.g. "anthropic", "openai").
	Provider string
	// ModelID is the model identifier (e.g. "claude-sonnet-4-5-20250929").
	ModelID string
	// Name is the human-readable model name.
	Name string
	// ContextLimit is the maximum context window in tokens (0 if unknown).
	ContextLimit int
	// OutputLimit is the maximum output tokens (0 if unknown).
	OutputLimit int
	// Reasoning is true if the model supports extended thinking.
	Reasoning bool
	// Pricing holds the model's per-million-token costs. Pricing.Known is
	// false when the registry has no cost data for the model.
	Pricing ModelPricing
}

// ---------------------------------------------------------------------------
// Tool info types (exposed to Yaegi — concrete structs)
// ---------------------------------------------------------------------------

// ToolInfo provides read-only information about a tool available to the agent.
// Used by GetAllTools to let extensions inspect and filter the tool set.
type ToolInfo struct {
	// Name is the tool's unique identifier.
	Name string
	// Description is the tool's human-readable description.
	Description string
	// Source indicates where the tool came from: "core", "mcp", or "extension".
	Source string
	// Enabled is true if the tool is currently active.
	Enabled bool
}

// ---------------------------------------------------------------------------
// ToolDef / CommandDef
// ---------------------------------------------------------------------------

// ToolContext provides runtime context to a tool's ExecuteWithContext handler.
// It allows tools to check for cancellation and report progress while running.
type ToolContext struct {
	// IsCancelled returns true when the tool's execution has been cancelled
	// (e.g. the user interrupted the agent or the request timed out).
	// Long-running tools should poll this periodically and return early.
	IsCancelled func() bool
	// OnProgress sends a progress message that is displayed in the TUI
	// while the tool is executing. Useful for long-running operations
	// that want to show incremental status.
	OnProgress func(text string)
}

// ToolDef describes a custom tool registered by an extension.
type ToolDef struct {
	Name        string
	Description string
	Parameters  string // JSON Schema string
	// Execute is the simple handler — receives JSON input, returns text result.
	// Use this for tools that don't need cancellation or progress reporting.
	Execute func(input string) (string, error)
	// ExecuteWithContext is the rich handler — receives JSON input plus a
	// ToolContext that provides cancellation checking and progress reporting.
	// If both Execute and ExecuteWithContext are set, ExecuteWithContext wins.
	ExecuteWithContext func(input string, tc ToolContext) (string, error)
}

// CommandDef describes a slash command registered by an extension.
type CommandDef struct {
	Name        string
	Description string
	Execute     func(args string, ctx Context) (string, error)
	// Complete provides argument tab-completion for this command.
	// Called with the partial argument text typed so far; returns
	// candidate completions. Nil means no argument completion.
	Complete func(prefix string, ctx Context) []string
}

// ---------------------------------------------------------------------------
// Keyboard shortcuts (exposed to Yaegi — concrete structs)
// ---------------------------------------------------------------------------

// ShortcutDef describes a global keyboard shortcut registered by an extension.
// Shortcuts fire across all app states except modal prompts/overlays.
// Use modifier combinations (e.g., "ctrl+p", "alt+t", "f1") — avoid bare
// characters like "a" or "x" which conflict with text input.
type ShortcutDef struct {
	// Key is the key binding (e.g., "ctrl+p", "alt+t", "f1", "ctrl+shift+s").
	// Normalized at registration: modifier order and casing do not matter.
	Key string
	// Description explains what the shortcut does (shown in /shortcuts).
	Description string
}

// ---------------------------------------------------------------------------
// Custom message rendering (exposed to Yaegi — concrete structs)
// ---------------------------------------------------------------------------

// MessageRendererConfig provides a named rendering function that extensions
// can invoke via ctx.RenderMessage(name, content). Unlike tool renderers
// (which hook into the automatic tool result display), message renderers are
// invoked explicitly by extension code for branded status updates, progress
// reports, or any custom visual output.
//
// Example:
//
//	api.RegisterMessageRenderer(ext.MessageRendererConfig{
//	    Name: "build-status",
//	    Render: func(content string, width int) string {
//	        border := strings.Repeat("─", width-4)
//	        return "╭" + border + "╮\n│ " + content + "\n╰" + border + "╯"
//	    },
//	})
type MessageRendererConfig struct {
	// Name uniquely identifies this renderer. Used by ctx.RenderMessage
	// to look it up at call time. Should be namespaced to avoid collisions
	// (e.g. "myext:build-status").
	Name string

	// Render produces the styled output string from raw content. Receives
	// the content and the terminal width in columns.
	//
	// The returned string is NOT emitted verbatim: in interactive mode Kit
	// re-wraps it to the content width and nests it inside a system message
	// block (gutter glyph plus indent), so box drawing that assumes full
	// terminal width will be wrapped a second time. Size output to roughly
	// width-4 and prefer inline styling over full-width frames. For output
	// Kit uses as-is, use a widget with a Render callback instead.
	// Return promptly; follow the TUI callback rules on EditorConfig.HandleKey.
	Render func(content string, width int) string
}

// ---------------------------------------------------------------------------
// Extension options (exposed to Yaegi — concrete structs)
// ---------------------------------------------------------------------------

// OptionDef describes a configuration option that an extension can register.
// Options are resolved from env vars, config file, or default value.
type OptionDef struct {
	// Name is the option identifier. Used as:
	//   - Env var: KIT_OPT_<NAME> (uppercased, dashes → underscores)
	//   - Config key: options.<name> in .kit.yml
	Name string
	// Description explains what the option controls.
	Description string
	// Default is the fallback value if not set via env or config.
	Default string
}

// ---------------------------------------------------------------------------
// Custom tool rendering (exposed to Yaegi — concrete structs)
// ---------------------------------------------------------------------------

// ToolRenderConfig provides custom rendering functions for a tool's display
// in the TUI. Extensions register tool renderers via API.RegisterToolRenderer()
// during Init. Both render functions are optional — if nil or if they return
// an empty string, the builtin renderer (or default) is used as a fallback.
//
// Example:
//
//	api.RegisterToolRenderer(ext.ToolRenderConfig{
//	    ToolName: "my-tool",
//	    RenderHeader: func(toolArgs string, width int) string {
//	        // Parse args and return a compact summary for the header
//	        return "my-tool: doing something"
//	    },
//	    RenderBody: func(toolResult string, isError bool, width int) string {
//	        // Return custom formatted result body
//	        if isError {
//	            return "ERROR: " + toolResult
//	        }
//	        return "Result: " + toolResult
//	    },
//	})
type ToolRenderConfig struct {
	// ToolName is the name of the tool this renderer applies to. Must match
	// the tool's registered name exactly (e.g. "shell", "read", "my-tool").
	// The one exception is the core shell tool, which is also found under
	// the name it had before its shell became configurable, "bash". A
	// renderer naming a tool exactly always wins over that fallback, so a
	// custom tool of your own named "bash" keeps its own renderer.
	//
	// ToolName can also be a pattern in the syntax of path.Match, so that
	// one renderer applies to a group of tools. "*" matches every tool,
	// "github__*" the tools of the MCP server "github", and "*__*" every MCP
	// tool. The pattern "*" alone also matches a name with a "/". In a
	// longer pattern, as in path.Match, "*" and "?" do not match a "/". A
	// renderer found by the exact name or the "bash" fallback wins over a
	// pattern. When several patterns match, the last one registered wins.
	ToolName string

	// DisplayName, if non-empty, replaces the auto-capitalized tool name
	// shown in the header line (e.g. "Shell" instead of "Bash").
	DisplayName string

	// BorderColor, if non-empty, overrides the default border color for
	// the tool result block. Accepts a hex color string (e.g. "#89b4fa").
	// By default, the border is green for success and red for error.
	BorderColor string

	// Background, if non-empty, sets a background color for the entire
	// tool result block. Accepts a hex color string (e.g. "#1e1e2e").
	// By default, no background is applied.
	Background string

	// BodyMarkdown, when true, passes the RenderBody output through the
	// glamour markdown renderer before display. This lets extensions return
	// markdown-formatted text without needing access to Kit's internal
	// rendering functions. Ignored when RenderBody is nil or returns empty.
	BodyMarkdown bool

	// MaxBodyLines, when greater than zero, sets how many lines of the tool
	// result the transcript shows when Kit renders the body itself. That is
	// the builtin renderer for the tool, or plain text. It applies when
	// RenderBody is nil or returns an empty string. The message inspector
	// still shows the full result.
	MaxBodyLines int

	// RenderHeader, if non-nil, replaces the default parameter formatting
	// in the tool header line. Receives the JSON-encoded arguments and the
	// maximum width in columns. Return a short summary string for display
	// after the tool name, or empty string to fall back to default formatting.
	// Return promptly; follow the TUI callback rules on EditorConfig.HandleKey.
	RenderHeader func(toolArgs string, width int) string

	// RenderBody, if non-nil, replaces the default tool result body rendering.
	// Receives the result text, error flag, and available width in columns.
	// Return the full styled body content, or empty string to fall back to
	// the builtin renderer (or default).
	// Return promptly; follow the TUI callback rules on EditorConfig.HandleKey.
	RenderBody func(toolResult string, isError bool, width int) string
}

// ---------------------------------------------------------------------------
// Editor interceptor types (exposed to Yaegi — concrete structs)
// ---------------------------------------------------------------------------

// EditorKeyActionType defines the outcome of an editor key interception.
type EditorKeyActionType string

const (
	// EditorKeyPassthrough lets the built-in editor handle the key normally.
	EditorKeyPassthrough EditorKeyActionType = "passthrough"

	// EditorKeyConsumed means the extension handled the key. The editor
	// should re-render but not process the key further.
	EditorKeyConsumed EditorKeyActionType = "consumed"

	// EditorKeyRemap transforms the key into a different key before passing
	// it to the built-in editor. Use RemappedKey to specify the target
	// (e.g., "left", "right", "up", "down", "backspace", "delete", "enter",
	// "tab", "home", "end", or a single character like "a").
	EditorKeyRemap EditorKeyActionType = "remap"

	// EditorKeySubmit forces immediate text submission. The SubmitText field
	// specifies the text to submit (empty = use editor's current text).
	EditorKeySubmit EditorKeyActionType = "submit"
)

// EditorKeyAction is returned by an editor interceptor's HandleKey function
// to indicate how a key press should be handled.
type EditorKeyAction struct {
	// Type determines the action taken.
	Type EditorKeyActionType

	// RemappedKey is the target key name for EditorKeyRemap. Must be a
	// recognized key name (e.g., "left", "right", "up", "down", "backspace",
	// "delete", "enter", "tab", "home", "end", "esc", "space", or a single
	// printable character).
	RemappedKey string

	// SubmitText is the text to submit for EditorKeySubmit. If empty, the
	// editor's current content is submitted instead.
	SubmitText string
}

// EditorConfig defines an editor interceptor/decorator that wraps the built-in
// input editor. Extensions can intercept key events (remap, consume, or force
// submit) and/or modify the rendered output (add mode indicators, apply visual
// effects).
//
// Uses concrete function fields instead of interfaces for Yaegi safety.
//
// IMPORTANT (Yaegi limitation — forward references lose their bodies):
// If you reference a function BY NAME from inside a function literal, and
// that function is declared LATER in the file, Yaegi builds the wrapper
// before the function is compiled. The field then holds a callable that does
// nothing and returns zero values — no panic, no error. This affects every
// Kit API taking a function, and also direct arguments such as
// api.OnToolCall(fn) and api.RegisterShortcut(def, fn).
//
//	// BROKEN — myHandler is declared below this closure:
//	api.OnAgentStart(func(e ext.AgentStartEvent, ctx ext.Context) {
//	    ctx.SetEditor(ext.EditorConfig{HandleKey: myHandler})
//	})
//	func myHandler(k, t string) ext.EditorKeyAction { ... }
//
// Any one of these fixes it:
//
//  1. Declare helpers ABOVE the code that references them (simplest).
//  2. Wrap in an anonymous closure:
//     HandleKey: func(k string, t string) ext.EditorKeyAction { return myHandler(k, t) }
//  3. Assign to a local first: f := myHandler; ...{HandleKey: f}
//
// Verified against yaegi v0.12.0-v0.16.1; not fixed upstream.
type EditorConfig struct {
	// HandleKey intercepts key presses before they reach the built-in editor.
	// It receives the key name (e.g., "a", "enter", "alt+p", "backspace")
	// and the editor's current text content. Return an EditorKeyAction to
	// control how the key is handled.
	//
	// Unlike RegisterShortcut handlers, this is called synchronously on the
	// TUI event loop: a blocking call here freezes the whole interface. Keep
	// it fast, and dispatch slow work to a goroutine.
	//
	// Print, PrintInfo, PrintError, PrintBlock, SetEditorText, SetModel's TUI
	// notification, and Exit use deferred FIFO delivery; they do not need an
	// author-created goroutine for TUI delivery. SetModel still resolves the
	// model and runs hooks synchronously. SetEditorText requests a later
	// update; it does not change this callback's currentText argument.
	// NewSession, PromptSelect, PromptMultiSelect, PromptConfirm, PromptInput,
	// and ShowOverlay wait for replies and must run outside TUI callbacks
	// (see NewSession for a goroutine example). Render callbacks share these
	// rules and must return promptly. Unconditional printing or UI mutation
	// on every render can trigger repeated repaints.
	//
	// The interceptor is the last hook before the editor, so it never sees
	// keys an earlier stage consumed — among them "ctrl+c", any registered
	// extension shortcut, "esc" while a turn is running, "ctrl+x" and its
	// chord suffix, and the scrollback bindings such as "pgup".
	//
	// If nil, all keys pass through to the built-in editor unchanged.
	HandleKey func(key string, currentText string) EditorKeyAction

	// Render wraps the built-in editor's rendered output. It receives the
	// available width and the default-rendered content (including title,
	// textarea, popup, and help text). Return the modified content to display.
	//
	// If nil, the default rendering is used unchanged.
	// Return promptly; follow HandleKey's TUI callback rules. Avoid repeated
	// printing or UI mutation on every render.
	Render func(width int, defaultContent string) string
}

// ---------------------------------------------------------------------------
// Typed events (all concrete structs — safe for Yaegi)
// ---------------------------------------------------------------------------

// ToolCallEvent fires before a tool executes.
type ToolCallEvent struct {
	ToolName   string
	ToolCallID string
	ToolKind   string         // Tool classification: "execute", "edit", "read", "search", "agent"
	Input      string         // JSON-encoded tool parameters
	ParsedArgs map[string]any // Pre-parsed arguments for convenience (nil on parse failure)
	// Source indicates who initiated the tool call.
	// Currently always "llm" (all tool calls originate from the LLM agent loop).
	// Future user-initiated tool features may set this to "user".
	Source string
}

func (e ToolCallEvent) Type() EventType { return ToolCall }

// ToolCallResult controls whether the tool call proceeds.
type ToolCallResult struct {
	Block  bool
	Reason string
}

func (ToolCallResult) isResult() {}

// ToolCallInputStartEvent fires when the LLM begins generating tool call
// arguments. The tool name is known but the full argument JSON is still
// being streamed.
type ToolCallInputStartEvent struct {
	ToolCallID string
	ToolName   string
	ToolKind   string // Tool classification: "execute", "edit", "read", "search", "agent"
}

func (e ToolCallInputStartEvent) Type() EventType { return ToolCallInputStart }

// ToolCallInputDeltaEvent fires for each streamed fragment of tool call
// arguments as they arrive from the LLM.
type ToolCallInputDeltaEvent struct {
	ToolCallID string
	Delta      string // JSON fragment of tool arguments
}

func (e ToolCallInputDeltaEvent) Type() EventType { return ToolCallInputDelta }

// ToolCallInputEndEvent fires when tool argument streaming is complete,
// before the tool call is parsed and execution begins.
type ToolCallInputEndEvent struct {
	ToolCallID string
}

func (e ToolCallInputEndEvent) Type() EventType { return ToolCallInputEnd }

// ToolExecutionStartEvent fires when a tool begins executing.
type ToolExecutionStartEvent struct {
	ToolCallID string
	ToolName   string
	ToolKind   string
}

func (e ToolExecutionStartEvent) Type() EventType { return ToolExecutionStart }

// ToolExecutionEndEvent fires when a tool finishes executing.
type ToolExecutionEndEvent struct {
	ToolCallID string
	ToolName   string
	ToolKind   string
}

func (e ToolExecutionEndEvent) Type() EventType { return ToolExecutionEnd }

// ToolOutputEvent fires when a tool produces streaming output chunks.
// This is primarily used for long-running tools like the shell tool to show output
// in real-time as it arrives, before the tool completes.
type ToolOutputEvent struct {
	ToolCallID string
	ToolName   string
	ToolKind   string
	Chunk      string // Output text chunk
	IsStderr   bool   // Whether this chunk came from stderr
}

func (e ToolOutputEvent) Type() EventType { return ToolOutput }

// ToolResultEvent fires after tool execution with the output.
type ToolResultEvent struct {
	ToolCallID string
	ToolName   string
	ToolKind   string
	Input      string
	Content    string
	IsError    bool
	Metadata   string // Optional JSON-encoded structured metadata (e.g. file diffs)
}

func (e ToolResultEvent) Type() EventType { return ToolResult }

// ToolResultResult can modify the tool's output before it reaches the LLM.
type ToolResultResult struct {
	Content *string // nil = unchanged
	IsError *bool   // nil = unchanged
}

func (ToolResultResult) isResult() {}

// InputEvent fires when user input is received.
type InputEvent struct {
	Text   string
	Source string // "interactive", "cli", "script", "queue"
}

func (e InputEvent) Type() EventType { return Input }

// InputResult controls what happens with user input.
//
//	Action: "continue" (default), "transform", "handled"
type InputResult struct {
	Action string
	Text   string // replacement text when Action="transform"
}

func (InputResult) isResult() {}

// BeforeAgentStartEvent fires before the agent loop begins.
type BeforeAgentStartEvent struct {
	Prompt string
}

func (e BeforeAgentStartEvent) Type() EventType { return BeforeAgentStart }

// BeforeAgentStartResult can inject context before the agent runs.
type BeforeAgentStartResult struct {
	InjectText   *string
	SystemPrompt *string
}

func (BeforeAgentStartResult) isResult() {}

// AgentStartEvent fires when the agent loop begins.
type AgentStartEvent struct {
	Prompt string
}

func (e AgentStartEvent) Type() EventType { return AgentStart }

// AgentEndEvent fires when the agent finishes responding. In addition to the
// final response and stop reason, the event carries per-turn aggregates so
// observer-style extensions don't have to maintain parallel bookkeeping in
// OnToolResult / OnStepFinish handlers.
type AgentEndEvent struct {
	Response   string
	StopReason string // "completed", "cancelled", "error"

	// ToolCallCount is the total number of tool invocations observed during
	// this turn (sum across all steps).
	ToolCallCount int

	// ToolNames lists the tool names invoked during this turn, in call order.
	// Duplicates are preserved (e.g. two shell calls produce ["shell", "shell"]).
	ToolNames []string

	// LLMCallCount is the number of LLM round-trips (tool-loop iterations)
	// performed during this turn. Always >= 1 for a successful turn.
	LLMCallCount int

	// InputTokensDelta is the sum of input tokens consumed during this turn
	// across every LLM call (including cache-hit input tokens).
	InputTokensDelta int

	// OutputTokensDelta is the sum of output tokens generated during this turn.
	OutputTokensDelta int

	// CacheReadTokensDelta is the sum of cache-read tokens during this turn.
	CacheReadTokensDelta int

	// CacheWriteTokensDelta is the sum of cache-write tokens during this turn.
	CacheWriteTokensDelta int

	// CostDelta is the total cost in USD attributable to this turn. Computed
	// from per-step usage and current model pricing. Zero when pricing is
	// unknown or OAuth credentials are in use.
	CostDelta float64

	// DurationMs is the elapsed wall-clock time from AgentStart to AgentEnd,
	// in milliseconds.
	DurationMs int64
}

func (e AgentEndEvent) Type() EventType { return AgentEnd }

// MessageStartEvent fires when a new assistant message begins.
type MessageStartEvent struct{}

func (e MessageStartEvent) Type() EventType { return MessageStart }

// MessageUpdateEvent fires for each streaming text chunk.
type MessageUpdateEvent struct {
	Chunk string
}

func (e MessageUpdateEvent) Type() EventType { return MessageUpdate }

// MessageEndEvent fires when the assistant message is complete.
type MessageEndEvent struct {
	Content string
}

func (e MessageEndEvent) Type() EventType { return MessageEnd }

// SessionStartEvent fires when a session is loaded or created.
type SessionStartEvent struct {
	SessionID string
}

func (e SessionStartEvent) Type() EventType { return SessionStart }

// SessionShutdownEvent fires when the application is closing.
type SessionShutdownEvent struct{}

// ModelChangeEvent fires after the active model is changed via ctx.SetModel().
type ModelChangeEvent struct {
	// NewModel is the model string that was set (e.g. "anthropic/claude-sonnet-4-5-20250929").
	NewModel string
	// PreviousModel is the model string before the change.
	PreviousModel string
	// Source indicates what triggered the change: "extension" for ctx.SetModel(),
	// "user" for interactive model selection.
	Source string
}

func (e SessionShutdownEvent) Type() EventType { return SessionShutdown }

func (e ModelChangeEvent) Type() EventType { return ModelChange }

// ThinkingLevelChangeEvent fires after the extended-thinking effort level
// changes. Handlers that display the level should re-read it here rather than
// caching a value from session start.
type ThinkingLevelChangeEvent struct {
	// NewLevel is the level now in effect: "off", "none", "minimal", "low",
	// "medium", or "high".
	NewLevel string
	// PreviousLevel is the level before the change.
	PreviousLevel string
	// Source indicates what triggered the change:
	//   "user"           — the /thinking command or the shift+tab shortcut
	//   "model_fallback" — an automatic downgrade because the newly selected
	//                      model does not support the previous level
	Source string
}

func (e ThinkingLevelChangeEvent) Type() EventType { return ThinkingLevelChange }

// TerminalResizeEvent fires when the terminal is resized, and once at startup
// with the initial dimensions so a handler can lay out without waiting for the
// user to resize. Interactive TUI only.
//
// The same values are available through Context.GetTerminalSize();
// this event exists so extensions can re-render chrome immediately instead of
// polling.
type TerminalResizeEvent struct {
	// Width is the new terminal width in columns.
	Width int
	// Height is the new terminal height in rows.
	Height int
}

func (e TerminalResizeEvent) Type() EventType { return TerminalResize }

// TurnStateChangeEvent fires when the UI enters or leaves its working state.
//
// This is a superset of AgentStart/AgentEnd: it also covers work that never
// reaches the agent loop (shell commands run with "!"), and it fires on every
// path back to idle, including cancellation and error. Use it for UI that must
// track whether Kit is busy — a spinner or a turn timer — and use
// AgentStart/AgentEnd when you specifically care about agent turns and their
// token usage.
//
// Interactive TUI only.
type TurnStateChangeEvent struct {
	// State is the state just entered: "working" or "idle".
	State string
	// Previous is the state left behind, using the same vocabulary.
	Previous string
}

func (e TurnStateChangeEvent) Type() EventType { return TurnStateChange }

// MCPServerInfo describes one loaded MCP server in an MCPToolsReadyEvent.
type MCPServerInfo struct {
	// Name is the server name from the mcpServers config.
	Name string
	// Tools lists the server's tools by the names the server gives them,
	// without the "server__" prefix that the model sees. Sorted.
	Tools []string
}

// MCPToolsReadyEvent fires once, when the background loading of the
// configured MCP servers has finished, successfully or not.
//
// Interactive TUI only.
type MCPToolsReadyEvent struct {
	// Servers lists the servers that loaded, sorted by name. A server that
	// failed to load is not listed.
	Servers []MCPServerInfo
}

func (e MCPToolsReadyEvent) Type() EventType { return MCPToolsReady }

// ContextPrepareEvent fires after the context window is built from the session
// tree and before the messages are sent to the LLM. Handlers can inspect the
// messages and return a modified set to filter, reorder, or inject context.
type ContextPrepareEvent struct {
	// Messages is the current context window that will be sent to the LLM.
	// Each ContextMessage includes an Index field that maps back to the
	// position in the original message array (for identity-preserving edits).
	Messages []ContextMessage
}

func (e ContextPrepareEvent) Type() EventType { return ContextPrepare }

// ContextPrepareResult allows extensions to replace the context window.
// Return nil to leave the context unchanged.
type ContextPrepareResult struct {
	// Messages replaces the entire context window. Each entry with a
	// non-negative Index reuses the original message at that position
	// (preserving tool calls, reasoning, etc.); entries with Index < 0
	// are created fresh from Role + Content.
	Messages []ContextMessage
}

func (ContextPrepareResult) isResult() {}

// BeforeForkEvent fires before the session tree is branched to a different
// entry point (via the tree selector or /fork command).
type BeforeForkEvent struct {
	// TargetID is the session entry ID being branched to.
	TargetID string
	// IsUserMessage is true if the selected entry is a user message
	// (which causes the fork to target the parent entry).
	IsUserMessage bool
	// UserText is the user message text (non-empty only when IsUserMessage is true).
	UserText string
}

func (e BeforeForkEvent) Type() EventType { return BeforeFork }

// BeforeForkResult controls whether the fork proceeds. Return Cancel=true
// with an optional Reason to block the fork.
type BeforeForkResult struct {
	// Cancel, when true, prevents the fork from proceeding.
	Cancel bool
	// Reason is a human-readable explanation shown to the user when
	// Cancel is true. Empty string uses a default message.
	Reason string
}

func (BeforeForkResult) isResult() {}

// BeforeSessionSwitchEvent fires before the session is switched to a new
// branch (e.g. /new or /clear commands).
type BeforeSessionSwitchEvent struct {
	// Reason describes why the switch is happening: "new" for /new command,
	// "clear" for /clear command.
	Reason string
	// InitialPrompt, when non-empty, is the prompt that will be submitted
	// as the first user turn of the new session. Set when /new is invoked
	// with an argument (e.g. "/new continue from HANDOFF.md") or when an
	// extension calls ctx.NewSession(prompt). Extensions may inspect this
	// to decide whether to allow the switch.
	InitialPrompt string
}

func (e BeforeSessionSwitchEvent) Type() EventType { return BeforeSessionSwitch }

// BeforeSessionSwitchResult controls whether the session switch proceeds.
// Return Cancel=true with an optional Reason to block the switch.
type BeforeSessionSwitchResult struct {
	// Cancel, when true, prevents the session switch from proceeding.
	Cancel bool
	// Reason is a human-readable explanation shown to the user when
	// Cancel is true. Empty string uses a default message.
	Reason string
}

func (BeforeSessionSwitchResult) isResult() {}

// BeforeCompactEvent fires before context compaction runs. Provides
// information about the current context state to help extensions decide
// whether to allow or block compaction.
type BeforeCompactEvent struct {
	// EstimatedTokens is the estimated token count of the conversation.
	EstimatedTokens int
	// ContextLimit is the model's context window size in tokens.
	ContextLimit int
	// UsagePercent is the fraction of context used (0.0–1.0).
	UsagePercent float64
	// MessageCount is the number of messages in the conversation.
	MessageCount int
	// IsAutomatic is true when compaction was triggered automatically
	// (as opposed to manual /compact command).
	IsAutomatic bool
}

func (e BeforeCompactEvent) Type() EventType { return BeforeCompact }

// BeforeCompactResult controls whether compaction proceeds. Return
// Cancel=true with an optional Reason to block compaction, or provide
// a custom Summary to replace the default LLM-generated one.
type BeforeCompactResult struct {
	// Cancel, when true, prevents compaction from proceeding.
	Cancel bool
	// Reason is a human-readable explanation shown to the user when
	// Cancel is true. Empty string uses a default message.
	Reason string
	// Summary, when non-empty, replaces the default LLM-generated summary.
	// The extension is responsible for generating a useful summary.
	// Ignored when Cancel is true.
	Summary string
}

func (BeforeCompactResult) isResult() {}

// ---------------------------------------------------------------------------
// Subagent lifecycle events (exposed to Yaegi — concrete structs)
// ---------------------------------------------------------------------------

// SubagentStartEvent fires when a subagent tool call begins executing.
type SubagentStartEvent struct {
	// ToolCallID is the LLM-assigned ID of the subagent tool call.
	// Use this to correlate SubagentChunkEvent and SubagentEndEvent.
	ToolCallID string
	// Task is the task description passed to the subagent.
	Task string
}

func (e SubagentStartEvent) Type() EventType { return SubagentStart }

// SubagentChunkEvent fires for each real-time event from a running subagent.
// Type field indicates the kind of event; read the relevant fields accordingly.
type SubagentChunkEvent struct {
	// ToolCallID matches the SubagentStartEvent.ToolCallID for this subagent.
	ToolCallID string
	// Task is the task description (repeated for convenience).
	Task string
	// ChunkType identifies the event kind:
	//   "text"                 — LLM text chunk (read Content)
	//   "reasoning"            — reasoning/thinking delta (read Content)
	//   "tool_call"            — subagent called a tool (read ToolName, ToolArgs)
	//   "tool_result"          — tool returned a result (read ToolName, ToolResult, IsError)
	//   "tool_execution_start" — tool began executing (read ToolName)
	//   "tool_execution_end"   — tool finished executing (read ToolName)
	//   "turn_start"           — subagent turn began
	//   "turn_end"             — subagent turn ended
	//   "step_resume"          — subagent restarted a failed step; drop the
	//                            text received since the last tool_result
	ChunkType string
	// Content carries text for "text" and "reasoning" chunk types.
	Content string
	// ToolName is set on tool-related chunk types.
	ToolName string
	// ToolArgs is the JSON-encoded tool arguments for "tool_call" chunks.
	ToolArgs string
	// ToolResult is the tool output for "tool_result" chunks.
	ToolResult string
	// IsError is true when a "tool_result" chunk represents an error.
	IsError bool
}

func (e SubagentChunkEvent) Type() EventType { return SubagentChunk }

// SubagentEndEvent fires when a subagent tool call completes.
type SubagentEndEvent struct {
	// ToolCallID matches the SubagentStartEvent.ToolCallID for this subagent.
	ToolCallID string
	// Task is the task description.
	Task string
	// Response is the subagent's final text response (empty on error).
	Response string
	// ErrorMsg is non-empty when the subagent failed.
	ErrorMsg string
}

func (e SubagentEndEvent) Type() EventType { return SubagentEnd }

// ---------------------------------------------------------------------------
// Step lifecycle events (exposed to Yaegi — concrete structs)
// ---------------------------------------------------------------------------

// StepStartEvent fires when a new LLM call begins within a multi-step agent turn.
type StepStartEvent struct {
	StepNumber int
}

func (e StepStartEvent) Type() EventType { return StepStart }

// StepFinishEvent fires when a step completes, providing step metadata and
// token usage. Usage fields are plain int64 (not LLMUsage) because Yaegi
// cannot handle fantasy types across the interpreter boundary.
type StepFinishEvent struct {
	StepNumber       int
	HasToolCalls     bool
	FinishReason     string
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
}

func (e StepFinishEvent) Type() EventType { return StepFinish }

// ReasoningStartEvent fires when the LLM begins reasoning/thinking.
type ReasoningStartEvent struct {
	ID string
}

func (e ReasoningStartEvent) Type() EventType { return ReasoningStart }

// WarningsEvent fires when the LLM provider returns warnings about the request.
type WarningsEvent struct {
	Warnings []string
}

func (e WarningsEvent) Type() EventType { return Warnings }

// SourceEvent fires when the LLM references a source (e.g. from web search).
type SourceEvent struct {
	SourceType string
	ID         string
	URL        string
	Title      string
}

func (e SourceEvent) Type() EventType { return Source }

// ErrorEvent fires when an agent-level error occurs during streaming.
// Uses string instead of error because Yaegi cannot handle the error
// interface reliably across the interpreter boundary.
type ErrorEvent struct {
	Error string
}

func (e ErrorEvent) Type() EventType { return Error }

// RetryEvent fires when the LLM provider request is retried after a
// transient error.
type RetryEvent struct {
	// Attempt is the retry number, starting at 1 for each model request.
	Attempt int
	Error   string
	Delay   time.Duration
}

func (e RetryEvent) Type() EventType { return Retry }

// StepResumeEvent fires when a streaming step failed with a transient
// provider error and is restarted from the last completed step after Delay.
// The failed step may already have streamed output (message updates,
// reasoning, tool input). That output is discarded and is not saved.
// Completed steps and tool results are kept, and no tool runs again. A
// StepStart event with the same StepNumber follows when the step restarts.
type StepResumeEvent struct {
	// StepNumber is the turn-wide number of the step that restarts.
	StepNumber int
	// Resume is the resume number in this turn, starting at 1.
	Resume int
	Error  string
	Delay  time.Duration
}

func (e StepResumeEvent) Type() EventType { return StepResume }

// PrepareStepEvent fires between steps within a multi-step agent turn,
// after steering messages are injected and before messages are sent to
// the LLM. Handlers can inspect and replace the context window.
type PrepareStepEvent struct {
	// StepNumber is the zero-based step index within the current turn.
	StepNumber int
	// Messages is the current context window that will be sent to the LLM.
	Messages []ContextMessage
}

func (e PrepareStepEvent) Type() EventType { return PrepareStep }

// PrepareStepResult allows extensions to replace the context window between
// steps. Return nil Messages to leave the context unchanged.
type PrepareStepResult struct {
	// Messages replaces the entire context window for this step. If nil,
	// the original messages are used unchanged. Messages with a non-negative
	// Index reuse the original message at that position; messages with
	// Index < 0 are created fresh from Role + Content.
	Messages []ContextMessage
}

func (PrepareStepResult) isResult() {}

// LLMUsageEvent fires after each LLM provider call with the per-call token
// and cost deltas. Use this for accurate budget tracking, cost dashboards,
// and any logic that needs to react between LLM calls within a single agent
// turn (rather than only at turn boundaries).
//
// A single agent turn typically produces multiple LLMUsageEvents (one per
// tool-loop iteration). The Model and Provider fields reflect the model used
// for that specific call, which may differ from earlier calls if the
// extension switched models mid-turn via ctx.SetModel().
type LLMUsageEvent struct {
	// InputTokens is the number of input tokens for this call.
	InputTokens int
	// OutputTokens is the number of output tokens generated by this call.
	OutputTokens int
	// CacheReadTokens is the number of cache-hit input tokens (provider-specific).
	CacheReadTokens int
	// CacheWriteTokens is the number of cache-write tokens.
	CacheWriteTokens int
	// Cost is the USD cost of this call computed from the model's per-token
	// pricing. Zero when pricing is unknown or OAuth credentials are in use.
	Cost float64
	// Model is the model identifier used for this call (e.g. "claude-sonnet-4-5-20250929").
	Model string
	// Provider is the provider identifier (e.g. "anthropic", "openai").
	Provider string
	// RequestID is an optional correlation id for the underlying provider
	// call. May be empty when the provider does not surface one.
	RequestID string
	// StepNumber is the zero-based step index within the current agent turn.
	StepNumber int
	// FinishReason mirrors the provider's finish reason for this call
	// (e.g. "stop", "tool_calls", "length"). May be empty.
	FinishReason string
}

func (e LLMUsageEvent) Type() EventType { return LLMUsage }

// ThemeColors holds the active theme's colors as "#rrggbb" hex strings, with
// the light/dark variants already resolved for the terminal's appearance.
// Returned by ctx.GetTheme().
//
// It is the read counterpart to ThemeColorConfig: that type describes a theme
// being registered (light and dark for each slot), this one reports the colors
// actually in effect right now.
type ThemeColors struct {
	// Name is the active theme's name, e.g. "catppuccin".
	Name string
	// Dark is true when the resolved colors are the dark variants.
	Dark bool

	Primary     string
	Secondary   string
	Success     string
	Warning     string
	Error       string
	Info        string
	Text        string
	Muted       string
	VeryMuted   string
	Background  string
	Border      string
	MutedBorder string
	System      string
	Tool        string
	Accent      string
	Highlight   string

	// Markdown/syntax highlighting colors.
	MdHeading string
	MdLink    string
	MdKeyword string
	MdString  string
	MdNumber  string
	MdComment string
}

// ANSI wraps text in a truecolor foreground escape for the given theme hex
// color and resets afterwards. An empty or malformed color returns text
// unchanged, so a partially-defined theme degrades to plain output rather
// than leaking escape codes.
//
// Widget Render output is used verbatim, so this is how an extension paints
// arbitrary UI in the user's theme.
func (t ThemeColors) ANSI(hexColor, text string) string {
	r, g, b, ok := parseThemeHex(hexColor)
	if !ok {
		return text
	}
	return fmt.Sprintf("\033[38;2;%d;%d;%dm%s\033[0m", r, g, b, text)
}

// ANSIBold is ANSI with the bold attribute set.
func (t ThemeColors) ANSIBold(hexColor, text string) string {
	r, g, b, ok := parseThemeHex(hexColor)
	if !ok {
		return "\033[1m" + text + "\033[0m"
	}
	return fmt.Sprintf("\033[1;38;2;%d;%d;%dm%s\033[0m", r, g, b, text)
}

// parseThemeHex accepts "#rgb" and "#rrggbb" (with or without the leading #).
func parseThemeHex(s string) (r, g, b int, ok bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	switch len(s) {
	case 3:
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	case 6:
	default:
		return 0, 0, 0, false
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0, 0, 0, false
	}
	return int(v>>16) & 0xFF, int(v>>8) & 0xFF, int(v) & 0xFF, true
}

// ThemeColor is an adaptive color pair with light and dark hex values.
// Either field may be empty to inherit from the default theme.
type ThemeColor struct {
	Light string
	Dark  string
}

// ThemeColorConfig defines a complete color theme that extensions can register
// programmatically via ctx.RegisterTheme(). Uses plain hex strings (not
// color.Color) so the type is safe to pass across the Yaegi boundary.
type ThemeColorConfig struct {
	Primary     ThemeColor
	Secondary   ThemeColor
	Success     ThemeColor
	Warning     ThemeColor
	Error       ThemeColor
	Info        ThemeColor
	Text        ThemeColor
	Muted       ThemeColor
	VeryMuted   ThemeColor
	Background  ThemeColor
	Border      ThemeColor
	MutedBorder ThemeColor
	System      ThemeColor
	Tool        ThemeColor
	Accent      ThemeColor
	Highlight   ThemeColor

	// Markdown/syntax highlighting overrides.
	MdHeading ThemeColor
	MdLink    ThemeColor
	MdKeyword ThemeColor
	MdString  ThemeColor
	MdNumber  ThemeColor
	MdComment ThemeColor
}
