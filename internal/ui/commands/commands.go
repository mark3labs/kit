package commands

import (
	"slices"
	"strings"
)

// SlashCommand represents a user-invokable slash command with its metadata.
// Commands can have multiple aliases and are organized by category for better
// discoverability and help display.
type SlashCommand struct {
	Name        string
	Description string
	Aliases     []string
	Category    string                       // e.g., "Navigation", "System", "Info"
	Complete    func(prefix string) []string // optional argument tab-completion
	HasArgs     bool                         // true when the command expects arguments (e.g. prompt templates with placeholders)
}

// SlashCommands provides the global registry of all available slash commands
// in the application. Commands are organized by category (Info, System) and
// include their primary names, descriptions, and alternative aliases.
var SlashCommands = []SlashCommand{
	{
		Name:        "/help",
		Description: "Show available commands and usage information",
		Category:    "Info",
		Aliases:     []string{"/h", "/?"},
	},
	{
		Name:        "/tools",
		Description: "List all available MCP tools",
		Category:    "Info",
		Aliases:     []string{"/t"},
	},
	{
		Name:        "/servers",
		Description: "Show connected MCP servers",
		Category:    "Info",
		Aliases:     []string{"/s"},
	},

	{
		Name:        "/clear",
		Description: "Clear conversation and start fresh",
		Category:    "System",
		Aliases:     []string{"/c", "/cls"},
	},
	{
		Name:        "/usage",
		Description: "Show token usage statistics",
		Category:    "Info",
		Aliases:     []string{"/u"},
	},
	{
		Name:        "/goal",
		Description: "Keep working until an objective is met (/goal pause|resume|clear)",
		Category:    "System",
		HasArgs:     true,
		Complete: func(prefix string) []string {
			var out []string
			for _, control := range []string{"pause", "resume", "clear"} {
				if strings.HasPrefix(control, strings.ToLower(prefix)) {
					out = append(out, control)
				}
			}
			return out
		},
	},
	{
		Name:        "/reset-usage",
		Description: "Reset usage statistics",
		Category:    "System",
		Aliases:     []string{"/ru"},
	},
	{
		Name:        "/clear-queue",
		Description: "Clear all queued messages",
		Category:    "System",
		Aliases:     []string{"/cq"},
	},
	{
		Name:        "/compact",
		Description: "Summarise older messages to free context space",
		Category:    "System",
		Aliases:     []string{"/co"},
	},
	{
		Name:        "/model",
		Description: "Switch to a different model",
		Category:    "System",
		Aliases:     []string{"/m"},
	},
	{
		Name:        "/connect",
		Description: "Add an API key for a provider (saved in the credentials file)",
		Category:    "System",
		Aliases:     []string{"/login"},
		// No Complete function: /connect opens a modal picker (like /model).
	},
	{
		Name:        "/mode",
		Description: "Select a model mode",
		Category:    "System",
	},
	{
		Name:        "/thinking",
		Description: "Set model-specific reasoning effort (no argument lists choices)",
		Category:    "System",
		Aliases:     []string{"/think"},
		// No Complete function: /thinking opens a modal picker (like /model),
		// so a space-triggered arg-completer popup would compete with it and
		// offer levels the current model does not accept.
	},
	{
		Name:        "/refresh",
		Description: "Refresh terminal colors and repaint the screen",
		Category:    "System",
	},
	{
		Name:        "/theme",
		Description: "Switch color theme (e.g. /theme catppuccin)",
		Category:    "System",
		// No Complete function: /theme opens a modal picker (like /model), so
		// a space-triggered arg-completer popup would compete with it.
	},
	{
		Name:        "/shortcuts",
		Description: "List keyboard shortcuts registered by extensions",
		Category:    "System",
	},
	{
		Name:        "/reload-ext",
		Description: "Hot-reload all extensions from disk",
		Category:    "System",
		Aliases:     []string{"/re"},
	},
	{
		Name:        "/kill",
		Description: "Stop this daemon session, or quit Kit",
		Category:    "System",
	},
	{
		Name:        "/quit",
		Description: "Exit the application",
		Category:    "System",
		Aliases:     []string{"/q", "/exit"},
	},

	// Navigation commands (tree sessions)
	{
		Name:        "/tree",
		Description: "Navigate session tree (switch branches)",
		Category:    "Navigation",
	},
	{
		Name:        "/fork",
		Description: "Fork to new session from an earlier message",
		Category:    "Navigation",
	},
	{
		Name:        "/new",
		Description: "Start a new session (optionally with an initial prompt)",
		Category:    "Navigation",
		Aliases:     []string{"/n"},
		HasArgs:     true,
	},
	{
		Name:        "/name",
		Description: "Set a display name for this session",
		Category:    "Navigation",
	},
	{
		Name:        "/resume",
		Description: "Open session picker to switch sessions",
		Category:    "Navigation",
		Aliases:     []string{"/r"},
	},
	{
		Name:        "/jobs",
		Description: "List background jobs or show /jobs <job-id> output",
		Category:    "System",
		HasArgs:     true,
	},
	{
		Name:        "/cancel-job",
		Description: "Stop background work: /cancel-job <job-id>",
		Category:    "System",
		HasArgs:     true,
	},
	{
		Name:        "/subagents",
		Description: "Inspect retained subagent conversations (read-only)",
		Category:    "Navigation",
	},
	{
		Name:        "/kill-subagent",
		Description: "Pick a running subagent and stop it",
		Category:    "System",
		Aliases:     []string{"/ks"},
		// No Complete function: /kill-subagent opens a modal picker.
	},
	{
		Name:        "/copy",
		Description: "Copy the last message to the system clipboard",
		Category:    "System",
		Aliases:     []string{"/cp"},
	},
	{
		Name:        "/retry",
		Description: "Resubmit the last user message (e.g. after a provider error)",
		Category:    "System",
		Aliases:     []string{"/rt"},
	},
	{
		Name:        "/undo",
		Description: "Remove the last user message and its assistant/tool responses",
		Category:    "System",
		Aliases:     []string{"/un"},
	},
	{
		Name:        "/edit",
		Description: "Open a file in $EDITOR (fuzzy-find a path, then edit)",
		Category:    "System",
		Aliases:     []string{"/ed"},
		HasArgs:     true,
		// Note: no Complete callback — file fuzzy-finding is driven directly
		// by InputComponent (mirroring the @file popup with directory drill).
	},
	{
		Name:        "/export",
		Description: "Export session (JSONL by default, or /export path.jsonl)",
		Category:    "System",
	},
	{
		Name:        "/share",
		Description: "Share session via GitHub Gist (requires gh CLI)",
		Category:    "System",
	},
	{
		Name:        "/import",
		Description: "Import a session from a JSONL file (/import path.jsonl)",
		Category:    "System",
	},
	{
		Name:        "/session",
		Description: "Show session info and statistics",
		Category:    "Info",
	},
}

// GetCommandByName looks up a slash command by its primary name or any of its
// aliases. Returns a pointer to the matching SlashCommand, or nil if no command
// matches the provided name.
func GetCommandByName(name string) *SlashCommand {
	for i := range SlashCommands {
		cmd := &SlashCommands[i]
		if cmd.Name == name {
			return cmd
		}
		if slices.Contains(cmd.Aliases, name) {
			return cmd
		}
	}
	return nil
}

// ExtensionCommand is a slash command registered by an extension. Unlike
// built-in SlashCommands whose execution is hardcoded in handleSlashCommand,
// extension commands carry their own Execute callback.
type ExtensionCommand struct {
	Name        string
	Description string
	Execute     func(args string) (string, error)
	Complete    func(prefix string) []string // optional argument tab-completion
}

// FindExtensionCommand looks up an extension command by name from the given
// slice. Returns a pointer to the matching command, or nil if not found.
func FindExtensionCommand(name string, cmds []ExtensionCommand) *ExtensionCommand {
	for i := range cmds {
		if cmds[i].Name == name {
			return &cmds[i]
		}
	}
	return nil
}
