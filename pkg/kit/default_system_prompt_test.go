package kit

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func assertToolIndependentPrompt(t *testing.T, prompt string) {
	t.Helper()
	for _, forbidden := range []string{
		"Available tools:", "In addition to the tools above",
		"- read:", "- write:", "- edit:", "- shell:", "- grep:", "- find:", "- ls:",
		"grep/find/ls", "Use read", "Use edit", "Use write",
	} {
		if strings.Contains(prompt, forbidden) {
			t.Errorf("prompt contains tool-specific guidance %q", forbidden)
		}
	}
	if regexp.MustCompile(`\b(shell|cat)\b`).MatchString(prompt) {
		t.Error("prompt names a command execution capability")
	}
	for _, guidance := range []string{
		"tools provided for the current request", "Use only those tools",
		"descriptions and schemas", "explain the limitation",
	} {
		if !strings.Contains(prompt, guidance) {
			t.Errorf("prompt lacks availability guidance %q", guidance)
		}
	}
}

func TestDefaultSystemPromptToolIndependent(t *testing.T) {
	assertToolIndependentPrompt(t, defaultSystemPrompt)
}

func TestSystemPromptWithSelectedCoreTools(t *testing.T) {
	// Do not let ambient configuration affect tool selection or prompt content.
	for _, env := range os.Environ() {
		name, _, _ := strings.Cut(env, "=")
		if strings.HasPrefix(name, "KIT_") {
			t.Setenv(name, "")
		}
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Chdir(t.TempDir())

	const customPrompt = "CUSTOM-TOOL-MARKER: Use shell for commands."
	for _, tt := range []struct {
		name        string
		config      string
		coreTools   []string
		disable     bool
		custom      string
		wantRead    bool
		wantShell   bool
		readOnly    bool
		wantNoTools bool
	}{
		{name: "defaults", wantRead: true, wantShell: true},
		{name: "config excludes shell", config: "exclude-core-tools: [shell]\n", wantRead: true},
		{name: "config includes read", config: "include-core-tools: [read]\n", wantRead: true, readOnly: true},
		{name: "config disables core", config: "no-core-tools: true\n", wantNoTools: true},
		{name: "SDK includes read", coreTools: []string{"read"}, wantRead: true, readOnly: true},
		{name: "SDK disables core", disable: true, wantNoTools: true},
		{name: "custom prompt", coreTools: []string{"read"}, custom: customPrompt, wantRead: true, readOnly: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			configFile := filepath.Join(dir, "config.yml")
			if err := os.WriteFile(configFile, []byte(tt.config), 0o600); err != nil {
				t.Fatal(err)
			}
			rec := &recordingFactory{}
			k, err := New(context.Background(), &Options{
				Model: "local/test", Providers: map[string]ProviderFactory{"local": rec.factory("local")},
				ConfigFile: configFile, SessionDir: dir, WorkDir: dir,
				Quiet: true, NoSession: true, NoExtensions: true, NoSkills: true, NoAgents: true,
				CoreToolList: tt.coreTools, DisableCoreTools: tt.disable, SystemPrompt: tt.custom,
			})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			t.Cleanup(func() { _ = k.Close() })

			prompt := k.GetSystemPrompt()
			snapshotPrompt, tools := k.agent.RequestSnapshot()
			if snapshotPrompt != prompt {
				t.Error("request snapshot differs from GetSystemPrompt")
			}
			if tt.custom == "" {
				if !strings.Contains(prompt, defaultSystemPrompt) {
					t.Error("composed prompt lacks the default base")
				}
				assertToolIndependentPrompt(t, prompt)
			} else {
				if !strings.Contains(prompt, customPrompt) || strings.Contains(prompt, defaultSystemPrompt) {
					t.Error("custom base must be preserved without default guidance")
				}
			}

			names := make(map[string]bool)
			for _, tool := range tools {
				names[tool.Info().Name] = true
			}
			if names["read"] != tt.wantRead || names["shell"] != tt.wantShell {
				t.Errorf("tools = %v; want read=%t shell=%t", names, tt.wantRead, tt.wantShell)
			}
			if tt.readOnly && (len(names) != 1 || !names["read"]) {
				t.Errorf("tools = %v, want only read", names)
			}
			if tt.wantNoTools && len(names) != 0 {
				t.Errorf("tools = %v, want no tools", names)
			}
		})
	}
}
