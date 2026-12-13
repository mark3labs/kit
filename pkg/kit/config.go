package kit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/mark3labs/kit/internal/config"

	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"
)

// defaultSystemPrompt is the built-in system prompt used when no custom
// prompt is configured. It describes the available core tools and provides
// usage guidelines.
//
// NOTE: Keep this in sync with the CLI default in cmd/root.go (search for
// defaultSystemPrompt or system-prompt flag default). Changes here should
// generally be reflected there, and vice versa.
const defaultSystemPrompt = `You are an expert coding assistant operating inside kit, a coding agent harness. You help users by reading files, executing commands, editing code, and writing new files.

Available tools:
- read: Read file or directory contents (supports pagination via offset/limit)
- write: Create or overwrite files
- edit: Make surgical edits to files (find exact text and replace)
- shell: Execute commands through the configured shell (bash by default), with timeout support
- grep: Search file contents using regex patterns (respects .gitignore)
- find: Search for files by glob pattern (respects .gitignore)
- ls: List directory contents

In addition to the tools above, you may have access to other custom tools from MCP servers and extensions.

Guidelines:
- Prefer grep/find/ls tools over shell for file exploration (faster, respects .gitignore)
- Use read to examine files before editing
- Use edit for precise changes (old text must match exactly, including whitespace)
- Use write only for new files or complete rewrites
- When summarizing your actions, output plain text directly - do NOT use cat or the shell tool to display what you did
- Be concise in your responses
- Show file paths clearly when working with files`

// sdkDefaultMaxTokens is the last-resort ceiling applied when the SDK caller
// has not configured max-tokens via Options, env, config, or a per-model
// default. It matches the CLI's --max-tokens cobra default so SDK and CLI
// callers see the same base value before per-model right-sizing runs.
// It is intentionally applied on the *models.ProviderConfig struct
// (not via viper) so that viper.IsSet("max-tokens") remains false and the
// right-sizing + per-model-default paths continue to work.
const sdkDefaultMaxTokens = 8192

// setSDKDefaults registers viper defaults that match the CLI's cobra flag
// defaults for keys where SetDefault does not interfere with downstream
// viper.IsSet() checks.
//
// Keys that participate in "explicit vs unset" precedence downstream —
// max-tokens, temperature, top-p, top-k, frequency-penalty, presence-penalty,
// thinking-level, num-gpu-layers, main-gpu — are deliberately NOT registered
// here. viper.SetDefault causes viper.IsSet() to return true, which would
// suppress per-model defaults (ApplyModelSettings) and automatic right-sizing
// (rightSizeMaxTokens) for every SDK-created Kit. Those defaults are instead
// applied:
//
//   - max-tokens: as a last-resort struct-level floor (sdkDefaultMaxTokens)
//     in kit.New() after BuildProviderConfig returns, when the resolved
//     value is still zero.
//   - thinking-level: handled implicitly by models.ParseThinkingLevel("")
//     which returns models.ThinkingOff.
//   - sampling params (temperature, top-p, top-k, frequency/presence-penalty):
//     left as nil pointers so provider libraries apply their own defaults.
//   - Ollama GPU options (num-gpu-layers, main-gpu): left as nil pointers so
//     Ollama chooses the GPU placement.
func setSDKDefaults(v *viper.Viper) {
	v.SetDefault("model", "anthropic/claude-sonnet-5-5")
	v.SetDefault("system-prompt", defaultSystemPrompt)
	v.SetDefault("stream", true)
	v.SetDefault("max-subagents", 10)
	v.SetDefault("max-nested-subagents", 3)
}

// InitConfig initializes the process-global configuration store.
// It searches for config files in standard locations and loads them with
// environment variable substitution.
//
// configFile: explicit config file path (empty = search defaults).
// debug: if true, print warnings about missing configs to stderr.
//
// This wraps [initConfig] using the process-global store and is retained for
// the CLI, which binds its flags to that global store.
func InitConfig(configFile string, debug bool) error {
	return initConfig(viper.GetViper(), configFile, debug, false, true)
}

// ConfigInitOptions controls configuration discovery for
// [InitConfigWithOptions].
type ConfigInitOptions struct {
	// ConfigFile is an explicit config file path. Empty means search the
	// default locations (working directory, then home directory).
	ConfigFile string

	// Debug prints warnings about missing configs to stderr.
	Debug bool

	// Bare skips config discovery in the current working directory, so a
	// project-local .kit.yml cannot contribute settings — most importantly
	// mcpServers, which spawn processes, and system-prompt. The home
	// directory config is still loaded, as are KIT_* environment overrides.
	// An explicit ConfigFile is always honoured.
	Bare bool
}

// InitConfigWithOptions initializes the process-global configuration store
// with explicit control over discovery. Use it instead of [InitConfig]
// when project-local configuration must be ignored.
func InitConfigWithOptions(opts ConfigInitOptions) error {
	return initConfig(viper.GetViper(), opts.ConfigFile, opts.Debug, opts.Bare, true)
}

// bindEnv registers the KIT_* environment overrides on v. It is separate from
// initConfig so that a store which skips config-file discovery
// (Options.SkipConfig) still honours KIT_* variables. Hyphenated config keys
// (e.g. "max-tokens") map to underscored env var names (e.g.
// KIT_MAX_TOKENS); without the replacer AutomaticEnv looks for
// KIT_MAX-TOKENS and silently misses valid overrides. Precedence is resolved
// at read time, so calling this before ReadConfig is fine. It is idempotent.
func bindEnv(v *viper.Viper) {
	v.SetEnvPrefix("KIT")
	v.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
	v.AutomaticEnv()
}

// initConfig loads configuration into the supplied per-instance store. When v
// is nil the process-global store is used. When bare is true the working
// directory is excluded from the config search path. When createDefault is
// true and no config file exists, a commented template is written to
// ~/.kit.yml; only the CLI entry points set it, so embedding the SDK never
// writes to the user's home directory.
func initConfig(v *viper.Viper, configFile string, debug, bare, createDefault bool) error {
	if v == nil {
		v = viper.GetViper()
	}

	// Configure KIT_* environment overrides unconditionally, before any file
	// is loaded, so that an explicit config file does not disable env support.
	bindEnv(v)

	if configFile != "" {
		return loadConfigWithEnvSubstitution(v, configFile)
	}

	// Give first-time CLI users a template to edit (create default if none found).
	if createDefault {
		if err := config.EnsureConfigExists(); err != nil {
			if debug {
				fmt.Fprintf(os.Stderr, "Warning: Could not create default config file: %v\n", err)
			}
		}
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("error finding home directory: %w", err)
	}

	// Current directory has higher priority than home directory. Bare mode
	// drops the working directory entirely so an unfamiliar project cannot
	// inject settings simply because Kit was started inside it.
	//
	// Viper's ReadInConfig loads only the FIRST file it finds. A project
	// .kit.yml therefore used to hide the home .kit.yml completely: every
	// key in the home file (customModels, mcpServers, model, ...) was lost.
	// When both files exist we now load and deep-merge them instead, with
	// the project file winning per key.
	projectPath := ""
	if !bare {
		projectPath = findConfigFile(".")
	}
	homePath := findConfigFile(home)
	if projectPath != "" && sameFile(projectPath, homePath) {
		// Started inside the home directory: one file, no merge.
		homePath, projectPath = projectPath, ""
	}

	if projectPath != "" && homePath != "" {
		if err := mergeConfigFiles(v, homePath, projectPath); err != nil {
			return err
		}
		return nil
	}

	loadedPath := projectPath
	if loadedPath == "" {
		loadedPath = homePath
	}
	if loadedPath == "" {
		if debug {
			fmt.Fprintf(os.Stderr, "No config file found in current directory or home directory\n")
		}
		return nil
	}
	return loadConfigWithEnvSubstitution(v, loadedPath)
}

// configExts lists the config file extensions findConfigFile probes, in the
// same priority order viper uses (json before yaml). loadConfigWith-
// Substitution decodes only JSON and YAML, so other extensions viper
// supports are not probed here.
var configExts = []string{"json", "yaml", "yml"}

// findConfigFile returns the absolute path of the first existing
// .kit.{json,yaml,yml} file in dir, or "" when the directory holds none.
func findConfigFile(dir string) string {
	for _, ext := range configExts {
		p := filepath.Join(dir, ".kit."+ext)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			if abs, err := filepath.Abs(p); err == nil {
				return abs
			}
			return p
		}
	}
	return ""
}

// sameFile reports whether two config paths point at the same file.
func sameFile(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	absA, err := filepath.Abs(a)
	if err != nil {
		return false
	}
	absB, err := filepath.Abs(b)
	if err != nil {
		return false
	}
	return filepath.Clean(absA) == filepath.Clean(absB)
}

// mergeConfigFiles loads both config files into v and deep-merges them.
// overlay (the project file) wins per key: nested maps merge recursively,
// every other value (scalars, lists) is replaced whole. Environment
// substitution runs on each file before the merge. KIT_* env overrides keep
// working because the merged document goes through v.ReadConfig, and env
// variables still win over file values at read time.
func mergeConfigFiles(v *viper.Viper, base, overlay string) error {
	baseMap, err := parseConfigFileMap(base)
	if err != nil {
		return err
	}
	overlayMap, err := parseConfigFileMap(overlay)
	if err != nil {
		return err
	}

	// Viper lowercases every key when it reads a config. Lowercase both
	// maps before the merge so key matching is deterministic when the two
	// files spell the same key differently (e.g. "baseUrl" vs "baseurl").
	data, err := yaml.Marshal(deepMergeMaps(insensitiviseMap(baseMap), insensitiviseMap(overlayMap)))
	if err != nil {
		return fmt.Errorf("error merging config files: %w", err)
	}

	// Record the base directory per top-level key: a value inherited from
	// the home file keeps resolving relative paths against the home
	// directory, while a project value resolves against the project
	// directory. SetConfigPath(overlay) is the fallback for keys with no
	// recorded file and resets stale per-key entries.
	config.SetConfigPath(overlay)
	for k := range baseMap {
		config.SetConfigPathForKey(k, base)
	}
	for k := range overlayMap {
		config.SetConfigPathForKey(k, overlay)
	}

	v.SetConfigType("yaml")
	if err := v.ReadConfig(bytes.NewReader(data)); err != nil {
		return fmt.Errorf("error merging config files: %w", err)
	}
	return nil
}

// parseConfigFileMap reads one config file, expands ${ENV_VAR} references,
// and decodes it into a generic map. A failed substitution returns an error
// whose text callers can identify (see initConfig's history).
func parseConfigFileMap(path string) (map[string]any, error) {
	rawContent, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	substituter := &config.EnvSubstituter{}
	processedContent, err := substituter.SubstituteEnvVars(string(rawContent))
	if err != nil {
		return nil, fmt.Errorf("environment variable substitution failed: %w", err)
	}

	var out map[string]any
	if strings.HasSuffix(path, ".json") {
		err = json.Unmarshal([]byte(processedContent), &out)
	} else {
		err = yaml.Unmarshal([]byte(processedContent), &out)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to parse config file '%s': %w", path, err)
	}
	return out, nil
}

// deepMergeMaps merges overlay into base. Keys present in both merge
// recursively when both values are maps; every other value from overlay
// replaces the base value. Neither input is modified.
func deepMergeMaps(base, overlay map[string]any) map[string]any {
	if base == nil {
		return overlay
	}
	if overlay == nil {
		return base
	}
	out := make(map[string]any, len(base)+len(overlay))
	maps.Copy(out, base)
	for k, ov := range overlay {
		// Entries under an atomic key are units: a same-named entry from
		// the overlay replaces the base entry whole instead of merging
		// field by field.
		if isAtomicMergeKey(k) {
			if bm, ok := out[k].(map[string]any); ok {
				if om, ok := ov.(map[string]any); ok {
					out[k] = replaceEntries(bm, om)
					continue
				}
			}
		}
		if bm, ok := out[k].(map[string]any); ok {
			if om, ok := ov.(map[string]any); ok {
				out[k] = deepMergeMaps(bm, om)
				continue
			}
		}
		out[k] = ov
	}
	return out
}

// atomicMergeKeys lists top-level map keys whose entries are units. A
// same-named entry present in both config files is replaced wholesale by the
// overlay's entry instead of merging field by field. Merging MCP server
// definitions field by field can produce an invalid mix: a home legacy
// "transport: stdio" field surviving on a project "type: remote" entry makes
// GetTransportType pick stdio, so the project's remote server would spawn the
// home command as a local process.
var atomicMergeKeys = []string{"mcpServers"}

// isAtomicMergeKey reports whether key names an atomic-entry map. Keys are
// matched case-insensitively, like Viper keys.
func isAtomicMergeKey(key string) bool {
	for _, k := range atomicMergeKeys {
		if strings.EqualFold(key, k) {
			return true
		}
	}
	return false
}

// replaceEntries returns a copy of base where every overlay entry replaces
// the same-named base entry whole.
func replaceEntries(base, overlay map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(overlay))
	maps.Copy(out, base)
	maps.Copy(out, overlay)
	return out
}

// insensitiviseMap returns a copy of m with every key lowercased, recursing
// into nested maps and slices. This mirrors what viper does when it reads a
// config file, so the merge can match keys the same way viper will see them.
func insensitiviseMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, val := range m {
		var lower any
		switch tv := val.(type) {
		case map[string]any:
			lower = insensitiviseMap(tv)
		case []any:
			lower = insensitiviseSlice(tv)
		default:
			lower = val
		}
		out[strings.ToLower(k)] = lower
	}
	return out
}

// insensitiviseSlice lowercases keys in every map inside a slice.
func insensitiviseSlice(s []any) []any {
	out := make([]any, len(s))
	for i, val := range s {
		if m, ok := val.(map[string]any); ok {
			out[i] = insensitiviseMap(m)
			continue
		}
		out[i] = val
	}
	return out
}

// loadConfigWithEnvSubstitution loads a config file with ${ENV_VAR} expansion
// into the supplied per-instance store (or the global store when v is nil).
func loadConfigWithEnvSubstitution(v *viper.Viper, configPath string) error {
	if v == nil {
		v = viper.GetViper()
	}
	rawContent, err := os.ReadFile(configPath)
	if err != nil {
		return fmt.Errorf("failed to read config file: %w", err)
	}

	substituter := &config.EnvSubstituter{}
	processedContent, err := substituter.SubstituteEnvVars(string(rawContent))
	if err != nil {
		return fmt.Errorf("config env substitution failed: %w", err)
	}

	configType := "yaml"
	if strings.HasSuffix(configPath, ".json") {
		configType = "json"
	}

	config.SetConfigPath(configPath)
	v.SetConfigType(configType)
	return v.ReadConfig(strings.NewReader(processedContent))
}
