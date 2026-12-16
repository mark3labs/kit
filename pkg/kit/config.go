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

// defaultSystemPrompt is the built-in system prompt shared by the CLI and SDK
// when no custom prompt is configured. Tool definitions, not this text,
// describe the capabilities available for a request.
const defaultSystemPrompt = `You are an expert coding assistant operating inside kit, a coding agent harness. You help users with coding tasks.

Available capabilities are described by the tools provided for the current request. Use only those tools and follow their descriptions and schemas. If a necessary capability is unavailable, explain the limitation instead of inventing or repeatedly attempting an unavailable tool call.

Guidelines:
- Prefer dedicated file exploration capabilities when available
- Inspect existing content before changing it
- Prefer precise edits for targeted changes
- Reserve full-file replacement for new files or complete rewrites
- Report results directly in your response rather than through a tool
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
	// default locations (project, XDG global, then legacy home config).
	ConfigFile string

	// Debug prints warnings about missing configs to stderr.
	Debug bool

	// Bare skips config discovery in the current working directory, so a
	// project-local .kit.yml cannot contribute settings — most importantly
	// mcpServers, which spawn processes, and system-prompt. Both XDG and
	// legacy home configs still load, as do KIT_* environment overrides.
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

	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("error finding home directory: %w", err)
	}
	xdgPath, err := findConfigFileWithBase(xdgConfigDir(home), "kit", true)
	if err != nil {
		return err
	}

	// Keep the legacy first-run template, but do not create a redundant
	// global file when the user already has an XDG config.
	if createDefault && xdgPath == "" {
		if err := config.EnsureConfigExists(); err != nil {
			if debug {
				fmt.Fprintf(os.Stderr, "Warning: Could not create default config file: %v\n", err)
			}
		}
	}

	// Sources are ordered from lowest to highest priority. Retain the first
	// occurrence of a path so starting in HOME cannot promote its legacy
	// config above the XDG layer. Bare mode never probes the project.
	candidates := []string{findConfigFile(home), xdgPath}
	if !bare {
		candidates = append(candidates, findConfigFile("."))
	}
	var paths []string
	for _, path := range candidates {
		if path == "" {
			continue
		}
		duplicate := false
		for _, existing := range paths {
			if sameFile(path, existing) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			paths = append(paths, path)
		}
	}

	switch len(paths) {
	case 0:
		if debug {
			fmt.Fprintf(os.Stderr, "No config file found in current, XDG, or home directory\n")
		}
		return nil
	case 1:
		return loadConfigWithEnvSubstitution(v, paths[0])
	default:
		return mergeConfigFiles(v, paths...)
	}
}

// configExts lists the config file extensions findConfigFile probes, in the
// same priority order viper uses (json before yaml). loadConfigWith-
// Substitution decodes only JSON and YAML, so other extensions viper
// supports are not probed here.
var configExts = []string{"json", "yaml", "yml"}

// findConfigFile returns the absolute path of the first existing
// .kit.{json,yaml,yml} file in dir, or "" when the directory holds none.
func findConfigFile(dir string) string {
	// Preserve legacy discovery's treatment of inaccessible candidates.
	path, _ := findConfigFileWithBase(dir, ".kit", false)
	return path
}

// xdgConfigDir uses the same XDG-style fallback on every platform.
func xdgConfigDir(home string) string {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "kit")
	}
	return filepath.Join(home, ".config", "kit")
}

// findConfigFileWithBase probes supported extensions for basename in dir.
// strict reports filesystem failures; legacy discovery skips failed candidates.
func findConfigFileWithBase(dir, basename string, strict bool) (string, error) {
	for _, ext := range configExts {
		p := filepath.Join(dir, basename+"."+ext)
		st, err := os.Stat(p)
		if os.IsNotExist(err) || (err != nil && !strict) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("error inspecting config file %q: %w", p, err)
		}
		if st.IsDir() {
			continue
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			if !strict {
				return p, nil
			}
			return "", fmt.Errorf("error resolving config file %q: %w", p, err)
		}
		return abs, nil
	}
	return "", nil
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

// mergeConfigFiles loads sources in ascending priority. Nested maps merge,
// scalars and lists replace, and MCP entries replace whole. Each file gets
// environment substitution before merging; KIT_* overrides still win at read time.
func mergeConfigFiles(v *viper.Viper, paths ...string) error {
	var merged map[string]any
	keySources := make(map[string]string)
	for _, path := range paths {
		source, err := parseConfigFileMap(path)
		if err != nil {
			return err
		}
		// Match Viper's case-insensitive keys before merging.
		normalized := insensitiviseMap(source)
		merged = deepMergeMaps(merged, normalized)
		for key := range normalized {
			keySources[key] = path
		}
	}
	data, err := yaml.Marshal(merged)
	if err != nil {
		return fmt.Errorf("error merging config files: %w", err)
	}

	// The highest source is the fallback; each top-level key keeps the
	// directory of its latest defining source. Reset stale per-key entries.
	config.SetConfigPath(paths[len(paths)-1])
	for key, path := range keySources {
		config.SetConfigPathForKey(key, path)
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
