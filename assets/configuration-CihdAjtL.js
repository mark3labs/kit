var e={frontmatter:{title:`Configuration`,description:`Configure Kit using config files, environment variables, and CLI flags.`,hidden:!1,toc:!0,ogImage:`/og-image.png`,draft:!1},html:`<h1 id="configuration"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#configuration"><span class="icon icon-link"></span></a>Configuration</h1>
<p>Kit looks for configuration in the following locations, in order of priority:</p>
<ol>
<li>CLI flags</li>
<li>Environment variables (with <code>KIT_</code> prefix)</li>
<li><code>./.kit.json</code> / <code>./.kit.yaml</code> / <code>./.kit.yml</code> (project-local)</li>
<li><code>$XDG_CONFIG_HOME/kit/kit.json</code> / <code>kit.yaml</code> / <code>kit.yml</code> (XDG global)</li>
<li><code>~/.kit.json</code> / <code>~/.kit.yaml</code> / <code>~/.kit.yml</code> (legacy global)</li>
</ol>
<p>When <code>XDG_CONFIG_HOME</code> is empty or unset, the XDG directory is
<code>$HOME/.config/kit</code>. A nonempty value replaces that fallback on all platforms.
Within each directory, Kit selects one file: JSON before YAML before YML.</p>
<p>Kit merges all discovered files, including both global files: project settings
win over XDG settings, which win over legacy home settings. Nested maps such as
<code>customModels</code> combine; lists and scalars replace. A same-named MCP server replaces
the lower-priority server definition whole, so fields from different definitions
do not mix. Relative config paths use the directory of the file that defined the
top-level key.</p>
<p><code>--config</code> (SDK: <code>WithConfigFile</code>) loads only the named file, without discovery or
template creation. <code>--bare</code> skips project config but loads both global sources.
SDK <code>SkipConfig</code> / <code>Isolated</code> skips all config files; <code>KIT_*</code> overrides still apply.</p>
<p>You can create the XDG file yourself. Kit does not create or migrate it. On first
CLI use, Kit creates a commented <code>~/.kit.yml</code> template only when neither global
source exists. SDK initialization never creates a global config file.</p>
<h2 id="basic-configuration"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#basic-configuration"><span class="icon icon-link"></span></a>Basic configuration</h2>
<p>Create <code>~/.kit.yml</code>:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">model</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">anthropic/claude-sonnet-latest</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">max-tokens</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">8192</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">temperature</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">0.7</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">stream</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">true</span></span></code></pre>
<h2 id="all-configuration-keys"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#all-configuration-keys"><span class="icon icon-link"></span></a>All configuration keys</h2>
<table>
<thead>
<tr>
<th>Key</th>
<th>Type</th>
<th>Default</th>
<th>Description</th>
</tr>
</thead>
<tbody>
<tr>
<td><code>model</code></td>
<td>string</td>
<td><code>anthropic/claude-sonnet-latest</code></td>
<td>Model to use (provider/model format)</td>
</tr>
<tr>
<td><code>decision-model</code></td>
<td>string</td>
<td>—</td>
<td>Default <a href="/sdk/decisions">decision model</a> for extension <code>ctx.Decide</code> calls and SDK <code>Kit.Decide</code> when a request names no model (provider/model format). Kit warns at startup when the value is not a decision model, except for a provider that an SDK <a href="/sdk/decisions#custom-decision-providers">decision provider factory</a> handles. Also <code>--decision-model</code> or <code>KIT_DECISION_MODEL</code>.</td>
</tr>
<tr>
<td><code>max-tokens</code></td>
<td>int</td>
<td><code>8192</code></td>
<td>Base cap for output tokens. Auto-raised per-model up to 32768 when the model's catalog ceiling is higher and no explicit value is set. Use <a href="#per-model-settings"><code>modelSettings[provider/model].maxTokens</code></a> to override per-model.</td>
</tr>
<tr>
<td><code>temperature</code></td>
<td>float</td>
<td><code>0.7</code></td>
<td>Randomness 0.0–1.0</td>
</tr>
<tr>
<td><code>top-p</code></td>
<td>float</td>
<td><code>0.95</code></td>
<td>Nucleus sampling 0.0–1.0</td>
</tr>
<tr>
<td><code>top-k</code></td>
<td>int</td>
<td><code>40</code></td>
<td>Limit top K tokens</td>
</tr>
<tr>
<td><code>stream</code></td>
<td>bool</td>
<td><code>true</code></td>
<td>Enable streaming output</td>
</tr>
<tr>
<td><code>debug</code></td>
<td>bool</td>
<td><code>false</code></td>
<td>Enable debug logging</td>
</tr>
<tr>
<td><code>compact</code></td>
<td>bool</td>
<td><code>false</code></td>
<td>Enable compact output mode</td>
</tr>
<tr>
<td><code>system-prompt</code></td>
<td>string</td>
<td>—</td>
<td>System prompt text or file path</td>
</tr>
<tr>
<td><code>max-steps</code></td>
<td>int</td>
<td><code>0</code></td>
<td>Maximum agent steps (0 = unlimited)</td>
</tr>
<tr>
<td><code>max-subagents</code></td>
<td>int</td>
<td><code>10</code></td>
<td>Maximum concurrent subagents the agent can run (0 = unlimited, -1 to disable)</td>
</tr>
<tr>
<td><code>max-nested-subagents</code></td>
<td>int</td>
<td><code>3</code></td>
<td>Maximum concurrent nested subagents a subagent can run (0 = unlimited, -1 to disable)</td>
</tr>
<tr>
<td><code>thinking-level</code></td>
<td>string</td>
<td><code>off</code></td>
<td>Model-specific reasoning effort. <code>/thinking</code> lists catalog choices; explicit unsupported CLI/SDK values return an error. <code>off</code> omits effort; <code>none</code> is literal.</td>
</tr>
<tr>
<td><code>provider-api-key</code></td>
<td>string</td>
<td>—</td>
<td>API key for the provider</td>
</tr>
<tr>
<td><code>provider-url</code></td>
<td>string</td>
<td>—</td>
<td>Base URL for provider API</td>
</tr>
<tr>
<td><code>provider-wire</code></td>
<td>string</td>
<td>—</td>
<td>Wire protocol for auto-routed providers: <code>openai</code>, <code>openai-compat</code>, <code>anthropic</code>, <code>google</code> (see <a href="#provider-overrides">Provider overrides</a>)</td>
</tr>
<tr>
<td><code>tls-skip-verify</code></td>
<td>bool</td>
<td><code>false</code></td>
<td>Skip TLS certificate verification</td>
</tr>
<tr>
<td><code>frequency-penalty</code></td>
<td>float</td>
<td><code>0.0</code></td>
<td>Penalize frequent tokens (0.0–2.0)</td>
</tr>
<tr>
<td><code>presence-penalty</code></td>
<td>float</td>
<td><code>0.0</code></td>
<td>Penalize present tokens (0.0–2.0)</td>
</tr>
<tr>
<td><code>stop-sequences</code></td>
<td>list</td>
<td>—</td>
<td>Custom stop sequences</td>
</tr>
<tr>
<td><code>theme</code></td>
<td>object or string</td>
<td>—</td>
<td>UI theme (<a href="/themes">inline overrides or file path</a>)</td>
</tr>
<tr>
<td><code>program-status</code></td>
<td>bool</td>
<td><code>true</code></td>
<td>Tell the terminal what the interactive UI does (idle, working, blocked, done, error) with <a href="/advanced/program-status">program status reports</a> (OSC 7501). A terminal that does not know the sequence ignores it</td>
</tr>
<tr>
<td><code>prompt-templates</code></td>
<td>bool</td>
<td><code>true</code></td>
<td>Enable prompt template loading</td>
</tr>
<tr>
<td><code>prompt-template</code></td>
<td>string</td>
<td>—</td>
<td>Specific template to load by name</td>
</tr>
<tr>
<td><code>no-skills</code></td>
<td>bool</td>
<td><code>false</code></td>
<td>Disable skill loading (auto-discovery and explicit)</td>
</tr>
<tr>
<td><code>no-agents</code></td>
<td>bool</td>
<td><code>false</code></td>
<td>Disable named agent discovery (<a href="/advanced/subagents#named-agents">built-ins and definition files</a>)</td>
</tr>
<tr>
<td><code>skill</code></td>
<td>list</td>
<td>—</td>
<td>Explicit skill files or directories to load (disables auto-discovery)</td>
</tr>
<tr>
<td><code>skills-dir</code></td>
<td>string</td>
<td>—</td>
<td>Scan this directory directly for skills (overrides auto-discovery; not treated as a parent of <code>.agents</code>/<code>.kit</code>)</td>
</tr>
<tr>
<td><code>skill-disable</code></td>
<td>list</td>
<td>—</td>
<td>Skill names to hide from the model catalog (still usable via <code>/&lt;name&gt;</code>)</td>
</tr>
</tbody>
</table>
<p>The built-in system prompt relies on the supplied tool definitions rather than
promising a fixed tool list. Excluding core tools does not require a replacement
<code>system-prompt</code>. Custom prompts remain the author's responsibility: Kit does not
rewrite them when tools are filtered.</p>
<h2 id="model-specific-reasoning-levels"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#model-specific-reasoning-levels"><span class="icon icon-link"></span></a>Model-specific reasoning levels</h2>
<p>Catalog effort names are preserved exactly, including <code>xhigh</code>, <code>max</code>, and future
values. Without graded metadata the default ladder is <code>off</code>, <code>none</code>, <code>minimal</code>,
<code>low</code>, <code>medium</code>, <code>high</code>, <code>xhigh</code>. Unknown OpenAI-compatible endpoints may accept
other explicit strings. An adapter that cannot encode the selection returns an
error rather than silently dropping it. Token-budget controls remain finite.</p>
<p>Declare custom endpoint capabilities with <code>reasoningLevels</code> (YAML or JSON):</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">customModels</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">  jundot-qwen</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    name</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">Qwen3.8-27B</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    baseUrl</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">http://localhost:8000/v1</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    apiModelName</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">Qwen3.8-27B-oQ6e-fp16-mtp</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    reasoning</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">true</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    reasoningLevels</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: [</span><span style="color:#032F62;--shiki-dark:#9ECBFF">low</span><span style="color:#24292E;--shiki-dark:#E1E4E8">, </span><span style="color:#032F62;--shiki-dark:#9ECBFF">medium</span><span style="color:#24292E;--shiki-dark:#E1E4E8">, </span><span style="color:#032F62;--shiki-dark:#9ECBFF">xhigh</span><span style="color:#24292E;--shiki-dark:#E1E4E8">]</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    limit</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">      context</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">262144</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">      output</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">32768</span></span></code></pre>
<p>A non-empty list requires <code>reasoning: true</code>; blank, non-string, and reserved
<code>off</code> entries are invalid. Invalid models are excluded with a warning. Order is
preserved and duplicates removed. Omitted/empty lists keep capabilities unknown.
<code>params.thinkingLevel</code> and <code>modelSettings</code> remain defaults, not capability lists.
<code>off</code> omits the field, which does not guarantee that the provider stops reasoning.
The TUI reports substitutions; explicit CLI/SDK invalid selections fail before
network I/O. There are no effort translation maps.</p>
<h2 id="environment-variables"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#environment-variables"><span class="icon icon-link"></span></a>Environment variables</h2>
<p>Any configuration key can be set via environment variable with the <code>KIT_</code> prefix. Hyphens become underscores:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">export</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> KIT_MODEL</span><span style="color:#D73A49;--shiki-dark:#F97583">=</span><span style="color:#032F62;--shiki-dark:#9ECBFF">"openai/gpt-4o"</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">export</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> KIT_MAX_TOKENS</span><span style="color:#D73A49;--shiki-dark:#F97583">=</span><span style="color:#032F62;--shiki-dark:#9ECBFF">"8192"</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">export</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> KIT_TEMPERATURE</span><span style="color:#D73A49;--shiki-dark:#F97583">=</span><span style="color:#032F62;--shiki-dark:#9ECBFF">"0.5"</span></span></code></pre>
<p>Provider API keys use their own environment variables:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">export</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> ANTHROPIC_API_KEY</span><span style="color:#D73A49;--shiki-dark:#F97583">=</span><span style="color:#032F62;--shiki-dark:#9ECBFF">"sk-..."</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">export</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> OPENAI_API_KEY</span><span style="color:#D73A49;--shiki-dark:#F97583">=</span><span style="color:#032F62;--shiki-dark:#9ECBFF">"sk-..."</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">export</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> GOOGLE_API_KEY</span><span style="color:#D73A49;--shiki-dark:#F97583">=</span><span style="color:#032F62;--shiki-dark:#9ECBFF">"..."</span></span></code></pre>
<p>A few environment variables are read directly and have no <code>.kit.yml</code>
equivalent:</p>
<table>
<thead>
<tr>
<th>Variable</th>
<th>Effect</th>
</tr>
</thead>
<tbody>
<tr>
<td><code>KIT_SYSTEM_EXTENSIONS_DIR</code></td>
<td>Overrides the system-wide extension directories, separated by the platform list separator (<code>:</code> on Unix, <code>;</code> on Windows). Empty disables system-wide discovery. See <a href="/extensions/loading#system-wide-extensions">Loading Extensions</a>.</td>
</tr>
</tbody>
</table>
<h2 id="mcp-server-configuration"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#mcp-server-configuration"><span class="icon icon-link"></span></a>MCP server configuration</h2>
<p>Add external MCP servers to your <code>.kit.yml</code>:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">mcpServers</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">  filesystem</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    type</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">local</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    command</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: [</span><span style="color:#032F62;--shiki-dark:#9ECBFF">"npx"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">, </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"-y"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">, </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"@modelcontextprotocol/server-filesystem"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">, </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"/path/to/allowed"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">]</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    environment</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">      LOG_LEVEL</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"info"</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    allowedTools</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: [</span><span style="color:#032F62;--shiki-dark:#9ECBFF">"read_file"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">, </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"write_file"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">]</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    excludedTools</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: [</span><span style="color:#032F62;--shiki-dark:#9ECBFF">"delete_file"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">]</span></span>
<span class="line"></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">  search</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    type</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">remote</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    url</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"https://mcp.example.com/search"</span></span>
<span class="line"></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">  pubmed</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    type</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">remote</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    url</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"https://pubmed.mcp.example.com"</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    noOAuth</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">true</span><span style="color:#6A737D;--shiki-dark:#6A737D">  # skip OAuth for public servers</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    headers</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">      - </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"ApiKey: \${env://API_KEY}"</span><span style="color:#6A737D;--shiki-dark:#6A737D">              # required env var</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">      - </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"X-Tenant: \${env://TENANT_ID:-default}"</span><span style="color:#6A737D;--shiki-dark:#6A737D"> # with fallback default</span></span>
<span class="line"></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">  builds</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    type</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">remote</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    url</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"https://builds.mcp.example.com"</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    tasksMode</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">always</span><span style="color:#6A737D;--shiki-dark:#6A737D">  # always run tools/call as async tasks (Phase 1 MVP)</span></span></code></pre>
<p>During startup, failed mandatory tool discovery releases only that server's
connection. Other successfully loaded servers remain available. If all configured
servers fail, loading returns the existing aggregate error. Optional prompts and
resources discovery remains best-effort. For retry, zero-tool removal, and
absent-name error behavior, see <a href="/sdk/overview#dynamic-mcp-servers">Dynamic MCP servers</a>.</p>
<h3 id="mcp-server-fields"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#mcp-server-fields"><span class="icon icon-link"></span></a>MCP server fields</h3>
<table>
<thead>
<tr>
<th>Field</th>
<th>Type</th>
<th>Description</th>
</tr>
</thead>
<tbody>
<tr>
<td><code>type</code></td>
<td>string</td>
<td><code>local</code> (stdio) or <code>remote</code> (streamable HTTP)</td>
</tr>
<tr>
<td><code>command</code></td>
<td>list</td>
<td>Command and args for local servers</td>
</tr>
<tr>
<td><code>environment</code></td>
<td>map</td>
<td>Environment variables for the server process</td>
</tr>
<tr>
<td><code>url</code></td>
<td>string</td>
<td>URL for remote servers</td>
</tr>
<tr>
<td><code>allowedTools</code></td>
<td>list</td>
<td>Whitelist of tool names to expose</td>
</tr>
<tr>
<td><code>excludedTools</code></td>
<td>list</td>
<td>Blacklist of tool names to hide</td>
</tr>
<tr>
<td><code>disableSkills</code></td>
<td>bool</td>
<td>Set to <code>true</code> to skip skill discovery for this server. The default is <code>false</code>.</td>
</tr>
<tr>
<td><code>allowedSkills</code></td>
<td>list</td>
<td>Expose only the specified skills from this server.</td>
</tr>
<tr>
<td><code>excludedSkills</code></td>
<td>list</td>
<td>Hide the specified skills from this server.</td>
</tr>
<tr>
<td><code>noOAuth</code></td>
<td>bool</td>
<td>Skip OAuth for this server (for public servers that don't require auth)</td>
</tr>
<tr>
<td><code>headers</code></td>
<td>list of strings</td>
<td>HTTP headers to attach to every request, each as a <code>"Key: Value"</code> string. Values support env-substitution: <code>\${env://VAR}</code> or <code>\${env://VAR:-default}</code>.</td>
</tr>
<tr>
<td><code>tasksMode</code></td>
<td>string</td>
<td>When to augment <code>tools/call</code> with MCP task metadata: <code>auto</code> (default — only when the server advertises task support), <code>never</code>, or <code>always</code>. See <a href="#mcp-tasks-long-running-tools">MCP tasks</a>.</td>
</tr>
</tbody>
</table>
<p>A legacy format with <code>transport</code>, <code>args</code>, and <code>env</code> fields is also supported; <code>headers</code> works in both the current and legacy formats.</p>
<p>For a one-off server without a config file, pass <code>--mcp 'name=command args...'</code>
or <code>--mcp 'name=https://... -H "Key: Value"'</code> on the command line. See
<a href="/cli/flags#one-off-mcp-servers">CLI flags</a>.</p>
<h3 id="mcp-skills"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#mcp-skills"><span class="icon icon-link"></span></a>MCP skills</h3>
<p>Kit automatically discovers skills when it connects to an MCP server that
provides them. Discovery adds skills to the catalog. It does not activate
or install them on your machine.</p>
<p>Use the original skill names from the server in <code>.kit.yml</code>, without the
server prefix. Use either <code>allowedSkills</code> or <code>excludedSkills</code> for a server,
not both. These settings are separate from the tool filters.</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">mcpServers</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">  docs</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    type</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">remote</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    url</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"https://docs.example.com/mcp"</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    allowedSkills</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: [</span><span style="color:#032F62;--shiki-dark:#9ECBFF">"style-guide"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">, </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"release-notes"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">]</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">  builds</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    type</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">remote</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    url</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"https://builds.example.com/mcp"</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    excludedSkills</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: [</span><span style="color:#032F62;--shiki-dark:#9ECBFF">"deploy"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">]</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">  search</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    type</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">remote</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    url</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"https://search.example.com/mcp"</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    disableSkills</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">true</span></span></code></pre>
<p>Kit adds the server name as a prefix so you can distinguish skills with the
same name. To <a href="/cli/commands#mcp-skills">activate an MCP skill</a>, use the full
name from the catalog.</p>
<h3 id="mcp-tasks-long-running-tools"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#mcp-tasks-long-running-tools"><span class="icon icon-link"></span></a>MCP tasks (long-running tools)</h3>
<p>Kit advertises <a href="https://modelcontextprotocol.io/specification/2025-11-25/basic/utilities/tasks">MCP task support</a>
during <code>initialize</code> so servers can respond to <code>tools/call</code> with a
<code>CreateTaskResult</code> (a task ID + <code>working</code> status) instead of blocking until
the operation finishes. Kit then polls <code>tasks/get</code> / <code>tasks/result</code> until the
task reaches a terminal state, and best-effort <code>tasks/cancel</code>s on context
cancellation.</p>
<p>This avoids HTTP/SSE proxy timeouts on long builds, deploys, and batch jobs,
and lets the user/agent abort cleanly with Ctrl-C.</p>
<p><strong>Per-server <code>tasksMode</code>:</strong></p>
<table>
<thead>
<tr>
<th>Value</th>
<th>Behaviour</th>
</tr>
</thead>
<tbody>
<tr>
<td><code>auto</code> (default)</td>
<td>Augment <code>tools/call</code> with task metadata only when the server advertised <code>tasks/toolCalls</code> capability. Servers that don't advertise it run synchronously, exactly as before.</td>
</tr>
<tr>
<td><code>never</code></td>
<td>Always issue <code>tools/call</code> synchronously, regardless of server capability.</td>
</tr>
<tr>
<td><code>always</code></td>
<td>Always opt into task augmentation, even when the server didn't advertise the capability. The server may still respond synchronously — this just expresses client intent unconditionally.</td>
</tr>
</tbody>
</table>
<p>Defaults are safe: any existing MCP server keeps its previous behaviour
bit-for-bit. SDK consumers can also override the mode programmatically and
plug in a progress callback — see <a href="/sdk/options#mcp-tasks">SDK options</a>.</p>
<h2 id="provider-overrides"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#provider-overrides"><span class="icon icon-link"></span></a>Provider overrides</h2>
<p>Declare or patch providers in the model registry with the <code>providers</code> section. Use it to fix a wire protocol the model database routes wrongly, or to define an entirely new provider (such as an internal LLM gateway) that the database doesn't know about:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">providers</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">  # Patch the wire protocol of a known provider</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">  minimax</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    wire</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">anthropic</span></span>
<span class="line"></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">  # Declare a brand-new provider</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">  corp-llm</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    name</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"Corp LLM Gateway"</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    wire</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">anthropic</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    baseUrl</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"https://llm.internal.corp/api"</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    apiKeyEnv</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: [</span><span style="color:#032F62;--shiki-dark:#9ECBFF">CORP_LLM_KEY</span><span style="color:#24292E;--shiki-dark:#E1E4E8">, </span><span style="color:#032F62;--shiki-dark:#9ECBFF">LLM_GATEWAY_KEY</span><span style="color:#24292E;--shiki-dark:#E1E4E8">]</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    headers</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">      X-Team</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">platform</span></span></code></pre>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#6F42C1;--shiki-dark:#B392F0">kit</span><span style="color:#005CC5;--shiki-dark:#79B8FF"> --model</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> corp-llm/claude-sonnet-4-5</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> "Hello"</span></span></code></pre>
<h3 id="provider-override-fields"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#provider-override-fields"><span class="icon icon-link"></span></a>Provider override fields</h3>
<table>
<thead>
<tr>
<th>Field</th>
<th>Type</th>
<th>Description</th>
</tr>
</thead>
<tbody>
<tr>
<td><code>name</code></td>
<td>string</td>
<td>Display name for the provider</td>
</tr>
<tr>
<td><code>wire</code></td>
<td>string</td>
<td>Wire protocol: <code>openai</code> (Responses API), <code>openai-compat</code> (chat completions), <code>anthropic</code>, or <code>google</code></td>
</tr>
<tr>
<td><code>baseUrl</code></td>
<td>string</td>
<td>API base URL</td>
</tr>
<tr>
<td><code>apiKeyEnv</code></td>
<td>list</td>
<td>Environment variable names tried in order when resolving the API key</td>
</tr>
<tr>
<td><code>headers</code></td>
<td>map</td>
<td>Default HTTP headers added to every request</td>
</tr>
<tr>
<td><code>region</code></td>
<td>string</td>
<td>Location for <code>google-vertex</code> and <code>google-vertex-anthropic</code>. Takes precedence over the region environment variables. See <a href="/providers#google-vertex">Google Vertex</a>. A Bedrock region is stored with its key, see <a href="/providers#aws-bedrock">AWS Bedrock</a></td>
</tr>
<tr>
<td><code>project</code></td>
<td>string</td>
<td>Google Cloud project for <code>google-vertex</code> and <code>google-vertex-anthropic</code>. Takes precedence over the project environment variables</td>
</tr>
</tbody>
</table>
<p>All fields are optional. Non-empty fields override the model database; unset fields inherit the database values. An invalid <code>wire</code> value causes the whole override to be skipped with a warning. Wire resolution precedence: <code>--provider-wire</code> flag &gt; <code>providers</code> config &gt; the database's own routing.</p>
<p>Unlike <a href="#custom-models">custom models</a> (which define individual models under the <code>custom</code> provider, always on the OpenAI-compatible wire), provider overrides operate at the provider level and support all four wire protocols. See <a href="/providers#auto-routed-providers">Auto-routed providers</a> for how routing works.</p>
<h2 id="custom-models"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#custom-models"><span class="icon icon-link"></span></a>Custom models</h2>
<p>Define custom models in your <code>.kit.yml</code> for use with the <code>custom</code> provider. This is useful for self-hosted models or API endpoints not in the built-in database (for non-OpenAI wire protocols or provider-level declarations, use <a href="#provider-overrides">provider overrides</a> instead):</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">customModels</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">  my-model</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    name</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"My Custom Model"</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    baseUrl</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"http://localhost:8080/v1"</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    apiKey</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"my-secret-key"</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    apiModelName</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"gpt-4-turbo"</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    reasoning</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">true</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    temperature</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">true</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    cost</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">      input</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">0.002</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">      output</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">0.004</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    limit</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">      context</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">128000</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">      output</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">32000</span></span></code></pre>
<h3 id="custom-model-fields"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#custom-model-fields"><span class="icon icon-link"></span></a>Custom model fields</h3>
<table>
<thead>
<tr>
<th>Field</th>
<th>Type</th>
<th>Required</th>
<th>Description</th>
</tr>
</thead>
<tbody>
<tr>
<td><code>name</code></td>
<td>string</td>
<td>Yes</td>
<td>Display name for the model</td>
</tr>
<tr>
<td><code>baseUrl</code></td>
<td>string</td>
<td>No</td>
<td>Per-model base URL override; when set, <code>--provider-url</code> is not required</td>
</tr>
<tr>
<td><code>apiKey</code></td>
<td>string</td>
<td>No</td>
<td>Per-model API key override</td>
</tr>
<tr>
<td><code>apiModelName</code></td>
<td>string</td>
<td>No</td>
<td>Overrides the model identifier sent in API requests; defaults to the config key</td>
</tr>
<tr>
<td><code>reasoning</code></td>
<td>bool</td>
<td>No</td>
<td>Whether the model supports reasoning/thinking</td>
</tr>
<tr>
<td><code>temperature</code></td>
<td>bool</td>
<td>No</td>
<td>Whether the model supports temperature adjustment</td>
</tr>
<tr>
<td><code>cost.input</code></td>
<td>float</td>
<td>No</td>
<td>Cost per 1K input tokens</td>
</tr>
<tr>
<td><code>cost.output</code></td>
<td>float</td>
<td>No</td>
<td>Cost per 1K output tokens</td>
</tr>
<tr>
<td><code>limit.context</code></td>
<td>int</td>
<td>Yes</td>
<td>Maximum context window in tokens</td>
</tr>
<tr>
<td><code>limit.output</code></td>
<td>int</td>
<td>No</td>
<td>Maximum output tokens</td>
</tr>
</tbody>
</table>
<p>Use with a per-model <code>baseUrl</code> (no <code>--provider-url</code> needed):</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#6F42C1;--shiki-dark:#B392F0">kit</span><span style="color:#005CC5;--shiki-dark:#79B8FF"> --model</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> custom/my-model</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> "Hello"</span></span></code></pre>
<p>Or override the base URL at runtime:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#6F42C1;--shiki-dark:#B392F0">kit</span><span style="color:#005CC5;--shiki-dark:#79B8FF"> --provider-url</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> "http://localhost:8080/v1"</span><span style="color:#005CC5;--shiki-dark:#79B8FF"> --model</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> custom/my-model</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> "Hello"</span></span></code></pre>
<p>When <code>--provider-url</code> is specified without <code>--model</code>, Kit defaults to <code>custom/custom</code> which has zero cost tracking and a 262K context window.</p>
<h2 id="per-model-settings"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#per-model-settings"><span class="icon icon-link"></span></a>Per-model settings</h2>
<p>Override generation parameters and system prompt on a per-model basis using <code>modelSettings</code>:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">modelSettings</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">  anthropic/claude-sonnet-4-5-20250929</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    temperature</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">0.3</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    maxTokens</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">8192</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    systemPrompt</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"You are a concise coding assistant."</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">  openai/gpt-4o</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    temperature</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">0.7</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    frequencyPenalty</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">0.5</span></span></code></pre>
<h3 id="per-model-fields"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#per-model-fields"><span class="icon icon-link"></span></a>Per-model fields</h3>
<table>
<thead>
<tr>
<th>Field</th>
<th>Type</th>
<th>Description</th>
</tr>
</thead>
<tbody>
<tr>
<td><code>temperature</code></td>
<td>float</td>
<td>Temperature override for this model</td>
</tr>
<tr>
<td><code>maxTokens</code></td>
<td>int</td>
<td>Max output tokens override</td>
</tr>
<tr>
<td><code>topP</code></td>
<td>float</td>
<td>Top-p override</td>
</tr>
<tr>
<td><code>topK</code></td>
<td>int</td>
<td>Top-k override</td>
</tr>
<tr>
<td><code>frequencyPenalty</code></td>
<td>float</td>
<td>Frequency penalty override</td>
</tr>
<tr>
<td><code>presencePenalty</code></td>
<td>float</td>
<td>Presence penalty override</td>
</tr>
<tr>
<td><code>stopSequences</code></td>
<td>list</td>
<td>Stop sequences override</td>
</tr>
<tr>
<td><code>thinkingLevel</code></td>
<td>string</td>
<td>Thinking level override</td>
</tr>
<tr>
<td><code>systemPrompt</code></td>
<td>string</td>
<td>Per-model system prompt (used when no explicit prompt is set)</td>
</tr>
</tbody>
</table>
<p>Settings from <code>modelSettings</code> and <code>customModels.params</code> act as model-level defaults — explicit CLI flags, <code>KIT_*</code> environment variables, global config values, and SDK <code>Options.*</code> fields all take precedence over them.</p>
<p>When switching models via <code>/model</code> or <code>SetModel()</code>, if the new model has a per-model system prompt and no custom global prompt was set, the per-model prompt automatically replaces the previous one.</p>
<h3 id="precedence-summary"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#precedence-summary"><span class="icon icon-link"></span></a>Precedence summary</h3>
<p>For the generation and provider parameters documented above, the resolved value at runtime comes from the first source that sets it:</p>
<ol>
<li>CLI flag (e.g. <code>--max-tokens</code>, <code>--temperature</code>, <code>--provider-api-key</code>)</li>
<li>SDK <code>Options.X</code> when embedding Kit as a library (<code>kit.Options.MaxTokens</code>, <code>Temperature</code>, <code>ProviderAPIKey</code>, etc.)</li>
<li><code>KIT_*</code> environment variable (<code>KIT_MAX_TOKENS</code>, <code>KIT_TEMPERATURE</code>, ...)</li>
<li><code>.kit.yml</code> / <code>.kit.yaml</code> / <code>.kit.json</code> (project-local, then global)</li>
<li>Per-model defaults (<code>modelSettings[provider/model]</code> / <code>customModels[...].params</code>)</li>
<li>Provider-level defaults (e.g. Anthropic's own temperature default)</li>
<li>SDK last-resort floor — currently an 8192 output-token ceiling matching the CLI <code>--max-tokens</code> default, auto-raised per-model up to 32768 when the model's catalog ceiling is higher</li>
</ol>
<p>See the <a href="/sdk/options">SDK options reference</a> for the full list of <code>kit.Options</code> fields that map to these keys.</p>
<h2 id="theme-configuration"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#theme-configuration"><span class="icon icon-link"></span></a>Theme configuration</h2>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D"># Inline partial overrides (unspecified fields inherit from default)</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">theme</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">  primary</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    light</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"#8839ef"</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    dark</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"#cba6f7"</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">  error</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">    dark</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"#FF0000"</span></span></code></pre>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D"># Reference external theme file</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">theme</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"./themes/my-custom-theme.yml"</span></span></code></pre>
<p>See <a href="/themes">Themes</a> for the full theme file format, built-in themes, and the extension theme API.</p>
<h2 id="preferences-persistence"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#preferences-persistence"><span class="icon icon-link"></span></a>Preferences persistence</h2>
<p>Kit automatically saves your UI preferences across sessions to <code>~/.config/kit/preferences.yml</code>:</p>
<ul>
<li><strong>Theme</strong> — Set via <code>/theme &lt;name&gt;</code> or <code>ctx.SetTheme()</code></li>
<li><strong>Model</strong> — Set via <code>/model &lt;name&gt;</code> or the model selector</li>
<li><strong>Thinking level</strong> — Set via <code>/thinking &lt;level&gt;</code> or Shift+Tab cycling</li>
</ul>
<p>These preferences are restored on next launch. Precedence (highest to lowest):</p>
<ol>
<li>CLI flags (<code>--model</code>, <code>--thinking-level</code>)</li>
<li>Config file (<code>model:</code>, <code>thinking-level:</code>)</li>
<li>Saved preferences (<code>~/.config/kit/preferences.yml</code>)</li>
<li>Default values</li>
</ol>`,headings:[{depth:2,text:`Basic configuration`,id:`basic-configuration`},{depth:2,text:`All configuration keys`,id:`all-configuration-keys`},{depth:2,text:`Model-specific reasoning levels`,id:`model-specific-reasoning-levels`},{depth:2,text:`Environment variables`,id:`environment-variables`},{depth:2,text:`MCP server configuration`,id:`mcp-server-configuration`},{depth:3,text:`MCP server fields`,id:`mcp-server-fields`},{depth:3,text:`MCP skills`,id:`mcp-skills`},{depth:3,text:`MCP tasks (long-running tools)`,id:`mcp-tasks-long-running-tools`},{depth:2,text:`Provider overrides`,id:`provider-overrides`},{depth:3,text:`Provider override fields`,id:`provider-override-fields`},{depth:2,text:`Custom models`,id:`custom-models`},{depth:3,text:`Custom model fields`,id:`custom-model-fields`},{depth:2,text:`Per-model settings`,id:`per-model-settings`},{depth:3,text:`Per-model fields`,id:`per-model-fields`},{depth:3,text:`Precedence summary`,id:`precedence-summary`},{depth:2,text:`Theme configuration`,id:`theme-configuration`},{depth:2,text:`Preferences persistence`,id:`preferences-persistence`}],raw:'\n# Configuration\n\nKit looks for configuration in the following locations, in order of priority:\n\n1. CLI flags\n2. Environment variables (with `KIT_` prefix)\n3. `./.kit.json` / `./.kit.yaml` / `./.kit.yml` (project-local)\n4. `$XDG_CONFIG_HOME/kit/kit.json` / `kit.yaml` / `kit.yml` (XDG global)\n5. `~/.kit.json` / `~/.kit.yaml` / `~/.kit.yml` (legacy global)\n\nWhen `XDG_CONFIG_HOME` is empty or unset, the XDG directory is\n`$HOME/.config/kit`. A nonempty value replaces that fallback on all platforms.\nWithin each directory, Kit selects one file: JSON before YAML before YML.\n\nKit merges all discovered files, including both global files: project settings\nwin over XDG settings, which win over legacy home settings. Nested maps such as\n`customModels` combine; lists and scalars replace. A same-named MCP server replaces\nthe lower-priority server definition whole, so fields from different definitions\ndo not mix. Relative config paths use the directory of the file that defined the\ntop-level key.\n\n`--config` (SDK: `WithConfigFile`) loads only the named file, without discovery or\ntemplate creation. `--bare` skips project config but loads both global sources.\nSDK `SkipConfig` / `Isolated` skips all config files; `KIT_*` overrides still apply.\n\nYou can create the XDG file yourself. Kit does not create or migrate it. On first\nCLI use, Kit creates a commented `~/.kit.yml` template only when neither global\nsource exists. SDK initialization never creates a global config file.\n\n## Basic configuration\n\nCreate `~/.kit.yml`:\n\n```yaml\nmodel: anthropic/claude-sonnet-latest\nmax-tokens: 8192\ntemperature: 0.7\nstream: true\n```\n\n## All configuration keys\n\n| Key | Type | Default | Description |\n|-----|------|---------|-------------|\n| `model` | string | `anthropic/claude-sonnet-latest` | Model to use (provider/model format) |\n| `decision-model` | string | — | Default [decision model](/sdk/decisions) for extension `ctx.Decide` calls and SDK `Kit.Decide` when a request names no model (provider/model format). Kit warns at startup when the value is not a decision model, except for a provider that an SDK [decision provider factory](/sdk/decisions#custom-decision-providers) handles. Also `--decision-model` or `KIT_DECISION_MODEL`. |\n| `max-tokens` | int | `8192` | Base cap for output tokens. Auto-raised per-model up to 32768 when the model\'s catalog ceiling is higher and no explicit value is set. Use [`modelSettings[provider/model].maxTokens`](#per-model-settings) to override per-model. |\n| `temperature` | float | `0.7` | Randomness 0.0–1.0 |\n| `top-p` | float | `0.95` | Nucleus sampling 0.0–1.0 |\n| `top-k` | int | `40` | Limit top K tokens |\n| `stream` | bool | `true` | Enable streaming output |\n| `debug` | bool | `false` | Enable debug logging |\n| `compact` | bool | `false` | Enable compact output mode |\n| `system-prompt` | string | — | System prompt text or file path |\n| `max-steps` | int | `0` | Maximum agent steps (0 = unlimited) |\n| `max-subagents` | int | `10` | Maximum concurrent subagents the agent can run (0 = unlimited, -1 to disable) |\n| `max-nested-subagents` | int | `3` | Maximum concurrent nested subagents a subagent can run (0 = unlimited, -1 to disable) |\n| `thinking-level` | string | `off` | Model-specific reasoning effort. `/thinking` lists catalog choices; explicit unsupported CLI/SDK values return an error. `off` omits effort; `none` is literal. |\n| `provider-api-key` | string | — | API key for the provider |\n| `provider-url` | string | — | Base URL for provider API |\n| `provider-wire` | string | — | Wire protocol for auto-routed providers: `openai`, `openai-compat`, `anthropic`, `google` (see [Provider overrides](#provider-overrides)) |\n| `tls-skip-verify` | bool | `false` | Skip TLS certificate verification |\n| `frequency-penalty` | float | `0.0` | Penalize frequent tokens (0.0–2.0) |\n| `presence-penalty` | float | `0.0` | Penalize present tokens (0.0–2.0) |\n| `stop-sequences` | list | — | Custom stop sequences |\n| `theme` | object or string | — | UI theme ([inline overrides or file path](/themes)) |\n| `program-status` | bool | `true` | Tell the terminal what the interactive UI does (idle, working, blocked, done, error) with [program status reports](/advanced/program-status) (OSC 7501). A terminal that does not know the sequence ignores it |\n| `prompt-templates` | bool | `true` | Enable prompt template loading |\n| `prompt-template` | string | — | Specific template to load by name |\n| `no-skills` | bool | `false` | Disable skill loading (auto-discovery and explicit) |\n| `no-agents` | bool | `false` | Disable named agent discovery ([built-ins and definition files](/advanced/subagents#named-agents)) |\n| `skill` | list | — | Explicit skill files or directories to load (disables auto-discovery) |\n| `skills-dir` | string | — | Scan this directory directly for skills (overrides auto-discovery; not treated as a parent of `.agents`/`.kit`) |\n| `skill-disable` | list | — | Skill names to hide from the model catalog (still usable via `/<name>`) |\n\nThe built-in system prompt relies on the supplied tool definitions rather than\npromising a fixed tool list. Excluding core tools does not require a replacement\n`system-prompt`. Custom prompts remain the author\'s responsibility: Kit does not\nrewrite them when tools are filtered.\n\n## Model-specific reasoning levels\n\nCatalog effort names are preserved exactly, including `xhigh`, `max`, and future\nvalues. Without graded metadata the default ladder is `off`, `none`, `minimal`,\n`low`, `medium`, `high`, `xhigh`. Unknown OpenAI-compatible endpoints may accept\nother explicit strings. An adapter that cannot encode the selection returns an\nerror rather than silently dropping it. Token-budget controls remain finite.\n\nDeclare custom endpoint capabilities with `reasoningLevels` (YAML or JSON):\n\n```yaml\ncustomModels:\n  jundot-qwen:\n    name: Qwen3.8-27B\n    baseUrl: http://localhost:8000/v1\n    apiModelName: Qwen3.8-27B-oQ6e-fp16-mtp\n    reasoning: true\n    reasoningLevels: [low, medium, xhigh]\n    limit:\n      context: 262144\n      output: 32768\n```\n\nA non-empty list requires `reasoning: true`; blank, non-string, and reserved\n`off` entries are invalid. Invalid models are excluded with a warning. Order is\npreserved and duplicates removed. Omitted/empty lists keep capabilities unknown.\n`params.thinkingLevel` and `modelSettings` remain defaults, not capability lists.\n`off` omits the field, which does not guarantee that the provider stops reasoning.\nThe TUI reports substitutions; explicit CLI/SDK invalid selections fail before\nnetwork I/O. There are no effort translation maps.\n\n## Environment variables\n\nAny configuration key can be set via environment variable with the `KIT_` prefix. Hyphens become underscores:\n\n```bash\nexport KIT_MODEL="openai/gpt-4o"\nexport KIT_MAX_TOKENS="8192"\nexport KIT_TEMPERATURE="0.5"\n```\n\nProvider API keys use their own environment variables:\n\n```bash\nexport ANTHROPIC_API_KEY="sk-..."\nexport OPENAI_API_KEY="sk-..."\nexport GOOGLE_API_KEY="..."\n```\n\nA few environment variables are read directly and have no `.kit.yml`\nequivalent:\n\n| Variable | Effect |\n|----------|--------|\n| `KIT_SYSTEM_EXTENSIONS_DIR` | Overrides the system-wide extension directories, separated by the platform list separator (`:` on Unix, `;` on Windows). Empty disables system-wide discovery. See [Loading Extensions](/extensions/loading#system-wide-extensions). |\n\n## MCP server configuration\n\nAdd external MCP servers to your `.kit.yml`:\n\n```yaml\nmcpServers:\n  filesystem:\n    type: local\n    command: ["npx", "-y", "@modelcontextprotocol/server-filesystem", "/path/to/allowed"]\n    environment:\n      LOG_LEVEL: "info"\n    allowedTools: ["read_file", "write_file"]\n    excludedTools: ["delete_file"]\n\n  search:\n    type: remote\n    url: "https://mcp.example.com/search"\n\n  pubmed:\n    type: remote\n    url: "https://pubmed.mcp.example.com"\n    noOAuth: true  # skip OAuth for public servers\n    headers:\n      - "ApiKey: ${env://API_KEY}"              # required env var\n      - "X-Tenant: ${env://TENANT_ID:-default}" # with fallback default\n\n  builds:\n    type: remote\n    url: "https://builds.mcp.example.com"\n    tasksMode: always  # always run tools/call as async tasks (Phase 1 MVP)\n```\n\nDuring startup, failed mandatory tool discovery releases only that server\'s\nconnection. Other successfully loaded servers remain available. If all configured\nservers fail, loading returns the existing aggregate error. Optional prompts and\nresources discovery remains best-effort. For retry, zero-tool removal, and\nabsent-name error behavior, see [Dynamic MCP servers](/sdk/overview#dynamic-mcp-servers).\n\n### MCP server fields\n\n| Field | Type | Description |\n|-------|------|-------------|\n| `type` | string | `local` (stdio) or `remote` (streamable HTTP) |\n| `command` | list | Command and args for local servers |\n| `environment` | map | Environment variables for the server process |\n| `url` | string | URL for remote servers |\n| `allowedTools` | list | Whitelist of tool names to expose |\n| `excludedTools` | list | Blacklist of tool names to hide |\n| `disableSkills` | bool | Set to `true` to skip skill discovery for this server. The default is `false`. |\n| `allowedSkills` | list | Expose only the specified skills from this server. |\n| `excludedSkills` | list | Hide the specified skills from this server. |\n| `noOAuth` | bool | Skip OAuth for this server (for public servers that don\'t require auth) |\n| `headers` | list of strings | HTTP headers to attach to every request, each as a `"Key: Value"` string. Values support env-substitution: `${env://VAR}` or `${env://VAR:-default}`. |\n| `tasksMode` | string | When to augment `tools/call` with MCP task metadata: `auto` (default — only when the server advertises task support), `never`, or `always`. See [MCP tasks](#mcp-tasks-long-running-tools). |\n\nA legacy format with `transport`, `args`, and `env` fields is also supported; `headers` works in both the current and legacy formats.\n\nFor a one-off server without a config file, pass `--mcp \'name=command args...\'`\nor `--mcp \'name=https://... -H "Key: Value"\'` on the command line. See\n[CLI flags](/cli/flags#one-off-mcp-servers).\n\n### MCP skills\n\nKit automatically discovers skills when it connects to an MCP server that\nprovides them. Discovery adds skills to the catalog. It does not activate\nor install them on your machine.\n\nUse the original skill names from the server in `.kit.yml`, without the\nserver prefix. Use either `allowedSkills` or `excludedSkills` for a server,\nnot both. These settings are separate from the tool filters.\n\n```yaml\nmcpServers:\n  docs:\n    type: remote\n    url: "https://docs.example.com/mcp"\n    allowedSkills: ["style-guide", "release-notes"]\n  builds:\n    type: remote\n    url: "https://builds.example.com/mcp"\n    excludedSkills: ["deploy"]\n  search:\n    type: remote\n    url: "https://search.example.com/mcp"\n    disableSkills: true\n```\n\nKit adds the server name as a prefix so you can distinguish skills with the\nsame name. To [activate an MCP skill](/cli/commands#mcp-skills), use the full\nname from the catalog.\n\n### MCP tasks (long-running tools)\n\nKit advertises [MCP task support](https://modelcontextprotocol.io/specification/2025-11-25/basic/utilities/tasks)\nduring `initialize` so servers can respond to `tools/call` with a\n`CreateTaskResult` (a task ID + `working` status) instead of blocking until\nthe operation finishes. Kit then polls `tasks/get` / `tasks/result` until the\ntask reaches a terminal state, and best-effort `tasks/cancel`s on context\ncancellation.\n\nThis avoids HTTP/SSE proxy timeouts on long builds, deploys, and batch jobs,\nand lets the user/agent abort cleanly with Ctrl-C.\n\n**Per-server `tasksMode`:**\n\n| Value | Behaviour |\n|-------|-----------|\n| `auto` (default) | Augment `tools/call` with task metadata only when the server advertised `tasks/toolCalls` capability. Servers that don\'t advertise it run synchronously, exactly as before. |\n| `never` | Always issue `tools/call` synchronously, regardless of server capability. |\n| `always` | Always opt into task augmentation, even when the server didn\'t advertise the capability. The server may still respond synchronously — this just expresses client intent unconditionally. |\n\nDefaults are safe: any existing MCP server keeps its previous behaviour\nbit-for-bit. SDK consumers can also override the mode programmatically and\nplug in a progress callback — see [SDK options](/sdk/options#mcp-tasks).\n\n## Provider overrides\n\nDeclare or patch providers in the model registry with the `providers` section. Use it to fix a wire protocol the model database routes wrongly, or to define an entirely new provider (such as an internal LLM gateway) that the database doesn\'t know about:\n\n```yaml\nproviders:\n  # Patch the wire protocol of a known provider\n  minimax:\n    wire: anthropic\n\n  # Declare a brand-new provider\n  corp-llm:\n    name: "Corp LLM Gateway"\n    wire: anthropic\n    baseUrl: "https://llm.internal.corp/api"\n    apiKeyEnv: [CORP_LLM_KEY, LLM_GATEWAY_KEY]\n    headers:\n      X-Team: platform\n```\n\n```bash\nkit --model corp-llm/claude-sonnet-4-5 "Hello"\n```\n\n### Provider override fields\n\n| Field | Type | Description |\n|-------|------|-------------|\n| `name` | string | Display name for the provider |\n| `wire` | string | Wire protocol: `openai` (Responses API), `openai-compat` (chat completions), `anthropic`, or `google` |\n| `baseUrl` | string | API base URL |\n| `apiKeyEnv` | list | Environment variable names tried in order when resolving the API key |\n| `headers` | map | Default HTTP headers added to every request |\n| `region` | string | Location for `google-vertex` and `google-vertex-anthropic`. Takes precedence over the region environment variables. See [Google Vertex](/providers#google-vertex). A Bedrock region is stored with its key, see [AWS Bedrock](/providers#aws-bedrock) |\n| `project` | string | Google Cloud project for `google-vertex` and `google-vertex-anthropic`. Takes precedence over the project environment variables |\n\nAll fields are optional. Non-empty fields override the model database; unset fields inherit the database values. An invalid `wire` value causes the whole override to be skipped with a warning. Wire resolution precedence: `--provider-wire` flag > `providers` config > the database\'s own routing.\n\nUnlike [custom models](#custom-models) (which define individual models under the `custom` provider, always on the OpenAI-compatible wire), provider overrides operate at the provider level and support all four wire protocols. See [Auto-routed providers](/providers#auto-routed-providers) for how routing works.\n\n## Custom models\n\nDefine custom models in your `.kit.yml` for use with the `custom` provider. This is useful for self-hosted models or API endpoints not in the built-in database (for non-OpenAI wire protocols or provider-level declarations, use [provider overrides](#provider-overrides) instead):\n\n```yaml\ncustomModels:\n  my-model:\n    name: "My Custom Model"\n    baseUrl: "http://localhost:8080/v1"\n    apiKey: "my-secret-key"\n    apiModelName: "gpt-4-turbo"\n    reasoning: true\n    temperature: true\n    cost:\n      input: 0.002\n      output: 0.004\n    limit:\n      context: 128000\n      output: 32000\n```\n\n### Custom model fields\n\n| Field | Type | Required | Description |\n|-------|------|----------|-------------|\n| `name` | string | Yes | Display name for the model |\n| `baseUrl` | string | No | Per-model base URL override; when set, `--provider-url` is not required |\n| `apiKey` | string | No | Per-model API key override |\n| `apiModelName` | string | No | Overrides the model identifier sent in API requests; defaults to the config key |\n| `reasoning` | bool | No | Whether the model supports reasoning/thinking |\n| `temperature` | bool | No | Whether the model supports temperature adjustment |\n| `cost.input` | float | No | Cost per 1K input tokens |\n| `cost.output` | float | No | Cost per 1K output tokens |\n| `limit.context` | int | Yes | Maximum context window in tokens |\n| `limit.output` | int | No | Maximum output tokens |\n\nUse with a per-model `baseUrl` (no `--provider-url` needed):\n\n```bash\nkit --model custom/my-model "Hello"\n```\n\nOr override the base URL at runtime:\n\n```bash\nkit --provider-url "http://localhost:8080/v1" --model custom/my-model "Hello"\n```\n\nWhen `--provider-url` is specified without `--model`, Kit defaults to `custom/custom` which has zero cost tracking and a 262K context window.\n\n## Per-model settings\n\nOverride generation parameters and system prompt on a per-model basis using `modelSettings`:\n\n```yaml\nmodelSettings:\n  anthropic/claude-sonnet-4-5-20250929:\n    temperature: 0.3\n    maxTokens: 8192\n    systemPrompt: "You are a concise coding assistant."\n  openai/gpt-4o:\n    temperature: 0.7\n    frequencyPenalty: 0.5\n```\n\n### Per-model fields\n\n| Field | Type | Description |\n|-------|------|-------------|\n| `temperature` | float | Temperature override for this model |\n| `maxTokens` | int | Max output tokens override |\n| `topP` | float | Top-p override |\n| `topK` | int | Top-k override |\n| `frequencyPenalty` | float | Frequency penalty override |\n| `presencePenalty` | float | Presence penalty override |\n| `stopSequences` | list | Stop sequences override |\n| `thinkingLevel` | string | Thinking level override |\n| `systemPrompt` | string | Per-model system prompt (used when no explicit prompt is set) |\n\nSettings from `modelSettings` and `customModels.params` act as model-level defaults — explicit CLI flags, `KIT_*` environment variables, global config values, and SDK `Options.*` fields all take precedence over them.\n\nWhen switching models via `/model` or `SetModel()`, if the new model has a per-model system prompt and no custom global prompt was set, the per-model prompt automatically replaces the previous one.\n\n### Precedence summary\n\nFor the generation and provider parameters documented above, the resolved value at runtime comes from the first source that sets it:\n\n1. CLI flag (e.g. `--max-tokens`, `--temperature`, `--provider-api-key`)\n2. SDK `Options.X` when embedding Kit as a library (`kit.Options.MaxTokens`, `Temperature`, `ProviderAPIKey`, etc.)\n3. `KIT_*` environment variable (`KIT_MAX_TOKENS`, `KIT_TEMPERATURE`, ...)\n4. `.kit.yml` / `.kit.yaml` / `.kit.json` (project-local, then global)\n5. Per-model defaults (`modelSettings[provider/model]` / `customModels[...].params`)\n6. Provider-level defaults (e.g. Anthropic\'s own temperature default)\n7. SDK last-resort floor — currently an 8192 output-token ceiling matching the CLI `--max-tokens` default, auto-raised per-model up to 32768 when the model\'s catalog ceiling is higher\n\nSee the [SDK options reference](/sdk/options) for the full list of `kit.Options` fields that map to these keys.\n\n## Theme configuration\n\n```yaml\n# Inline partial overrides (unspecified fields inherit from default)\ntheme:\n  primary:\n    light: "#8839ef"\n    dark: "#cba6f7"\n  error:\n    dark: "#FF0000"\n```\n\n```yaml\n# Reference external theme file\ntheme: "./themes/my-custom-theme.yml"\n```\n\nSee [Themes](/themes) for the full theme file format, built-in themes, and the extension theme API.\n\n## Preferences persistence\n\nKit automatically saves your UI preferences across sessions to `~/.config/kit/preferences.yml`:\n\n- **Theme** — Set via `/theme <name>` or `ctx.SetTheme()`\n- **Model** — Set via `/model <name>` or the model selector\n- **Thinking level** — Set via `/thinking <level>` or Shift+Tab cycling\n\nThese preferences are restored on next launch. Precedence (highest to lowest):\n1. CLI flags (`--model`, `--thinking-level`)\n2. Config file (`model:`, `thinking-level:`)\n3. Saved preferences (`~/.config/kit/preferences.yml`)\n4. Default values\n'};export{e as default};