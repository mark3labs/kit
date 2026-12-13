package kit

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
)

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

	writeConfigFile(t, home, "model: home/model\nmax-steps: 3\n")
	v := initConfigIsolated(t)
	if got := v.GetString("model"); got != "home/model" {
		t.Errorf("model = %q; want home/model", got)
	}
	if got := v.GetInt("max-steps"); got != 3 {
		t.Errorf("max-steps = %d; want 3", got)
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
