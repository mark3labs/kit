package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
)

// writeModelPreference writes a model preference into the per-test
// preferences file, at the exact path the production preferencesPath reads.
// The directory is derived from os.UserConfigDir() after redirecting the
// environment: Linux honours XDG_CONFIG_HOME, macOS resolves
// $HOME/Library/Application Support, and Windows resolves %AppData%. So
// HOME and AppData are redirected too.
// Without this the fixture would miss the read path off Linux, and a
// developer's real preferences.yml could drive the result.
func writeModelPreference(t *testing.T, model string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	// Windows: os.UserConfigDir() resolves %AppData%; without this the
	// fixture would overwrite the developer's real preferences.yml.
	t.Setenv("AppData", dir)
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatalf("user config dir: %v", err)
	}
	kitDir := filepath.Join(cfgDir, "kit")
	if err := os.MkdirAll(kitDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	content := "model: " + model + "\n"
	if err := os.WriteFile(filepath.Join(kitDir, "preferences.yml"), []byte(content), 0o644); err != nil {
		t.Fatalf("write preferences: %v", err)
	}
}

// flagDefaultModel returns the --model flag's built-in default. A skipped
// restore leaves this value in place, which is what lands Kit on a model it
// has no credentials for and opens the selector at startup.
func flagDefaultModel() string {
	return rootCmd.PersistentFlags().Lookup("model").DefValue
}

// TestRestorePersistedPreferences_CustomModels models the restart case where
// the saved model is a custom/ entry defined in the `customModels` config
// section. The config supplies the baseUrl, so the preference must be
// restored even without --provider-url. Regression: the restore step used to
// drop every custom/* preference without provider-url, which landed Kit on
// the built-in default model and opened the model selector at startup.
func TestRestorePersistedPreferences_CustomModels(t *testing.T) {
	tests := []struct {
		name         string
		preference   string
		customModels map[string]any
		providerURL  string
		wantModel    string
	}{
		{
			name:       "custom model from customModels section is restored",
			preference: "custom/local-qwen4",
			customModels: map[string]any{
				"local-qwen4": map[string]any{
					"baseUrl": "http://localhost:8080/v1",
				},
			},
			wantModel: "custom/local-qwen4",
		},
		{
			name:         "custom model without config entry is skipped",
			preference:   "custom/some-session-endpoint",
			customModels: nil,
			wantModel:    flagDefaultModel(),
		},
		{
			name:       "custom model entry without baseUrl is skipped",
			preference: "custom/nameless",
			customModels: map[string]any{
				"nameless": map[string]any{
					"apiModelName": "some-model",
				},
			},
			wantModel: flagDefaultModel(),
		},
		{
			name:       "custom model restored when provider-url is set",
			preference: "custom/any",
			customModels: map[string]any{
				"any": map[string]any{"baseUrl": "http://localhost:1/v1"},
			},
			providerURL: "http://localhost:9/v1",
			wantModel:   "custom/any",
		},
		{
			name:       "non-custom preference is restored",
			preference: "anthropic/claude-sonnet-4-5",
			wantModel:  "anthropic/claude-sonnet-4-5",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Clear only the keys this test touches. viper.Reset() would wipe
			// the defaults and env bindings other tests rely on.
			for _, key := range []string{"model", "thinking-level", "customModels", "provider-url", "internal-thinking-level-inherited"} {
				viper.Set(key, nil)
			}
			t.Cleanup(func() {
				for _, key := range []string{"model", "thinking-level", "customModels", "provider-url", "internal-thinking-level-inherited"} {
					viper.Set(key, nil)
				}
				modelFlagChanged = false
				thinkingFlagChanged = false
			})

			writeModelPreference(t, tc.preference)
			if tc.customModels != nil {
				viper.Set("customModels", tc.customModels)
			}
			if tc.providerURL != "" {
				viper.Set("provider-url", tc.providerURL)
			}
			modelFlagChanged = false
			thinkingFlagChanged = false

			restorePersistedPreferences()

			if got := viper.GetString("model"); got != tc.wantModel {
				t.Fatalf("model = %q, want %q", got, tc.wantModel)
			}
		})
	}
}
