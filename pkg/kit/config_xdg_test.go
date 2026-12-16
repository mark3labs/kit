package kit

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mark3labs/kit/internal/config"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

func writeXDGConfig(t *testing.T, dir, ext, content string) string {
	t.Helper()
	dir = filepath.Join(dir, "kit")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "kit."+ext)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestXDGDiscovery(t *testing.T) {
	for _, location := range []string{"explicit", "empty", "unset"} {
		for _, ext := range configExts {
			t.Run(location+"/"+ext, func(t *testing.T) {
				home := isolateHome(t)
				root := filepath.Join(home, ".config")
				switch location {
				case "explicit":
					root = t.TempDir()
					// A configured root replaces the fallback search.
					writeXDGConfig(t, filepath.Join(home, ".config"), "json", "invalid")
					t.Setenv("XDG_CONFIG_HOME", root)
				case "empty":
					t.Setenv("XDG_CONFIG_HOME", "")
				case "unset":
					if err := os.Unsetenv("XDG_CONFIG_HOME"); err != nil {
						t.Fatal(err)
					}
				}
				content := "model: xdg/model\n"
				if ext == "json" {
					content = `{"model":"xdg/model"}`
				}
				path := writeXDGConfig(t, root, ext, content)
				v := initConfigIsolated(t)
				if got := v.GetString("model"); got != "xdg/model" {
					t.Fatalf("model = %q", got)
				}
				if got := config.GetConfigPath(); got != path {
					t.Fatalf("path = %q; want %q", got, path)
				}
			})
		}
	}
}

func TestXDGExtensionOrder(t *testing.T) {
	isolateHome(t)
	root := os.Getenv("XDG_CONFIG_HOME")
	paths := []string{
		writeXDGConfig(t, root, "json", `{"model":"json"}`),
		writeXDGConfig(t, root, "yaml", "model: yaml\n"),
		writeXDGConfig(t, root, "yml", "model: yml\n"),
	}
	for i, want := range []string{"json", "yaml", "yml"} {
		if got := initConfigIsolated(t).GetString("model"); got != want {
			t.Fatalf("model = %q; want %q", got, want)
		}
		if err := os.Remove(paths[i]); err != nil {
			t.Fatal(err)
		}
		// Directories named like config files are not selected.
		if err := os.Mkdir(paths[i], 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := findConfigFileWithBase(filepath.Join(root, "kit"), "kit", true); err != nil || got != "" {
		t.Fatalf("selected directory %q, error %v", got, err)
	}
}

func TestXDGThreeLayers(t *testing.T) {
	home := isolateHome(t)
	homePath := writeConfigFile(t, home, `model: home/model
system-prompt: ./home.yml
stop-sequences: [home]
customModels:
  shared:
    name: home
    limit: {context: 4096, output: 100}
mcpServers:
  shared: {transport: stdio, command: home-server}
  home-only: {type: local, command: [true]}
`)
	t.Setenv("XDG_TEST_VALUE", "xdg/model")
	xdgPath := writeXDGConfig(t, os.Getenv("XDG_CONFIG_HOME"), "yaml", `MODEL: ${env://XDG_TEST_VALUE}
theme: ./theme.yml
stop-sequences: [xdg]
customModels:
  SHARED:
    NAME: xdg
    limit: {output: 200}
mcpServers:
  shared: {type: remote, url: https://example.com/mcp}
  project-shared: {transport: stdio, command: xdg-server}
`)
	projPath := writeConfigFile(t, mustWorkingDir(t), `model: project/model
customModels:
  shared:
    limit: {output: 300}
mcpServers:
  project-shared: {type: remote, url: https://project.example/mcp}
`)
	v := initConfigIsolated(t)
	for key, want := range map[string]string{
		"model": "project/model", "customModels.shared.name": "xdg",
		"mcpServers.shared.type": "remote", "mcpServers.project-shared.type": "remote",
	} {
		if got := v.GetString(key); got != want {
			t.Errorf("%s = %q; want %q", key, got, want)
		}
	}
	for _, key := range []string{"mcpServers.shared.command", "mcpServers.shared.transport", "mcpServers.project-shared.command", "mcpServers.project-shared.transport"} {
		if v.IsSet(key) {
			t.Errorf("inherited unsafe field %s", key)
		}
	}
	if !v.IsSet("mcpServers.home-only") {
		t.Error("lost home-only server")
	}
	if v.GetInt("customModels.shared.limit.context") != 4096 || v.GetInt("customModels.shared.limit.output") != 300 {
		t.Error("nested merge failed")
	}
	if got := v.GetStringSlice("stop-sequences"); !reflect.DeepEqual(got, []string{"xdg"}) {
		t.Errorf("list = %v", got)
	}
	for key, want := range map[string]string{"system-prompt": homePath, "theme": xdgPath, "model": projPath, "unset": projPath} {
		if got := config.ConfigPathForKey(key); got != want {
			t.Errorf("base(%s) = %q; want %q", key, got, want)
		}
	}
	// Verify a relative XDG value is read from the XDG directory.
	if err := os.WriteFile(filepath.Join(filepath.Dir(xdgPath), "theme.yml"), []byte("name: xdg-theme\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("theme", v.GetString("theme"))
	var theme map[string]any
	if err := config.FilepathOr("theme", &theme); err != nil {
		t.Fatal(err)
	}
	if theme["name"] != "xdg-theme" {
		t.Fatalf("theme = %v", theme)
	}
	t.Setenv("KIT_MODEL", "env/model")
	if v.GetString("model") != "env/model" {
		t.Error("environment did not override files")
	}
	flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
	flags.String("model", "", "")
	if err := v.BindPFlag("model", flags.Lookup("model")); err != nil {
		t.Fatal(err)
	}
	if err := flags.Set("model", "flag/model"); err != nil {
		t.Fatal(err)
	}
	if v.GetString("model") != "flag/model" {
		t.Error("changed flag did not override environment")
	}
	// HOME as cwd must not promote the legacy file over XDG.
	t.Setenv("KIT_MODEL", "")
	t.Chdir(home)
	v = initConfigIsolated(t)
	if v.GetString("model") != "xdg/model" {
		t.Error("home file promoted over XDG")
	}
}

func mustWorkingDir(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestXDGBoundaries(t *testing.T) {
	home := isolateHome(t)
	writeConfigFile(t, home, "temperature: 0.123\n")
	writeXDGConfig(t, os.Getenv("XDG_CONFIG_HOME"), "yml", "model: xdg/model\n")
	writeConfigFile(t, mustWorkingDir(t), "invalid: [")
	v := viper.New()
	if err := initConfig(v, "", false, true, false); err != nil {
		t.Fatal(err)
	}
	if v.GetString("model") != "xdg/model" || v.GetFloat64("temperature") != 0.123 {
		t.Fatal("bare did not load both globals")
	}
	// Explicit config ignores even malformed global and project files.
	writeXDGConfig(t, os.Getenv("XDG_CONFIG_HOME"), "yml", "invalid: [")
	if err := os.Remove(filepath.Join(home, ".kit.yml")); err != nil {
		t.Fatal(err)
	}
	explicit := writeConfigFile(t, t.TempDir(), "model: explicit/model\n")
	v = viper.New()
	if err := initConfig(v, explicit, false, false, true); err != nil {
		t.Fatal(err)
	}
	if v.GetString("model") != "explicit/model" {
		t.Fatal("explicit config not exclusive")
	}
	if _, err := os.Stat(filepath.Join(home, ".kit.yml")); !os.IsNotExist(err) {
		t.Fatalf("legacy template created: %v", err)
	}
}

func TestXDGBrokenLayer(t *testing.T) {
	for _, content := range []string{"invalid: [", "model: ${env://XDG_MISSING_TEST_VALUE}"} {
		for _, merged := range []bool{false, true} {
			t.Run(content+"/"+map[bool]string{false: "single", true: "merged"}[merged], func(t *testing.T) {
				home := isolateHome(t)
				t.Setenv("XDG_MISSING_TEST_VALUE", "")
				if err := os.Unsetenv("XDG_MISSING_TEST_VALUE"); err != nil {
					t.Fatal(err)
				}
				writeXDGConfig(t, os.Getenv("XDG_CONFIG_HOME"), "yml", content)
				if merged {
					writeConfigFile(t, home, "model: home/model\n")
					writeConfigFile(t, mustWorkingDir(t), "model: project/model\n")
				}
				if err := initConfig(viper.New(), "", false, false, false); err == nil {
					t.Fatal("broken XDG layer silently ignored")
				}
			})
		}
	}
}

// A symlink loop produces a deterministic Stat error even when tests run as
// root, unlike a permissions fixture. It must not trigger template creation.
func TestXDGDiscoveryError(t *testing.T) {
	home := isolateHome(t)
	dir := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "kit")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "kit.json")
	if err := os.Symlink("kit.json", path); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := initConfig(viper.New(), "", false, false, true); err == nil {
		t.Fatal("filesystem error treated as missing XDG config")
	}
	if _, err := os.Stat(filepath.Join(home, ".kit.yml")); !os.IsNotExist(err) {
		t.Fatalf("legacy template created after discovery error: %v", err)
	}
}

func TestLegacyDiscoverySkipsStatErrors(t *testing.T) {
	home := isolateHome(t)
	want := writeConfigFile(t, home, "model: legacy/model\n")
	if err := os.Symlink(".kit.json", filepath.Join(home, ".kit.json")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if got := findConfigFile(home); got != want {
		t.Fatalf("legacy config = %q; want %q", got, want)
	}
	if got := initConfigIsolated(t).GetString("model"); got != "legacy/model" {
		t.Fatalf("model = %q; want legacy/model", got)
	}
}

func TestXDGCLIAndSDK(t *testing.T) {
	home := isolateHome(t)
	path := writeXDGConfig(t, os.Getenv("XDG_CONFIG_HOME"), "yml", "temperature: 0.234\n")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	k := newHomeTestKit(t)
	if k.v.GetFloat64("temperature") != 0.234 {
		t.Fatal("SDK did not read XDG")
	}
	t.Cleanup(viper.Reset)
	if err := InitConfigWithOptions(ConfigInitOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".kit.yml")); !os.IsNotExist(err) {
		t.Fatalf("redundant template created: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(original) {
		t.Fatal("XDG file overwritten")
	}
}
