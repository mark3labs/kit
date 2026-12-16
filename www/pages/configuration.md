---
title: Configuration
description: Configure Kit using config files, environment variables, and CLI flags.
ogImage: /og-image.png
---

# Configuration

Kit looks for configuration in the following locations, in order of priority:

1. CLI flags
2. Environment variables (with `KIT_` prefix)
3. `./.kit.json` / `./.kit.yaml` / `./.kit.yml` (project-local)
4. `$XDG_CONFIG_HOME/kit/kit.json` / `kit.yaml` / `kit.yml` (XDG global)
5. `~/.kit.json` / `~/.kit.yaml` / `~/.kit.yml` (legacy global)

When `XDG_CONFIG_HOME` is empty or unset, the XDG directory is
`$HOME/.config/kit`. A nonempty value replaces that fallback on all platforms.
Within each directory, Kit selects one file: JSON before YAML before YML.

Kit merges all discovered files, including both global files: project settings
win over XDG settings, which win over legacy home settings. Nested maps such as
`customModels` combine; lists and scalars replace. A same-named MCP server replaces
the lower-priority server definition whole, so fields from different definitions
do not mix. Relative config paths use the directory of the file that defined the
top-level key.

`--config` (SDK: `WithConfigFile`) loads only the named file, without discovery or
template creation. `--bare` skips project config but loads both global sources.
SDK `SkipConfig` / `Isolated` skips all config files; `KIT_*` overrides still apply.

You can create the XDG file yourself. Kit does not create or migrate it. On first
CLI use, Kit creates a commented `~/.kit.yml` template only when neither global
source exists. SDK initialization never creates a global config file.

## Basic configuration

Create `~/.kit.yml`:

```yaml
model: anthropic/claude-sonnet-latest
max-tokens: 8192
temperature: 0.7
stream: true
```

## All configuration keys

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `model` | string | `anthropic/claude-sonnet-latest` | Model to use (provider/model format) |
| `decision-model` | string | — | Default [decision model](/sdk/decisions) for extension `ctx.Decide` calls and SDK `Kit.Decide` when a request names no model (provider/model format). Kit warns at startup when the value is not a decision model, except for a provider that an SDK [decision provider factory](/sdk/decisions#custom-decision-providers) handles. Also `--decision-model` or `KIT_DECISION_MODEL`. |
| `max-tokens` | int | `8192` | Base cap for output tokens. Auto-raised per-model up to 32768 when the model's catalog ceiling is higher and no explicit value is set. Use [`modelSettings[provider/model].maxTokens`](#per-model-settings) to override per-model. |
| `temperature` | float | `0.7` | Randomness 0.0–1.0 |
| `top-p` | float | `0.95` | Nucleus sampling 0.0–1.0 |
| `top-k` | int | `40` | Limit top K tokens |
| `stream` | bool | `true` | Enable streaming output |
| `debug` | bool | `false` | Enable debug logging |
| `compact` | bool | `false` | Enable compact output mode |
| `system-prompt` | string | — | System prompt text or file path |
| `max-steps` | int | `0` | Maximum agent steps (0 = unlimited) |
| `max-subagents` | int | `10` | Maximum concurrent subagents the agent can run (0 = unlimited, -1 to disable) |
| `max-nested-subagents` | int | `3` | Maximum concurrent nested subagents a subagent can run (0 = unlimited, -1 to disable) |
| `thinking-level` | string | `off` | Model-specific reasoning effort. `/thinking` lists catalog choices; explicit unsupported CLI/SDK values return an error. `off` omits effort; `none` is literal. |
| `provider-api-key` | string | — | API key for the provider |
| `provider-url` | string | — | Base URL for provider API |
| `provider-wire` | string | — | Wire protocol for auto-routed providers: `openai`, `openai-compat`, `anthropic`, `google` (see [Provider overrides](#provider-overrides)) |
| `tls-skip-verify` | bool | `false` | Skip TLS certificate verification |
| `frequency-penalty` | float | `0.0` | Penalize frequent tokens (0.0–2.0) |
| `presence-penalty` | float | `0.0` | Penalize present tokens (0.0–2.0) |
| `stop-sequences` | list | — | Custom stop sequences |
| `theme` | object or string | — | UI theme ([inline overrides or file path](/themes)) |
| `program-status` | bool | `true` | Tell the terminal what the interactive UI does (idle, working, blocked, done, error) with [program status reports](/advanced/program-status) (OSC 7501). A terminal that does not know the sequence ignores it |
| `prompt-templates` | bool | `true` | Enable prompt template loading |
| `prompt-template` | string | — | Specific template to load by name |
| `no-skills` | bool | `false` | Disable skill loading (auto-discovery and explicit) |
| `no-agents` | bool | `false` | Disable named agent discovery ([built-ins and definition files](/advanced/subagents#named-agents)) |
| `skill` | list | — | Explicit skill files or directories to load (disables auto-discovery) |
| `skills-dir` | string | — | Scan this directory directly for skills (overrides auto-discovery; not treated as a parent of `.agents`/`.kit`) |
| `skill-disable` | list | — | Skill names to hide from the model catalog (still usable via `/<name>`) |

The built-in system prompt relies on the supplied tool definitions rather than
promising a fixed tool list. Excluding core tools does not require a replacement
`system-prompt`. Custom prompts remain the author's responsibility: Kit does not
rewrite them when tools are filtered.

## Model-specific reasoning levels

Catalog effort names are preserved exactly, including `xhigh`, `max`, and future
values. Without graded metadata the default ladder is `off`, `none`, `minimal`,
`low`, `medium`, `high`, `xhigh`. Unknown OpenAI-compatible endpoints may accept
other explicit strings. An adapter that cannot encode the selection returns an
error rather than silently dropping it. Token-budget controls remain finite.

Declare custom endpoint capabilities with `reasoningLevels` (YAML or JSON):

```yaml
customModels:
  jundot-qwen:
    name: Qwen3.8-27B
    baseUrl: http://localhost:8000/v1
    apiModelName: Qwen3.8-27B-oQ6e-fp16-mtp
    reasoning: true
    reasoningLevels: [low, medium, xhigh]
    limit:
      context: 262144
      output: 32768
```

A non-empty list requires `reasoning: true`; blank, non-string, and reserved
`off` entries are invalid. Invalid models are excluded with a warning. Order is
preserved and duplicates removed. Omitted/empty lists keep capabilities unknown.
`params.thinkingLevel` and `modelSettings` remain defaults, not capability lists.
`off` omits the field, which does not guarantee that the provider stops reasoning.
The TUI reports substitutions; explicit CLI/SDK invalid selections fail before
network I/O. There are no effort translation maps.

## Environment variables

Any configuration key can be set via environment variable with the `KIT_` prefix. Hyphens become underscores:

```bash
export KIT_MODEL="openai/gpt-4o"
export KIT_MAX_TOKENS="8192"
export KIT_TEMPERATURE="0.5"
```

Provider API keys use their own environment variables:

```bash
export ANTHROPIC_API_KEY="sk-..."
export OPENAI_API_KEY="sk-..."
export GOOGLE_API_KEY="..."
```

A few environment variables are read directly and have no `.kit.yml`
equivalent:

| Variable | Effect |
|----------|--------|
| `KIT_SYSTEM_EXTENSIONS_DIR` | Overrides the system-wide extension directories, separated by the platform list separator (`:` on Unix, `;` on Windows). Empty disables system-wide discovery. See [Loading Extensions](/extensions/loading#system-wide-extensions). |

## MCP server configuration

Add external MCP servers to your `.kit.yml`:

```yaml
mcpServers:
  filesystem:
    type: local
    command: ["npx", "-y", "@modelcontextprotocol/server-filesystem", "/path/to/allowed"]
    environment:
      LOG_LEVEL: "info"
    allowedTools: ["read_file", "write_file"]
    excludedTools: ["delete_file"]

  search:
    type: remote
    url: "https://mcp.example.com/search"

  pubmed:
    type: remote
    url: "https://pubmed.mcp.example.com"
    noOAuth: true  # skip OAuth for public servers
    headers:
      - "ApiKey: ${env://API_KEY}"              # required env var
      - "X-Tenant: ${env://TENANT_ID:-default}" # with fallback default

  builds:
    type: remote
    url: "https://builds.mcp.example.com"
    tasksMode: always  # always run tools/call as async tasks (Phase 1 MVP)
```

During startup, failed mandatory tool discovery releases only that server's
connection. Other successfully loaded servers remain available. If all configured
servers fail, loading returns the existing aggregate error. Optional prompts and
resources discovery remains best-effort. For retry, zero-tool removal, and
absent-name error behavior, see [Dynamic MCP servers](/sdk/overview#dynamic-mcp-servers).

### MCP server fields

| Field | Type | Description |
|-------|------|-------------|
| `type` | string | `local` (stdio) or `remote` (streamable HTTP) |
| `command` | list | Command and args for local servers |
| `environment` | map | Environment variables for the server process |
| `url` | string | URL for remote servers |
| `allowedTools` | list | Whitelist of tool names to expose |
| `excludedTools` | list | Blacklist of tool names to hide |
| `disableSkills` | bool | Set to `true` to skip skill discovery for this server. The default is `false`. |
| `allowedSkills` | list | Expose only the specified skills from this server. |
| `excludedSkills` | list | Hide the specified skills from this server. |
| `noOAuth` | bool | Skip OAuth for this server (for public servers that don't require auth) |
| `headers` | list of strings | HTTP headers to attach to every request, each as a `"Key: Value"` string. Values support env-substitution: `${env://VAR}` or `${env://VAR:-default}`. |
| `tasksMode` | string | When to augment `tools/call` with MCP task metadata: `auto` (default — only when the server advertises task support), `never`, or `always`. See [MCP tasks](#mcp-tasks-long-running-tools). |

A legacy format with `transport`, `args`, and `env` fields is also supported; `headers` works in both the current and legacy formats.

For a one-off server without a config file, pass `--mcp 'name=command args...'`
or `--mcp 'name=https://... -H "Key: Value"'` on the command line. See
[CLI flags](/cli/flags#one-off-mcp-servers).

### MCP skills

Kit automatically discovers skills when it connects to an MCP server that
provides them. Discovery adds skills to the catalog. It does not activate
or install them on your machine.

Use the original skill names from the server in `.kit.yml`, without the
server prefix. Use either `allowedSkills` or `excludedSkills` for a server,
not both. These settings are separate from the tool filters.

```yaml
mcpServers:
  docs:
    type: remote
    url: "https://docs.example.com/mcp"
    allowedSkills: ["style-guide", "release-notes"]
  builds:
    type: remote
    url: "https://builds.example.com/mcp"
    excludedSkills: ["deploy"]
  search:
    type: remote
    url: "https://search.example.com/mcp"
    disableSkills: true
```

Kit adds the server name as a prefix so you can distinguish skills with the
same name. To [activate an MCP skill](/cli/commands#mcp-skills), use the full
name from the catalog.

### MCP tasks (long-running tools)

Kit advertises [MCP task support](https://modelcontextprotocol.io/specification/2025-11-25/basic/utilities/tasks)
during `initialize` so servers can respond to `tools/call` with a
`CreateTaskResult` (a task ID + `working` status) instead of blocking until
the operation finishes. Kit then polls `tasks/get` / `tasks/result` until the
task reaches a terminal state, and best-effort `tasks/cancel`s on context
cancellation.

This avoids HTTP/SSE proxy timeouts on long builds, deploys, and batch jobs,
and lets the user/agent abort cleanly with Ctrl-C.

**Per-server `tasksMode`:**

| Value | Behaviour |
|-------|-----------|
| `auto` (default) | Augment `tools/call` with task metadata only when the server advertised `tasks/toolCalls` capability. Servers that don't advertise it run synchronously, exactly as before. |
| `never` | Always issue `tools/call` synchronously, regardless of server capability. |
| `always` | Always opt into task augmentation, even when the server didn't advertise the capability. The server may still respond synchronously — this just expresses client intent unconditionally. |

Defaults are safe: any existing MCP server keeps its previous behaviour
bit-for-bit. SDK consumers can also override the mode programmatically and
plug in a progress callback — see [SDK options](/sdk/options#mcp-tasks).

## Provider overrides

Declare or patch providers in the model registry with the `providers` section. Use it to fix a wire protocol the model database routes wrongly, or to define an entirely new provider (such as an internal LLM gateway) that the database doesn't know about:

```yaml
providers:
  # Patch the wire protocol of a known provider
  minimax:
    wire: anthropic

  # Declare a brand-new provider
  corp-llm:
    name: "Corp LLM Gateway"
    wire: anthropic
    baseUrl: "https://llm.internal.corp/api"
    apiKeyEnv: [CORP_LLM_KEY, LLM_GATEWAY_KEY]
    headers:
      X-Team: platform
```

```bash
kit --model corp-llm/claude-sonnet-4-5 "Hello"
```

### Provider override fields

| Field | Type | Description |
|-------|------|-------------|
| `name` | string | Display name for the provider |
| `wire` | string | Wire protocol: `openai` (Responses API), `openai-compat` (chat completions), `anthropic`, or `google` |
| `baseUrl` | string | API base URL |
| `apiKeyEnv` | list | Environment variable names tried in order when resolving the API key |
| `headers` | map | Default HTTP headers added to every request |
| `region` | string | Location for `google-vertex` and `google-vertex-anthropic`. Takes precedence over the region environment variables. See [Google Vertex](/providers#google-vertex). A Bedrock region is stored with its key, see [AWS Bedrock](/providers#aws-bedrock) |
| `project` | string | Google Cloud project for `google-vertex` and `google-vertex-anthropic`. Takes precedence over the project environment variables |

All fields are optional. Non-empty fields override the model database; unset fields inherit the database values. An invalid `wire` value causes the whole override to be skipped with a warning. Wire resolution precedence: `--provider-wire` flag > `providers` config > the database's own routing.

Unlike [custom models](#custom-models) (which define individual models under the `custom` provider, always on the OpenAI-compatible wire), provider overrides operate at the provider level and support all four wire protocols. See [Auto-routed providers](/providers#auto-routed-providers) for how routing works.

## Custom models

Define custom models in your `.kit.yml` for use with the `custom` provider. This is useful for self-hosted models or API endpoints not in the built-in database (for non-OpenAI wire protocols or provider-level declarations, use [provider overrides](#provider-overrides) instead):

```yaml
customModels:
  my-model:
    name: "My Custom Model"
    baseUrl: "http://localhost:8080/v1"
    apiKey: "my-secret-key"
    apiModelName: "gpt-4-turbo"
    reasoning: true
    temperature: true
    cost:
      input: 0.002
      output: 0.004
    limit:
      context: 128000
      output: 32000
```

### Custom model fields

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `name` | string | Yes | Display name for the model |
| `baseUrl` | string | No | Per-model base URL override; when set, `--provider-url` is not required |
| `apiKey` | string | No | Per-model API key override |
| `apiModelName` | string | No | Overrides the model identifier sent in API requests; defaults to the config key |
| `reasoning` | bool | No | Whether the model supports reasoning/thinking |
| `temperature` | bool | No | Whether the model supports temperature adjustment |
| `cost.input` | float | No | Cost per 1K input tokens |
| `cost.output` | float | No | Cost per 1K output tokens |
| `limit.context` | int | Yes | Maximum context window in tokens |
| `limit.output` | int | No | Maximum output tokens |

Use with a per-model `baseUrl` (no `--provider-url` needed):

```bash
kit --model custom/my-model "Hello"
```

Or override the base URL at runtime:

```bash
kit --provider-url "http://localhost:8080/v1" --model custom/my-model "Hello"
```

When `--provider-url` is specified without `--model`, Kit defaults to `custom/custom` which has zero cost tracking and a 262K context window.

## Per-model settings

Override generation parameters and system prompt on a per-model basis using `modelSettings`:

```yaml
modelSettings:
  anthropic/claude-sonnet-4-5-20250929:
    temperature: 0.3
    maxTokens: 8192
    systemPrompt: "You are a concise coding assistant."
  openai/gpt-4o:
    temperature: 0.7
    frequencyPenalty: 0.5
```

### Per-model fields

| Field | Type | Description |
|-------|------|-------------|
| `temperature` | float | Temperature override for this model |
| `maxTokens` | int | Max output tokens override |
| `topP` | float | Top-p override |
| `topK` | int | Top-k override |
| `frequencyPenalty` | float | Frequency penalty override |
| `presencePenalty` | float | Presence penalty override |
| `stopSequences` | list | Stop sequences override |
| `thinkingLevel` | string | Thinking level override |
| `systemPrompt` | string | Per-model system prompt (used when no explicit prompt is set) |

Settings from `modelSettings` and `customModels.params` act as model-level defaults — explicit CLI flags, `KIT_*` environment variables, global config values, and SDK `Options.*` fields all take precedence over them.

When switching models via `/model` or `SetModel()`, if the new model has a per-model system prompt and no custom global prompt was set, the per-model prompt automatically replaces the previous one.

### Precedence summary

For the generation and provider parameters documented above, the resolved value at runtime comes from the first source that sets it:

1. CLI flag (e.g. `--max-tokens`, `--temperature`, `--provider-api-key`)
2. SDK `Options.X` when embedding Kit as a library (`kit.Options.MaxTokens`, `Temperature`, `ProviderAPIKey`, etc.)
3. `KIT_*` environment variable (`KIT_MAX_TOKENS`, `KIT_TEMPERATURE`, ...)
4. `.kit.yml` / `.kit.yaml` / `.kit.json` (project-local, then global)
5. Per-model defaults (`modelSettings[provider/model]` / `customModels[...].params`)
6. Provider-level defaults (e.g. Anthropic's own temperature default)
7. SDK last-resort floor — currently an 8192 output-token ceiling matching the CLI `--max-tokens` default, auto-raised per-model up to 32768 when the model's catalog ceiling is higher

See the [SDK options reference](/sdk/options) for the full list of `kit.Options` fields that map to these keys.

## Theme configuration

```yaml
# Inline partial overrides (unspecified fields inherit from default)
theme:
  primary:
    light: "#8839ef"
    dark: "#cba6f7"
  error:
    dark: "#FF0000"
```

```yaml
# Reference external theme file
theme: "./themes/my-custom-theme.yml"
```

See [Themes](/themes) for the full theme file format, built-in themes, and the extension theme API.

## Preferences persistence

Kit automatically saves your UI preferences across sessions to `~/.config/kit/preferences.yml`:

- **Theme** — Set via `/theme <name>` or `ctx.SetTheme()`
- **Model** — Set via `/model <name>` or the model selector
- **Thinking level** — Set via `/thinking <level>` or Shift+Tab cycling

These preferences are restored on next launch. Precedence (highest to lowest):
1. CLI flags (`--model`, `--thinking-level`)
2. Config file (`model:`, `thinking-level:`)
3. Saved preferences (`~/.config/kit/preferences.yml`)
4. Default values
