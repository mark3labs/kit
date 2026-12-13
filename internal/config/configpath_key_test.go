package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
)

// TestConfigPathForKey checks the per-key base directory registry: keys with
// a recorded file resolve to it, other keys fall back to the process-wide
// path, and SetConfigPath clears the per-key entries.
func TestConfigPathForKey(t *testing.T) {
	t.Cleanup(func() { SetConfigPath("") })

	SetConfigPath("/home/user/.kit.yml")
	SetConfigPathForKey("theme", "/proj/.kit.yml")

	if got := ConfigPathForKey("theme"); got != "/proj/.kit.yml" {
		t.Errorf("ConfigPathForKey(theme) = %q, want /proj/.kit.yml", got)
	}
	// Keys are matched case-insensitively, like Viper keys.
	if got := ConfigPathForKey("Theme"); got != "/proj/.kit.yml" {
		t.Errorf("ConfigPathForKey(Theme) = %q, want /proj/.kit.yml", got)
	}
	if got := ConfigPathForKey("model"); got != "/home/user/.kit.yml" {
		t.Errorf("ConfigPathForKey(model) = %q, want fallback /home/user/.kit.yml", got)
	}

	// SetConfigPath resets the per-key registry.
	SetConfigPath("/other/.kit.yml")
	if got := ConfigPathForKey("theme"); got != "/other/.kit.yml" {
		t.Errorf("after SetConfigPath: ConfigPathForKey(theme) = %q, want /other/.kit.yml", got)
	}
}

// TestFilepathOr_KeyScopedBaseDirectory checks that FilepathOr resolves a
// relative path against the file that set the key, not the process-wide
// config path. This is what keeps a theme declared in ~/.kit.yml working
// after the project and global configs are merged.
func TestFilepathOr_KeyScopedBaseDirectory(t *testing.T) {
	t.Cleanup(func() {
		SetConfigPath("")
		viper.Set("scoped-theme", nil)
		viper.Set("global-theme", nil)
	})

	dir := t.TempDir()
	other := t.TempDir()

	if err := os.WriteFile(filepath.Join(dir, "theme.json"), []byte(`{"a":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "other.json"), []byte(`{"a":2}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// The process-wide path points at "other"; the scoped key points at dir.
	SetConfigPath(filepath.Join(other, ".kit.yml"))
	SetConfigPathForKey("scoped-theme", filepath.Join(dir, ".kit.yml"))

	viper.Set("scoped-theme", "./theme.json")
	var scoped map[string]any
	if err := FilepathOr("scoped-theme", &scoped); err != nil {
		t.Fatal(err)
	}
	if scoped["a"] != float64(1) {
		t.Errorf("scoped-theme loaded %v; want the file from the key's own directory (a=1)", scoped)
	}

	// A key without a recorded file still resolves against the
	// process-wide path.
	viper.Set("global-theme", "./other.json")
	var glob map[string]any
	if err := FilepathOr("global-theme", &glob); err != nil {
		t.Fatal(err)
	}
	if glob["a"] != float64(2) {
		t.Errorf("global-theme loaded %v; want the file from the process-wide path (a=2)", glob)
	}
}
