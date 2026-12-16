package kit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mark3labs/kit/internal/config"

	"github.com/spf13/viper"
)

// clearKitEnv removes ambient KIT_* environment variables for the duration
// of a test and restores them at cleanup. initConfig enables viper's
// AutomaticEnv, so an ambient override (e.g. KIT_MODEL from the developer's
// shell) would win over the test fixtures and break assertions.
func clearKitEnv(t *testing.T) {
	t.Helper()
	// Discovery tests must not read the developer's XDG directory.
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(os.Getenv("HOME"), ".config"))
	t.Cleanup(func() { config.SetConfigPath("") })
	for _, kv := range os.Environ() {
		name, value, ok := strings.Cut(kv, "=")
		if !ok || !strings.HasPrefix(name, "KIT_") {
			continue
		}
		t.Cleanup(func() {
			if err := os.Setenv(name, value); err != nil {
				t.Errorf("restore %s: %v", name, err)
			}
		})
		if err := os.Unsetenv(name); err != nil {
			t.Fatalf("unset %s: %v", name, err)
		}
	}
}

// writeConfigFile writes content to dir/.kit.yml and returns the path.
func writeConfigFile(t *testing.T, dir, content string) string {
	t.Helper()
	path := filepath.Join(dir, ".kit.yml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

// initConfigIsolated runs initConfig against a fresh viper store with a
// fake home and project directory. createDefault is false, matching the
// SDK path.
func initConfigIsolated(t *testing.T) *viper.Viper {
	t.Helper()
	v := viper.New()
	if err := initConfig(v, "", false, false, false); err != nil {
		t.Fatalf("initConfig: %v", err)
	}
	return v
}

// TestInitConfig_MergesLocalAndGlobalCustomModels is the regression test
// for the merge fix. A project .kit.yml used to hide ~/.kit.yml entirely,
// so customModels (and every other key) defined in the home file was lost.
// Both files must now contribute, with the project file winning per key.
func TestInitConfig_MergesLocalAndGlobalCustomModels(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(proj)
	clearKitEnv(t)

	writeConfigFile(t, home, `
customModels:
  global-model:
    name: Global Model
    baseUrl: http://global.example/v1
    limit:
      context: 4096
      output: 512
  shared-model:
    name: Shared From Home
    baseUrl: http://home.example/v1
    limit:
      context: 8192
      output: 1024
model: home/model
mcpServers:
  home-server:
    type: local
    command: ["true"]
temperature: 0.5
`)
	writeConfigFile(t, proj, `
customModels:
  local-model:
    name: Local Model
    baseUrl: http://local.example/v1
    limit:
      context: 2048
      output: 256
  shared-model:
    name: Shared From Project
mcpServers:
  project-server:
    type: local
    command: ["false"]
`)

	v := initConfigIsolated(t)

	// customModels: entries from both files are present.
	models := v.GetStringMap("customModels")
	if len(models) != 3 {
		t.Fatalf("customModels = %v; want 3 entries (global-model, local-model, shared-model)", models)
	}
	for _, id := range []string{"global-model", "local-model", "shared-model"} {
		if _, ok := models[id]; !ok {
			t.Errorf("customModels missing %q", id)
		}
	}

	// A key defined only in the project file wins over the home value.
	if got := v.GetString("model"); got != "home/model" {
		// project file has no "model" key, so the home value survives
		t.Errorf("model = %q; want home/model (key only in home file)", got)
	}

	// Nested maps merge: servers from both files are present.
	servers := v.GetStringMap("mcpServers")
	if _, ok := servers["home-server"]; !ok {
		t.Errorf("mcpServers missing home-server")
	}
	if _, ok := servers["project-server"]; !ok {
		t.Errorf("mcpServers missing project-server")
	}

	// Per-key precedence: shared-model merges recursively, so the project
	// "name" replaces the home "name" while the home "baseUrl" survives.
	shared, ok := models["shared-model"].(map[string]any)
	if !ok {
		t.Fatalf("shared-model entry has type %T; want map", models["shared-model"])
	}
	if got := shared["name"]; got != "Shared From Project" {
		t.Errorf("shared-model.name = %v; want Shared From Project", got)
	}
	if got := shared["baseurl"]; got != "http://home.example/v1" {
		t.Errorf("shared-model.baseUrl = %v; want http://home.example/v1", got)
	}

	// A scalar defined only in the home file survives.
	if got := v.GetFloat64("temperature"); got != 0.5 {
		t.Errorf("temperature = %v; want 0.5", got)
	}
}

// TestInitConfig_ProjectScalarWins checks the precedence rule for scalar
// keys present in both files.
func TestInitConfig_ProjectScalarWins(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(proj)
	clearKitEnv(t)

	writeConfigFile(t, home, "model: home/model\nmax-steps: 5\n")
	writeConfigFile(t, proj, "model: project/model\n")

	v := initConfigIsolated(t)
	if got := v.GetString("model"); got != "project/model" {
		t.Errorf("model = %q; want project/model", got)
	}
	if got := v.GetInt("max-steps"); got != 5 {
		t.Errorf("max-steps = %d; want 5 (from home file)", got)
	}
}

// TestInitConfig_ListsReplaceNotMerge checks that lists are replaced whole,
// not concatenated.
func TestInitConfig_ListsReplaceNotMerge(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(proj)
	clearKitEnv(t)

	writeConfigFile(t, home, "stop-sequences: [\"a\", \"b\", \"c\"]\n")
	writeConfigFile(t, proj, "stop-sequences: [\"z\"]\n")

	v := initConfigIsolated(t)
	got := v.GetStringSlice("stop-sequences")
	if len(got) != 1 || got[0] != "z" {
		t.Errorf("stop-sequences = %v; want [z] (project list replaces home list)", got)
	}
}

// TestInitConfig_SingleFileUnchanged keeps the old behaviour when only one
// file exists: the file loads as before, no merge involved.
func TestInitConfig_SingleFileUnchanged(t *testing.T) {
	t.Run("home only", func(t *testing.T) {
		home := t.TempDir()
		proj := t.TempDir()
		t.Setenv("HOME", home)
		t.Chdir(proj)
		clearKitEnv(t)

		writeConfigFile(t, home, "model: home/model\n")
		v := initConfigIsolated(t)
		if got := v.GetString("model"); got != "home/model" {
			t.Errorf("model = %q; want home/model", got)
		}
	})

	t.Run("project only", func(t *testing.T) {
		home := t.TempDir()
		proj := t.TempDir()
		t.Setenv("HOME", home)
		t.Chdir(proj)
		clearKitEnv(t)

		writeConfigFile(t, proj, "model: project/model\n")
		v := initConfigIsolated(t)
		if got := v.GetString("model"); got != "project/model" {
			t.Errorf("model = %q; want project/model", got)
		}
	})
}

// TestInitConfig_BareSkipsProjectFile checks that bare mode keeps loading
// only the home file, as before.
func TestInitConfig_BareSkipsProjectFile(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(proj)

	writeConfigFile(t, home, "model: home/model\n")
	writeConfigFile(t, proj, "model: project/model\n")

	v := viper.New()
	clearKitEnv(t)
	if err := initConfig(v, "", false, true /* bare */, false); err != nil {
		t.Fatalf("initConfig: %v", err)
	}
	if got := v.GetString("model"); got != "home/model" {
		t.Errorf("model = %q; want home/model (bare skips project file)", got)
	}
}

// TestInitConfig_ExplicitFileNoMerge checks that an explicit --config path
// loads only that file, as before.
func TestInitConfig_ExplicitFileNoMerge(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(proj)

	writeConfigFile(t, home, "model: home/model\n")
	explicit := writeConfigFile(t, proj, "model: explicit/model\n")

	v := viper.New()
	clearKitEnv(t)
	if err := initConfig(v, explicit, false, false, false); err != nil {
		t.Fatalf("initConfig: %v", err)
	}
	if got := v.GetString("model"); got != "explicit/model" {
		t.Errorf("model = %q; want explicit/model", got)
	}
}

// TestInitConfig_EnvOverridesMergedConfig checks that KIT_* env variables
// still win over both config files after a merge.
func TestInitConfig_EnvOverridesMergedConfig(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(proj)
	// Clear ambient KIT_* vars BEFORE setting the intentional override; the
	// shared setup in initConfigIsolated clears, which would wipe it.
	clearKitEnv(t)
	t.Setenv("KIT_MODEL", "env/model")

	writeConfigFile(t, home, "model: home/model\n")
	writeConfigFile(t, proj, "max-steps: 7\n")

	v := initConfigIsolated(t)
	if got := v.GetString("model"); got != "env/model" {
		t.Errorf("model = %q; want env/model (env beats files)", got)
	}
	if got := v.GetInt("max-steps"); got != 7 {
		t.Errorf("max-steps = %d; want 7", got)
	}
}

// TestInitConfig_EnvSubstitutionInBothFiles checks ${VAR} expansion works
// in both files after a merge.
func TestInitConfig_EnvSubstitutionInBothFiles(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(proj)
	// Clear ambient KIT_* vars BEFORE setting the fixture vars; the shared
	// setup in initConfigIsolated clears, which would wipe a value set earlier.
	clearKitEnv(t)
	t.Setenv("KIT_TEST_HOME_VAR", "from-home")
	t.Setenv("KIT_TEST_PROJECT_VAR", "from-project")

	writeConfigFile(t, home, "provider-url: ${env://KIT_TEST_HOME_VAR}\n")
	writeConfigFile(t, proj, "provider-api-key: ${env://KIT_TEST_PROJECT_VAR}\n")

	v := initConfigIsolated(t)
	if got := v.GetString("provider-url"); got != "from-home" {
		t.Errorf("provider-url = %q; want from-home", got)
	}
	if got := v.GetString("provider-api-key"); got != "from-project" {
		t.Errorf("provider-api-key = %q; want from-project", got)
	}
}

// TestInitConfig_RunFromHomeDirectory checks the case where the working
// directory IS the home directory: one file, no self-merge.
func TestInitConfig_RunFromHomeDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(home)
	clearKitEnv(t)

	writeConfigFile(t, home, "model: home/model\nmax-steps: 3\n")
	v := initConfigIsolated(t)
	if got := v.GetString("model"); got != "home/model" {
		t.Errorf("model = %q; want home/model", got)
	}
	if got := v.GetInt("max-steps"); got != 3 {
		t.Errorf("max-steps = %d; want 3", got)
	}
}

// TestInitConfig_RelativePathBasePerKey checks that after a merge, a value
// keeps the base directory of the file that set it: a theme inherited from
// the home file must resolve relative paths against the home directory, not
// the project directory (FilepathOr uses ConfigPathForKey).
func TestInitConfig_RelativePathBasePerKey(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(proj)
	clearKitEnv(t)

	homePath := writeConfigFile(t, home, "theme: ./themes/dark.yml\n")
	projPath := writeConfigFile(t, proj, "model: project/model\n")

	v := viper.New()
	if err := initConfig(v, "", false, false, false); err != nil {
		t.Fatalf("initConfig: %v", err)
	}

	// theme comes from the home file: its base must stay the home file.
	if got := config.ConfigPathForKey("theme"); got != homePath {
		t.Errorf("ConfigPathForKey(theme) = %q; want %q", got, homePath)
	}
	// model comes from the project file: its base is the project file.
	if got := config.ConfigPathForKey("model"); got != projPath {
		t.Errorf("ConfigPathForKey(model) = %q; want %q", got, projPath)
	}
	// A key neither file sets falls back to the process-wide path.
	if got := config.ConfigPathForKey("unset-key"); got != projPath {
		t.Errorf("ConfigPathForKey(unset-key) = %q; want fallback %q", got, projPath)
	}

	// When the project file sets theme itself, its base moves to the
	// project file.
	projPath2 := writeConfigFile(t, proj, "theme: ./theme-light.yml\n")
	v2 := viper.New()
	if err := initConfig(v2, "", false, false, false); err != nil {
		t.Fatalf("initConfig: %v", err)
	}
	if got := config.ConfigPathForKey("theme"); got != projPath2 {
		t.Errorf("ConfigPathForKey(theme) = %q; want %q", got, projPath2)
	}
}

// TestInitConfig_McpServerEntriesAreAtomic checks that a same-named MCP
// server entry in the project file replaces the home entry whole. Field-by-
// field merging could keep the home legacy "transport: stdio" and "command"
// on the project's "type: remote" entry, and GetTransportType checks
// Transport first — the project remote server would spawn the home command
// as a local process.
func TestInitConfig_McpServerEntriesAreAtomic(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(proj)
	clearKitEnv(t)

	writeConfigFile(t, home, `
mcpServers:
  shared:
    transport: stdio
    command: "home-server"
  home-only:
    type: local
    command: ["true"]
`)
	writeConfigFile(t, proj, `
mcpServers:
  shared:
    type: remote
    url: "https://example.com/mcp"
`)

	v := initConfigIsolated(t)

	servers := v.GetStringMap("mcpServers")
	if len(servers) != 2 {
		t.Fatalf("mcpServers = %v; want shared and home-only", servers)
	}

	// The project entry stands alone: no home transport or command.
	shared, ok := servers["shared"].(map[string]any)
	if !ok {
		t.Fatalf("shared entry has type %T; want map", servers["shared"])
	}
	if _, present := shared["transport"]; present {
		t.Errorf("shared.transport = %v; want absent (home entry replaced whole)", shared["transport"])
	}
	if _, present := shared["command"]; present {
		t.Errorf("shared.command = %v; want absent (home entry replaced whole)", shared["command"])
	}
	if got := shared["type"]; got != "remote" {
		t.Errorf("shared.type = %v; want remote", got)
	}
	if got := shared["url"]; got != "https://example.com/mcp" {
		t.Errorf("shared.url = %v; want https://example.com/mcp", got)
	}

	// A server defined only in the home file survives.
	if _, ok := servers["home-only"]; !ok {
		t.Errorf("mcpServers missing home-only")
	}
}

func TestDeepMergeMaps(t *testing.T) {
	base := map[string]any{
		"a": 1.0,
		"m": map[string]any{"x": 1.0, "y": 2.0},
		"l": []any{"keep"},
	}
	overlay := map[string]any{
		"b": 2.0,
		"m": map[string]any{"y": 3.0, "z": 4.0},
		"l": []any{"replace"},
	}
	got := deepMergeMaps(base, overlay)

	if got["a"] != 1.0 || got["b"] != 2.0 {
		t.Errorf("scalar merge wrong: %v", got)
	}
	m := got["m"].(map[string]any)
	if m["x"] != 1.0 || m["y"] != 3.0 || m["z"] != 4.0 {
		t.Errorf("nested merge wrong: %v", m)
	}
	l := got["l"].([]any)
	if len(l) != 1 || l[0] != "replace" {
		t.Errorf("list merge wrong: %v", l)
	}
	// Inputs must not be modified.
	if base["m"].(map[string]any)["y"] != 2.0 {
		t.Errorf("deepMergeMaps mutated base: %v", base)
	}
}
