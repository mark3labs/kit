var e={frontmatter:{title:`Subagents`,description:`Multi-agent orchestration with Kit subagents.`,hidden:!1,toc:!0,ogImage:`/og-image.png`,draft:!1},html:`<h1 id="subagents"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#subagents"><span class="icon icon-link"></span></a>Subagents</h1>
<p>Kit supports multi-agent orchestration through both subprocess spawning and in-process subagents. The built-in status bar above the parent activity line shows active runs and recent results.</p>
<h2 id="subprocess-pattern"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#subprocess-pattern"><span class="icon icon-link"></span></a>Subprocess pattern</h2>
<p>Spawn Kit as a subprocess for isolated agent execution:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#6F42C1;--shiki-dark:#B392F0">kit</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> "Analyze codebase"</span><span style="color:#005CC5;--shiki-dark:#79B8FF"> \\</span></span>
<span class="line"><span style="color:#005CC5;--shiki-dark:#79B8FF">    --json</span><span style="color:#005CC5;--shiki-dark:#79B8FF"> \\</span></span>
<span class="line"><span style="color:#005CC5;--shiki-dark:#79B8FF">    --no-session</span><span style="color:#005CC5;--shiki-dark:#79B8FF"> \\</span></span>
<span class="line"><span style="color:#005CC5;--shiki-dark:#79B8FF">    --no-extensions</span><span style="color:#005CC5;--shiki-dark:#79B8FF"> \\</span></span>
<span class="line"><span style="color:#005CC5;--shiki-dark:#79B8FF">    --quiet</span><span style="color:#005CC5;--shiki-dark:#79B8FF"> \\</span></span>
<span class="line"><span style="color:#005CC5;--shiki-dark:#79B8FF">    --model</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> anthropic/claude-haiku-latest</span></span></code></pre>
<p>Key flags for subprocess usage:</p>
<table>
<thead>
<tr>
<th>Flag</th>
<th>Purpose</th>
</tr>
</thead>
<tbody>
<tr>
<td><code>--quiet</code></td>
<td>Stdout only, no TUI</td>
</tr>
<tr>
<td><code>--no-session</code></td>
<td>Ephemeral, no persistence</td>
</tr>
<tr>
<td><code>--no-extensions</code></td>
<td>Prevent recursive extension loading</td>
</tr>
<tr>
<td><code>--json</code></td>
<td>Machine-readable output</td>
</tr>
<tr>
<td><code>--system-prompt</code></td>
<td>Custom system prompt (string or file path)</td>
</tr>
</tbody>
</table>
<p>Positional arguments are the prompt. <code>@file</code> arguments attach file content as context.</p>
<h2 id="built-in-subagent-tool"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#built-in-subagent-tool"><span class="icon icon-link"></span></a>Built-in subagent tool</h2>
<p>Kit includes a built-in <code>subagent</code> tool that the LLM can use to delegate tasks to independent child agents:</p>
<pre><code>subagent(
    task: "Analyze the test files and summarize coverage",
    agent: "explore",                                  // optional named agent
    model: "anthropic/claude-haiku-latest",   // optional
    thinking_level: "low",                             // optional, see below
    system_prompt: "You are a test analysis expert.",  // optional
    timeout_seconds: 300,                              // optional, max 1800
    session_id: "..."                                  // optional, resume a previous subagent
)
</code></pre>
<p>Subagents run as separate in-process Kit instances and inherit the parent's active tools; named-agent presets and tool allowlists can narrow that set further. They can run in parallel.</p>
<h3 id="thinking-level"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#thinking-level"><span class="icon icon-link"></span></a>Thinking level</h3>
<p>A subagent inherits the thinking level of its parent. Thinking levels are model-specific, so the model of a subagent does not always support the level of the parent. Kit resolves the level against the subagent's model:</p>
<table>
<thead>
<tr>
<th>Level</th>
<th>Result</th>
</tr>
</thead>
<tbody>
<tr>
<td>Inherited, and the model supports it</td>
<td>The subagent uses the inherited level</td>
</tr>
<tr>
<td>Inherited, and the model does not support it</td>
<td>The subagent uses the level that the configuration gives to its model (<code>modelSettings</code>, or the <code>params</code> of a custom model). If there is none, it asks for no reasoning effort (<code>off</code>)</td>
</tr>
<tr>
<td>Set with <code>thinking_level</code>, and the model supports it</td>
<td>The subagent uses that level</td>
</tr>
<tr>
<td>Set with <code>thinking_level</code>, and the model does not support it</td>
<td>The call fails before the subagent starts. The error lists the supported levels</td>
</tr>
</tbody>
</table>
<p>Kit does not change an unsupported inherited level to the nearest level, because a higher level costs more and takes longer. Foreground subagents, background subagents and resumed sessions use the same rules. A resumed session resolves the level again on each call.</p>
<p>The tool result gives the model and the thinking level that the subagent used, also when the run failed or was killed. It also says when the subagent replaced an inherited level:</p>
<pre><code>Subagent completed successfully in 12s. (tokens: 1840 in / 212 out)
model: openrouter/deepseek/deepseek-v4.1-flash
thinking_level: off (the model does not support the inherited level "medium")
subagent_session_id: abc123...
</code></pre>
<h3 id="spawning-limits-and-nested-subagents"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#spawning-limits-and-nested-subagents"><span class="icon icon-link"></span></a>Spawning limits and nested subagents</h3>
<p>Kit provides control over subagent concurrency via CLI flags and configuration. When the LLM requests to spawn more subagents than the configured limit, the extra requests are <strong>queued</strong> and will automatically run as active subagents finish their tasks.</p>
<ul>
<li><strong>Root subagents (<code>--max-subagents</code>, default <code>10</code>):</strong> Limits how many concurrent subagents the host agent can run (<code>0</code> for unlimited, <code>-1</code> to disable).</li>
<li><strong>Nested subagents (<code>--max-nested-subagents</code>, default <code>3</code>):</strong> Allows subagents to run nested child subagents concurrently up to the configured limit (<code>0</code> for unlimited, <code>-1</code> to disable nested delegation).</li>
<li><strong>Strict recursion cap:</strong> Nested subagents (depth ≥ 2) have the <code>subagent</code> tool stripped from their toolset and cannot spawn further subagents.</li>
</ul>
<h3 id="subagent-status-bar"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#subagent-status-bar"><span class="icon icon-link"></span></a>Subagent status bar</h3>
<p>The TUI shows a compact status bar above the parent activity line, so you can check child runs without opening their conversations. It includes in-process runs started by the LLM, extensions, or direct SDK calls, not separate Kit subprocesses.</p>
<table>
<thead>
<tr>
<th>Indicator</th>
<th>Run status</th>
</tr>
</thead>
<tbody>
<tr>
<td>Blinking <code>●</code></td>
<td>Starting or running</td>
</tr>
<tr>
<td><code>✓</code></td>
<td>Completed</td>
</tr>
<tr>
<td><code>✗</code></td>
<td>Failed or timed out</td>
</tr>
<tr>
<td><code>■</code></td>
<td>Stopped</td>
</tr>
</tbody>
</table>
<p>Each indicator shows the agent name, or <code>agent</code> when no name is set. Finished runs remain in the bar for 10 seconds after they end. The bar disappears when there are no active or recent runs. This display limit does not remove retained history: older runs remain available in the picker until history retention removes them.</p>
<h3 id="inspecting-subagent-conversations"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#inspecting-subagent-conversations"><span class="icon icon-link"></span></a>Inspecting subagent conversations</h3>
<p>The native subagent inspector shows a subagent run in place of the parent conversation, with the same view as the parent: streamed text and reasoning, live shell output, tool results, and the activity row with the current tool and the elapsed time. Run <code>/subagents</code> to open the inspector on the newest retained run.</p>
<p>To choose a different run, press <code>Ctrl+Alt+A</code> while composing a prompt or while the parent agent works. The picker lists active and retained finished runs with their agent name, status, model, and first prompt line when available. Use Up/Down to choose a run and Enter to inspect it. Esc closes the picker without cancelling the parent turn. The status bar shows the shortcut when space permits, but the shortcut also works when the bar is hidden.</p>
<p>The inspector opens on the chosen run and shows siblings with the same <code>ParentSessionID</code>. Kit keeps a view for each run from the start of the run, so the inspector updates live and the parent conversation continues to update behind it. The composer is replaced by a bar with the agent name, the run status, the model, and the keys of the inspector. If a parent dialog opens (for example an extension prompt or a password prompt), Kit returns to the parent conversation. If no runs are retained, Kit shows <code>No retained subagent runs.</code> instead of opening the picker or inspector.</p>
<table>
<thead>
<tr>
<th>Key</th>
<th>Action</th>
</tr>
</thead>
<tbody>
<tr>
<td>Left / Right</td>
<td>Switch between sibling runs</td>
</tr>
<tr>
<td>Up / Down</td>
<td>Scroll one line</td>
</tr>
<tr>
<td>Page Up / Page Down</td>
<td>Scroll one page</td>
</tr>
<tr>
<td>Home / End</td>
<td>Go to the start / end</td>
</tr>
<tr>
<td>Esc</td>
<td>Return to the parent conversation</td>
</tr>
<tr>
<td>Ctrl+K</td>
<td>Stop the selected run if it is still active</td>
</tr>
</tbody>
</table>
<p>The conversation is read-only: you cannot send a follow-up prompt from this view. Stopping a run is still available. The inspector uses in-memory run history, not saved session files: it retains up to 100 finished runs plus all active runs, with up to 500 event records per run. Adjacent text, reasoning, and tool output chunks can be combined into one record. A warning shows when earlier event records have been dropped. Restarting Kit does not restore this history, and resuming a child session does not load its earlier transcript into the inspector.</p>
<h3 id="command-compatibility"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#command-compatibility"><span class="icon icon-link"></span></a>Command compatibility</h3>
<p><code>/subagent-sessions</code> and its alias <code>/agents</code> have been removed. Use <code>/subagents</code> or <code>Ctrl+Alt+A</code> instead. <code>/subagents</code> always opens the built-in inspector; an extension registered under that name no longer takes precedence.</p>
<p>The <code>subagent-monitor.go</code> example now uses <code>/subagent-monitor</code> for its transcript overlay. Its <code>Ctrl+Alt+S</code> shortcut is unchanged. Custom extensions that used <code>/subagents</code> must choose a different command name to remain accessible.</p>
<h3 id="killing-a-running-subagent"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#killing-a-running-subagent"><span class="icon icon-link"></span></a>Killing a running subagent</h3>
<p>In the TUI, run <code>/kill-subagent</code> (alias <code>/ks</code>) while subagents run. A picker shows each running subagent with its agent name, run time, model and task. Select one and press Enter to stop it. The <code>subagent</code> tool call then returns this result to the parent agent:</p>
<pre><code>Subagent was killed by the user after 28s. It did not complete its task. Do not start it again unless the user asks you to.
</code></pre>
<p>After this text, the result has the <code>model:</code> line of the subagent and, if the subagent had started, its <code>thinking_level:</code> line (see <a href="#thinking-level">Thinking level</a>).</p>
<p>The parent turn continues. Esc closes the picker and does not cancel the turn. The picker lists all in-process subagents, including subagents that extensions start with <code>SpawnSubagent</code>.</p>
<h2 id="session-linking-and-resuming"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#session-linking-and-resuming"><span class="icon icon-link"></span></a>Session linking and resuming</h2>
<p>Subagent runs are session-backed by default, and their sessions are linked to the parent in both directions:</p>
<ul>
<li><strong>Parent → child</strong>: every successful <code>subagent</code> tool call returns the child's session ID as a <code>subagent_session_id: &lt;id&gt;</code> line in the tool-result text and as <code>subagent_session_id</code> in client metadata (also <code>SubagentResult.SessionID</code> in the SDK).</li>
<li><strong>Child → parent</strong>: when the parent is running with a persisted session, the child session's header records <code>parent_session_id</code> (the parent's session UUID), <code>parent_session</code> (the parent's file path), and <code>subagent_task</code> (the original task prompt), so viewers can navigate delegated work as a session tree.</li>
</ul>
<p>Passing a previous run's <code>subagent_session_id</code> back via the <code>session_id</code> parameter resumes that child session instead of starting fresh — the subagent keeps its accumulated context (files read, findings, state), making iterative delegation cheap:</p>
<pre><code>subagent(task: "Research how session persistence works")
→ Subagent completed successfully in 12s.
  model: anthropic/claude-haiku-latest
  thinking_level: low
  subagent_session_id: abc123...

  Result:
  ...

subagent(task: "Now check how it handles errors", session_id: "abc123...")
→ follow-up runs in the same child session, reusing its context
</code></pre>
<p>Copy the exact returned ID into <code>session_id</code>; do not use a run ID or tool call ID. The ID line appears before the result body, so truncating a long child response does not remove it. Client metadata is available to the UI and SDK, but is not sent to the model. Including the ID in the text lets the model resume the child and keeps the ID in saved parent conversation history after Kit restarts. Existing metadata consumers and SDK calls are unchanged.</p>
<p>Resumed sessions keep their original parent link; an unknown <code>session_id</code> is an error and fails before the child starts. If an older saved tool result has no ID line, use the child session's header ID or a previously recorded <code>SubagentResult.SessionID</code>; do not guess an ID. Resuming requires the saved child session to remain available and is incompatible with ephemeral (<code>NoSession</code>) runs.</p>
<h2 id="named-agents"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#named-agents"><span class="icon icon-link"></span></a>Named agents</h2>
<p>Named agents are reusable subagent presets defined in markdown files. They are advertised in the <code>subagent</code> tool description, so the LLM can delegate to the right specialist by name — with a preset system prompt, model, tool allowlist, temperature, and timeout.</p>
<h3 id="definition-files"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#definition-files"><span class="icon icon-link"></span></a>Definition files</h3>
<p>The filename (minus <code>.md</code>) is the agent name; YAML frontmatter configures it; the markdown body is the system prompt:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">---</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">description</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">Reviews code for quality and best practices</span><span style="color:#6A737D;--shiki-dark:#6A737D">   # required</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">model</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">anthropic/claude-sonnet-4</span><span style="color:#6A737D;--shiki-dark:#6A737D">                           # optional model override</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">tools</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: [</span><span style="color:#032F62;--shiki-dark:#9ECBFF">read</span><span style="color:#24292E;--shiki-dark:#E1E4E8">, </span><span style="color:#032F62;--shiki-dark:#9ECBFF">grep</span><span style="color:#24292E;--shiki-dark:#E1E4E8">, </span><span style="color:#032F62;--shiki-dark:#9ECBFF">find</span><span style="color:#24292E;--shiki-dark:#E1E4E8">, </span><span style="color:#032F62;--shiki-dark:#9ECBFF">ls</span><span style="color:#24292E;--shiki-dark:#E1E4E8">]                              </span><span style="color:#6A737D;--shiki-dark:#6A737D"># optional tool allowlist</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">temperature</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">0.1</span><span style="color:#6A737D;--shiki-dark:#6A737D">                                           # optional</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">timeout</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">300</span><span style="color:#6A737D;--shiki-dark:#6A737D">                                               # optional, seconds</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">hidden</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">false</span><span style="color:#6A737D;--shiki-dark:#6A737D">                                              # optional: resolvable but not advertised</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">disabled</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">false</span><span style="color:#6A737D;--shiki-dark:#6A737D">                                            # optional: remove this agent (and anything it shadows)</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">---</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">You are in code review mode. Focus on correctness, security, and</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">maintainability. Report findings with file paths and line references.</span></span></code></pre>
<h3 id="discovery-and-precedence"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#discovery-and-precedence"><span class="icon icon-link"></span></a>Discovery and precedence</h3>
<p>Definitions are discovered from (highest to lowest precedence):</p>
<table>
<thead>
<tr>
<th>Location</th>
<th>Scope</th>
</tr>
</thead>
<tbody>
<tr>
<td><code>&lt;project&gt;/.agents/agents/*.md</code></td>
<td>Project-local (cross-client convention)</td>
</tr>
<tr>
<td><code>&lt;project&gt;/.kit/agents/*.md</code></td>
<td>Project-local (Kit-specific)</td>
</tr>
<tr>
<td><code>~/.config/kit/agents/*.md</code></td>
<td>User-level (<code>$XDG_CONFIG_HOME</code> aware)</td>
</tr>
<tr>
<td>Built-in</td>
<td>Ships with Kit</td>
</tr>
</tbody>
</table>
<p>Higher-precedence definitions override lower ones by name, so a project can replace — or disable via <code>disabled: true</code> — a built-in or user-level agent.</p>
<p>Two built-in agents ship with Kit:</p>
<table>
<thead>
<tr>
<th>Agent</th>
<th>Tools</th>
<th>Purpose</th>
</tr>
</thead>
<tbody>
<tr>
<td><code>general</code></td>
<td>all tools</td>
<td>General-purpose research and multi-step task execution</td>
</tr>
<tr>
<td><code>explore</code></td>
<td><code>read</code>, <code>grep</code>, <code>find</code>, <code>ls</code></td>
<td>Read-only codebase exploration</td>
</tr>
</tbody>
</table>
<h3 id="tool-allowlists"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#tool-allowlists"><span class="icon icon-link"></span></a>Tool allowlists</h3>
<p>An agent without a <code>tools:</code> list gets the default subagent tool set (including <code>subagent</code> if nested subagents are enabled and depth &lt; 2). With a <code>tools:</code> allowlist, the subagent is restricted to exactly those tools — a read-only <code>explore</code>-style agent cannot edit files or run commands. Explicit <code>model</code> / <code>system_prompt</code> / <code>timeout_seconds</code> arguments in the tool call override the agent's presets.</p>
<p>Disable named-agent discovery entirely with <code>--no-agents</code>, the <code>no-agents</code> config key, or <code>KIT_NO_AGENTS=true</code>.</p>
<p><code>--no-skills</code> and <code>--no-agents</code> also apply to the subagents that the <code>subagent</code> tool starts.</p>
<h2 id="extension-subagents"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#extension-subagents"><span class="icon icon-link"></span></a>Extension subagents</h2>
<p>Extensions can spawn subagents programmatically:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">_, result, err </span><span style="color:#D73A49;--shiki-dark:#F97583">:=</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> ctx.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SpawnSubagent</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#6F42C1;--shiki-dark:#B392F0">ext</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SubagentConfig</span><span style="color:#24292E;--shiki-dark:#E1E4E8">{</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    Prompt:       </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"Review this code for security issues"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">,</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    Model:        </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"anthropic/claude-sonnet-latest"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">,</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    SystemPrompt: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"You are a security auditor."</span><span style="color:#24292E;--shiki-dark:#E1E4E8">,</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    Blocking:     </span><span style="color:#005CC5;--shiki-dark:#79B8FF">true</span><span style="color:#24292E;--shiki-dark:#E1E4E8">,</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">})</span></span></code></pre>
<p>With <code>Blocking: false</code> (the default), the subagent runs in a background goroutine and <code>SpawnSubagent</code> returns immediately with a non-nil handle (result is nil); use <code>OnComplete</code>/<code>OnEvent</code> callbacks or the handle to observe the run:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">handle, _, err </span><span style="color:#D73A49;--shiki-dark:#F97583">:=</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> ctx.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SpawnSubagent</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#6F42C1;--shiki-dark:#B392F0">ext</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SubagentConfig</span><span style="color:#24292E;--shiki-dark:#E1E4E8">{</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    Prompt: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"Write unit tests for UserService"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">,</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    OnOutput: </span><span style="color:#D73A49;--shiki-dark:#F97583">func</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#E36209;--shiki-dark:#FFAB70">chunk</span><span style="color:#D73A49;--shiki-dark:#F97583"> string</span><span style="color:#24292E;--shiki-dark:#E1E4E8">) {</span></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">        // Live assistant text chunks (e.g. update a widget)</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    },</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    OnComplete: </span><span style="color:#D73A49;--shiki-dark:#F97583">func</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#E36209;--shiki-dark:#FFAB70">result</span><span style="color:#6F42C1;--shiki-dark:#B392F0"> ext</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SubagentResult</span><span style="color:#24292E;--shiki-dark:#E1E4E8">) {</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">        ctx.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SendMessage</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#032F62;--shiki-dark:#9ECBFF">"Subagent finished:</span><span style="color:#005CC5;--shiki-dark:#79B8FF">\\n</span><span style="color:#032F62;--shiki-dark:#9ECBFF">"</span><span style="color:#D73A49;--shiki-dark:#F97583"> +</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> result.Response)</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    },</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">})</span></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">// handle.Kill()   — cancel the running subagent</span></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">// handle.Wait()   — block until completion, returns SubagentResult</span></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">// &lt;-handle.Done() — channel that closes on completion</span></span></code></pre>
<p>Background subagents run in-process (no subprocess): they get their own session, event bus, and agent loop, inherit the parent's active tools minus the <code>subagent</code> tool, and do not load extensions. Sessions are persisted by default; set <code>NoSession: true</code> for ephemeral runs.</p>
<p>Set <code>SessionID</code> to a previous run's <code>SubagentResult.SessionID</code> to resume that subagent's session for follow-up prompts, and <code>ParentSessionID</code> to override the parent link recorded in the child session's header (it defaults to the host's active persisted session — see <a href="#session-linking-and-resuming">Session linking and resuming</a>).</p>
<h3 id="monitoring-subagents-from-extensions"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#monitoring-subagents-from-extensions"><span class="icon icon-link"></span></a>Monitoring subagents from extensions</h3>
<p>When the LLM (not the extension itself) spawns a subagent using the <code>subagent</code> tool, extensions can monitor its activity in real-time using three lifecycle event handlers:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">// Track active subagents and display their output</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">var</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> subagentWidgets </span><span style="color:#D73A49;--shiki-dark:#F97583">map</span><span style="color:#24292E;--shiki-dark:#E1E4E8">[</span><span style="color:#D73A49;--shiki-dark:#F97583">string</span><span style="color:#24292E;--shiki-dark:#E1E4E8">]</span><span style="color:#D73A49;--shiki-dark:#F97583">*</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SubagentWidget</span></span>
<span class="line"></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">func</span><span style="color:#6F42C1;--shiki-dark:#B392F0"> Init</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#E36209;--shiki-dark:#FFAB70">api</span><span style="color:#6F42C1;--shiki-dark:#B392F0"> ext</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">API</span><span style="color:#24292E;--shiki-dark:#E1E4E8">) {</span></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">    // Subagent started by the main agent</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    api.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">OnSubagentStart</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#D73A49;--shiki-dark:#F97583">func</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#E36209;--shiki-dark:#FFAB70">e</span><span style="color:#6F42C1;--shiki-dark:#B392F0"> ext</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SubagentStartEvent</span><span style="color:#24292E;--shiki-dark:#E1E4E8">, </span><span style="color:#E36209;--shiki-dark:#FFAB70">ctx</span><span style="color:#6F42C1;--shiki-dark:#B392F0"> ext</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Context</span><span style="color:#24292E;--shiki-dark:#E1E4E8">) {</span></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">        // e.ToolCallID — unique ID for this subagent invocation</span></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">        // e.Task — the task/prompt sent to the subagent</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">        widget </span><span style="color:#D73A49;--shiki-dark:#F97583">:=</span><span style="color:#6F42C1;--shiki-dark:#B392F0"> NewWidget</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(e.ToolCallID, e.Task)</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">        subagentWidgets[e.ToolCallID] </span><span style="color:#D73A49;--shiki-dark:#F97583">=</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> widget</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">        ctx.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SetWidget</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(widget.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Config</span><span style="color:#24292E;--shiki-dark:#E1E4E8">())</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    })</span></span>
<span class="line"></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">    // Real-time streaming from subagent</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    api.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">OnSubagentChunk</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#D73A49;--shiki-dark:#F97583">func</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#E36209;--shiki-dark:#FFAB70">e</span><span style="color:#6F42C1;--shiki-dark:#B392F0"> ext</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SubagentChunkEvent</span><span style="color:#24292E;--shiki-dark:#E1E4E8">, </span><span style="color:#E36209;--shiki-dark:#FFAB70">ctx</span><span style="color:#6F42C1;--shiki-dark:#B392F0"> ext</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Context</span><span style="color:#24292E;--shiki-dark:#E1E4E8">) {</span></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">        // e.ToolCallID — matches the start event</span></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">        // e.ChunkType — "text", "tool_call", "tool_execution_start", "tool_result"</span></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">        // e.Content — text content</span></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">        // e.ToolName — tool name (for tool chunks)</span></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">        // e.IsError — true if tool result failed</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">        widget </span><span style="color:#D73A49;--shiki-dark:#F97583">:=</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> subagentWidgets[e.ToolCallID]</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">        if</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> widget </span><span style="color:#D73A49;--shiki-dark:#F97583">!=</span><span style="color:#005CC5;--shiki-dark:#79B8FF"> nil</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> {</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">            widget.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">AddOutput</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(e)</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">            ctx.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SetWidget</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(widget.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Config</span><span style="color:#24292E;--shiki-dark:#E1E4E8">())</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">        }</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    })</span></span>
<span class="line"></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">    // Subagent completed</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    api.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">OnSubagentEnd</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#D73A49;--shiki-dark:#F97583">func</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#E36209;--shiki-dark:#FFAB70">e</span><span style="color:#6F42C1;--shiki-dark:#B392F0"> ext</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SubagentEndEvent</span><span style="color:#24292E;--shiki-dark:#E1E4E8">, </span><span style="color:#E36209;--shiki-dark:#FFAB70">ctx</span><span style="color:#6F42C1;--shiki-dark:#B392F0"> ext</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Context</span><span style="color:#24292E;--shiki-dark:#E1E4E8">) {</span></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">        // e.Response — final response from subagent</span></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">        // e.ErrorMsg — error message if subagent failed</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">        widget </span><span style="color:#D73A49;--shiki-dark:#F97583">:=</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> subagentWidgets[e.ToolCallID]</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">        if</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> widget </span><span style="color:#D73A49;--shiki-dark:#F97583">!=</span><span style="color:#005CC5;--shiki-dark:#79B8FF"> nil</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> {</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">            widget.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">MarkComplete</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(e.Response, e.ErrorMsg)</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">            ctx.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SetWidget</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(widget.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Config</span><span style="color:#24292E;--shiki-dark:#E1E4E8">())</span></span>
<span class="line"><span style="color:#6F42C1;--shiki-dark:#B392F0">            delete</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(subagentWidgets, e.ToolCallID)</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">        }</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    })</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">}</span></span></code></pre>
<p><strong>Event structs:</strong></p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">type</span><span style="color:#6F42C1;--shiki-dark:#B392F0"> SubagentStartEvent</span><span style="color:#D73A49;--shiki-dark:#F97583"> struct</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> {</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    ToolCallID </span><span style="color:#D73A49;--shiki-dark:#F97583">string</span><span style="color:#6A737D;--shiki-dark:#6A737D">  // Unique ID for this subagent invocation</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    Task       </span><span style="color:#D73A49;--shiki-dark:#F97583">string</span><span style="color:#6A737D;--shiki-dark:#6A737D">  // The task/prompt sent to subagent</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">}</span></span>
<span class="line"></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">type</span><span style="color:#6F42C1;--shiki-dark:#B392F0"> SubagentChunkEvent</span><span style="color:#D73A49;--shiki-dark:#F97583"> struct</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> {</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    ToolCallID </span><span style="color:#D73A49;--shiki-dark:#F97583">string</span><span style="color:#6A737D;--shiki-dark:#6A737D">  // Matches SubagentStartEvent.ToolCallID</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    Task       </span><span style="color:#D73A49;--shiki-dark:#F97583">string</span><span style="color:#6A737D;--shiki-dark:#6A737D">  // Task description</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    ChunkType  </span><span style="color:#D73A49;--shiki-dark:#F97583">string</span><span style="color:#6A737D;--shiki-dark:#6A737D">  // "text", "tool_call", "tool_execution_start", "tool_result"</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    Content    </span><span style="color:#D73A49;--shiki-dark:#F97583">string</span><span style="color:#6A737D;--shiki-dark:#6A737D">  // For text chunks</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    ToolName   </span><span style="color:#D73A49;--shiki-dark:#F97583">string</span><span style="color:#6A737D;--shiki-dark:#6A737D">  // For tool-related chunks</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    IsError    </span><span style="color:#D73A49;--shiki-dark:#F97583">bool</span><span style="color:#6A737D;--shiki-dark:#6A737D">    // For tool_result chunks</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">}</span></span>
<span class="line"></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">type</span><span style="color:#6F42C1;--shiki-dark:#B392F0"> SubagentEndEvent</span><span style="color:#D73A49;--shiki-dark:#F97583"> struct</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> {</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    ToolCallID </span><span style="color:#D73A49;--shiki-dark:#F97583">string</span><span style="color:#6A737D;--shiki-dark:#6A737D">  // Matches start event</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    Task       </span><span style="color:#D73A49;--shiki-dark:#F97583">string</span><span style="color:#6A737D;--shiki-dark:#6A737D">  // Task description</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    Response   </span><span style="color:#D73A49;--shiki-dark:#F97583">string</span><span style="color:#6A737D;--shiki-dark:#6A737D">  // Final response from subagent</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    ErrorMsg   </span><span style="color:#D73A49;--shiki-dark:#F97583">string</span><span style="color:#6A737D;--shiki-dark:#6A737D">  // Error message if failed</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">}</span></span></code></pre>
<p>This enables building monitoring widgets that display real-time activity from all subagents spawned by the main agent.</p>
<h2 id="go-sdk-subagents"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#go-sdk-subagents"><span class="icon icon-link"></span></a>Go SDK subagents</h2>
<p>The SDK provides in-process subagent spawning:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">result, err </span><span style="color:#D73A49;--shiki-dark:#F97583">:=</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> host.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Subagent</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(ctx, </span><span style="color:#6F42C1;--shiki-dark:#B392F0">kit</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SubagentConfig</span><span style="color:#24292E;--shiki-dark:#E1E4E8">{</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    Prompt:       </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"Summarize the changes in this PR"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">,</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    Model:        </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"anthropic/claude-haiku-latest"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">,</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    SystemPrompt: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"You are a code reviewer."</span><span style="color:#24292E;--shiki-dark:#E1E4E8">,</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    Timeout:      </span><span style="color:#005CC5;--shiki-dark:#79B8FF">5</span><span style="color:#D73A49;--shiki-dark:#F97583"> *</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> time.Minute,</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">})</span></span></code></pre>
<p>Set <code>Agent</code> to run the task with a <a href="#named-agents">named agent</a>'s presets; explicitly set fields still win:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">result, err </span><span style="color:#D73A49;--shiki-dark:#F97583">:=</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> host.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Subagent</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(ctx, </span><span style="color:#6F42C1;--shiki-dark:#B392F0">kit</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SubagentConfig</span><span style="color:#24292E;--shiki-dark:#E1E4E8">{</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    Prompt: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"Map out the session persistence flow"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">,</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    Agent:  </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"explore"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">, </span><span style="color:#6A737D;--shiki-dark:#6A737D">// preset prompt + read-only tool allowlist</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">})</span></span></code></pre>
<p>Set <code>SessionID</code> to a previous run's <code>SubagentResult.SessionID</code> to resume that subagent's session, so follow-ups reuse its accumulated context instead of re-establishing it from scratch:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">first, err </span><span style="color:#D73A49;--shiki-dark:#F97583">:=</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> host.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Subagent</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(ctx, </span><span style="color:#6F42C1;--shiki-dark:#B392F0">kit</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SubagentConfig</span><span style="color:#24292E;--shiki-dark:#E1E4E8">{</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    Prompt: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"Research how session persistence works"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">,</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">})</span></span>
<span class="line"></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">followUp, err </span><span style="color:#D73A49;--shiki-dark:#F97583">:=</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> host.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Subagent</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(ctx, </span><span style="color:#6F42C1;--shiki-dark:#B392F0">kit</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SubagentConfig</span><span style="color:#24292E;--shiki-dark:#E1E4E8">{</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    Prompt:    </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"Now check how it handles errors"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">,</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    SessionID: first.SessionID, </span><span style="color:#6A737D;--shiki-dark:#6A737D">// resume the same child session</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">})</span></span></code></pre>
<p>Set <code>ThinkingLevel</code> to give the subagent its own reasoning level. When it is empty, the subagent inherits the parent's level, with the <a href="#thinking-level">rules of the <code>subagent</code> tool</a>. The result reports what the subagent used:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">result, err </span><span style="color:#D73A49;--shiki-dark:#F97583">:=</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> host.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Subagent</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(ctx, </span><span style="color:#6F42C1;--shiki-dark:#B392F0">kit</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SubagentConfig</span><span style="color:#24292E;--shiki-dark:#E1E4E8">{</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    Prompt:        </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"Summarize the changes in this PR"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">,</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    Model:         </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"openrouter/deepseek/deepseek-v4.1-flash"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">,</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    ThinkingLevel: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"low"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">, </span><span style="color:#6A737D;--shiki-dark:#6A737D">// an unsupported level is an error</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">})</span></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">// result.Model                    — resolved "provider/model"</span></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">// result.ThinkingLevel            — level that the subagent used</span></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">// result.UnsupportedThinkingLevel — parent level that the model does not support, if it was replaced</span></span></code></pre>
<p>New child sessions automatically record the parent's session ID in their header when the parent is session-backed (see <a href="#session-linking-and-resuming">Session linking and resuming</a>); set <code>ParentSessionID</code> to override the recorded link.</p>
<p>Children inherit the parent's <code>Options.Providers</code>, so <code>Model</code> can name an app-supplied <a href="/sdk/overview#custom-provider-backends">custom provider backend</a> (for example <code>"local/qwen3-8b"</code>).</p>
<p>Children also inherit the parent's discovery switches: <code>Bare</code>, <code>SkipConfig</code>, <code>NoContextFiles</code>, <code>NoSkills</code>, <code>NoExtensions</code> and <code>NoAgents</code>. A switch only goes from on to off, so a parent never turns a feature back on in a child. A subagent of an <a href="/sdk/overview#isolated-agents">isolated</a> Kit therefore does not load <code>.kit.yml</code>, <code>AGENTS.md</code>, skills, extensions or named agents.</p>
<p>A parent with <code>NoSession</code> gives its children an in-memory session too, so a <code>SessionID</code> resume request is rejected. When <code>Tools</code> is nil, the child gets only the core tools that the parent enabled: a parent with <code>DisableCoreTools</code> gives it none, a parent with <code>CoreToolList</code> gives it only those tools, and a parent with <code>Tools</code> gives it those same tools.</p>
<p>List and stop running subagents with <code>RunningSubagents</code> and <code>KillSubagent</code>. The list includes subagents that the LLM starts through the <code>subagent</code> tool (the ID is the tool call ID), subagents that extensions start, and direct <code>Subagent</code> calls. A killed run returns <code>kit.ErrSubagentKilled</code>:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">for</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> _, sa </span><span style="color:#D73A49;--shiki-dark:#F97583">:=</span><span style="color:#D73A49;--shiki-dark:#F97583"> range</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> host.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">RunningSubagents</span><span style="color:#24292E;--shiki-dark:#E1E4E8">() {</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    fmt.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Println</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(sa.ID, sa.Agent, sa.Model, time.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Since</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(sa.StartedAt), sa.Prompt)</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">}</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">if</span><span style="color:#D73A49;--shiki-dark:#F97583"> !</span><span style="color:#24292E;--shiki-dark:#E1E4E8">host.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">KillSubagent</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(id) {</span></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">    // No subagent with this ID is running (it may have completed).</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">}</span></span>
<span class="line"></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">_, err </span><span style="color:#D73A49;--shiki-dark:#F97583">:=</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> host.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Subagent</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(ctx, cfg)</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">if</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> errors.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Is</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(err, kit.ErrSubagentKilled) {</span></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">    // Stopped with KillSubagent.</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">}</span></span></code></pre>
<h3 id="retained-run-snapshots"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#retained-run-snapshots"><span class="icon icon-link"></span></a>Retained run snapshots</h3>
<p>Use <code>SubagentRuns</code> and <code>GetSubagentRun</code> to inspect active and finished runs without registering a live event listener. These methods include runs started by the LLM, extensions, and direct SDK calls.</p>
<table>
<thead>
<tr>
<th>API</th>
<th>Use when</th>
</tr>
</thead>
<tbody>
<tr>
<td><code>RunningSubagents() []RunningSubagent</code></td>
<td>You need only active runs, including child setup</td>
</tr>
<tr>
<td><code>SubagentRuns() []SubagentRun</code></td>
<td>You need retained active and finished runs, oldest first</td>
</tr>
<tr>
<td><code>GetSubagentRun(id string) (SubagentRun, bool)</code></td>
<td>You need a snapshot for one run ID</td>
</tr>
<tr>
<td><code>KillSubagent(id string) bool</code></td>
<td>You need to stop an active run</td>
</tr>
<tr>
<td><code>SubscribeSubagentRuns(func(SubagentRunUpdate)) func()</code></td>
<td>You need every change to every run (registration, each child event, each status change) as it happens</td>
</tr>
<tr>
<td><code>SubscribeSubagent</code> / <code>SubagentConfig.OnEvent</code></td>
<td>You need live event callbacks rather than retained history</td>
</tr>
</tbody>
</table>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">for</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> _, run </span><span style="color:#D73A49;--shiki-dark:#F97583">:=</span><span style="color:#D73A49;--shiki-dark:#F97583"> range</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> host.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SubagentRuns</span><span style="color:#24292E;--shiki-dark:#E1E4E8">() {</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    fmt.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Println</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(run.ID, run.Status, run.SessionID, run.ParentSessionID)</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">    if</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> snapshot, ok </span><span style="color:#D73A49;--shiki-dark:#F97583">:=</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> host.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">GetSubagentRun</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(run.ID); ok {</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">        fmt.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Printf</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#032F62;--shiki-dark:#9ECBFF">"Retained: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">%d</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> events; dropped: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">%d\\n</span><span style="color:#032F62;--shiki-dark:#9ECBFF">"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">,</span></span>
<span class="line"><span style="color:#6F42C1;--shiki-dark:#B392F0">            len</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(snapshot.Events), snapshot.DroppedEvents)</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    }</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">}</span></span></code></pre>
<p><code>SubagentRun.ID</code> identifies an execution and is the ID to pass to <code>GetSubagentRun</code> or <code>KillSubagent</code>. It is not the child's <code>SessionID</code>, which you pass to <code>SubagentConfig.SessionID</code> to resume a session. <code>ParentSessionID</code> records the configured parent ID, or the host's session ID when no override is supplied. <code>SessionID</code> is empty until child setup succeeds.</p>
<p><code>Status</code> is <code>starting</code>, <code>running</code>, <code>completed</code>, <code>failed</code>, <code>stopped</code>, or <code>timed_out</code>. <code>FinishedAt</code> is zero until the run ends; <code>Error</code> describes a failed, stopped, or timed-out run when available.</p>
<p>History is local to the host Kit instance. It retains up to 100 finished runs plus all active runs and up to 500 event records per run. <code>Events</code> is in emission order; adjacent text, reasoning, and tool output chunks can be combined. <code>DroppedEvents</code> counts records removed by the event limit. Snapshot calls copy the event slice, but do not deep-copy payloads inside each event. <code>GetSubagentRun</code> returns <code>false</code> for an unknown or evicted ID. History is also available for <code>NoSession</code> runs, but it is not restored from saved sessions.</p>
<p><code>SubscribeSubagentRuns</code> calls its listener synchronously for each change, so the listener must return quickly. Each <code>SubagentRunUpdate</code> carries the run ID, the child event (nil for a status-only change), the status and error after the change, and <code>Seq</code>. <code>Seq</code> increases by one for each update of a run and matches <code>SubagentRun.Seq</code>, so a consumer that starts from a snapshot can skip the updates that the snapshot already contains. Subscribe before you take the snapshot, or a change between the two calls is lost. Buffer the updates under a mutex until the snapshot is ready:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">var</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> (</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    mu      </span><span style="color:#6F42C1;--shiki-dark:#B392F0">sync</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Mutex</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    ready   </span><span style="color:#D73A49;--shiki-dark:#F97583">bool</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    pending []</span><span style="color:#6F42C1;--shiki-dark:#B392F0">kit</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SubagentRunUpdate</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    lastSeq </span><span style="color:#D73A49;--shiki-dark:#F97583">uint64</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">)</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">apply </span><span style="color:#D73A49;--shiki-dark:#F97583">:=</span><span style="color:#D73A49;--shiki-dark:#F97583"> func</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#E36209;--shiki-dark:#FFAB70">u</span><span style="color:#6F42C1;--shiki-dark:#B392F0"> kit</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SubagentRunUpdate</span><span style="color:#24292E;--shiki-dark:#E1E4E8">) { </span><span style="color:#6A737D;--shiki-dark:#6A737D">// call with mu held</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">    if</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> u.Seq </span><span style="color:#D73A49;--shiki-dark:#F97583">&lt;=</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> lastSeq {</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">        return</span><span style="color:#6A737D;--shiki-dark:#6A737D"> // already in the snapshot</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    }</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    lastSeq </span><span style="color:#D73A49;--shiki-dark:#F97583">=</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> u.Seq</span></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">    // apply u.Event / u.Status (must not block)</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">}</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">unsub </span><span style="color:#D73A49;--shiki-dark:#F97583">:=</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> host.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SubscribeSubagentRuns</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#D73A49;--shiki-dark:#F97583">func</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#E36209;--shiki-dark:#FFAB70">u</span><span style="color:#6F42C1;--shiki-dark:#B392F0"> kit</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SubagentRunUpdate</span><span style="color:#24292E;--shiki-dark:#E1E4E8">) {</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">    if</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> u.RunID </span><span style="color:#D73A49;--shiki-dark:#F97583">!=</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> id {</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">        return</span><span style="color:#6A737D;--shiki-dark:#6A737D"> // another run</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    }</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    mu.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Lock</span><span style="color:#24292E;--shiki-dark:#E1E4E8">()</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">    defer</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> mu.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Unlock</span><span style="color:#24292E;--shiki-dark:#E1E4E8">()</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">    if</span><span style="color:#D73A49;--shiki-dark:#F97583"> !</span><span style="color:#24292E;--shiki-dark:#E1E4E8">ready {</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">        pending </span><span style="color:#D73A49;--shiki-dark:#F97583">=</span><span style="color:#6F42C1;--shiki-dark:#B392F0"> append</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(pending, u)</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">        return</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    }</span></span>
<span class="line"><span style="color:#6F42C1;--shiki-dark:#B392F0">    apply</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(u)</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">})</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">defer</span><span style="color:#6F42C1;--shiki-dark:#B392F0"> unsub</span><span style="color:#24292E;--shiki-dark:#E1E4E8">()</span></span>
<span class="line"></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">snapshot, _ </span><span style="color:#D73A49;--shiki-dark:#F97583">:=</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> host.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">GetSubagentRun</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(id)</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">mu.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Lock</span><span style="color:#24292E;--shiki-dark:#E1E4E8">()</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">lastSeq, ready </span><span style="color:#D73A49;--shiki-dark:#F97583">=</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> snapshot.Seq, </span><span style="color:#005CC5;--shiki-dark:#79B8FF">true</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">for</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> _, u </span><span style="color:#D73A49;--shiki-dark:#F97583">:=</span><span style="color:#D73A49;--shiki-dark:#F97583"> range</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> pending {</span></span>
<span class="line"><span style="color:#6F42C1;--shiki-dark:#B392F0">    apply</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(u)</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">}</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">pending </span><span style="color:#D73A49;--shiki-dark:#F97583">=</span><span style="color:#005CC5;--shiki-dark:#79B8FF"> nil</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">mu.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Unlock</span><span style="color:#24292E;--shiki-dark:#E1E4E8">()</span></span></code></pre>
<p><code>RunningSubagents</code> still lists only active runs, and <code>KillSubagent</code> still returns <code>false</code> when the run is no longer active. Existing live callbacks continue to receive events; retention does not replace them.</p>
<p>Inspect the discovered definitions:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">defs </span><span style="color:#D73A49;--shiki-dark:#F97583">:=</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> host.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">GetAgents</span><span style="color:#24292E;--shiki-dark:#E1E4E8">()             </span><span style="color:#6A737D;--shiki-dark:#6A737D">// snapshot of discovered definitions</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">def, ok </span><span style="color:#D73A49;--shiki-dark:#F97583">:=</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> host.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">GetAgent</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#032F62;--shiki-dark:#9ECBFF">"explore"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">)  </span><span style="color:#6A737D;--shiki-dark:#6A737D">// lookup by name</span></span>
<span class="line"></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D">// Standalone discovery without a Kit instance:</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">defs, err </span><span style="color:#D73A49;--shiki-dark:#F97583">:=</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> kit.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">LoadAgentDefinitions</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#032F62;--shiki-dark:#9ECBFF">""</span><span style="color:#24292E;--shiki-dark:#E1E4E8">) </span><span style="color:#6A737D;--shiki-dark:#6A737D">// "" = current working directory</span></span></code></pre>
<h3 id="real-time-subagent-events"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#real-time-subagent-events"><span class="icon icon-link"></span></a>Real-time subagent events</h3>
<p>Use <code>SubscribeSubagent</code> to receive real-time events from LLM-initiated subagents (i.e., when the model uses the <code>subagent</code> tool). Register inside an <code>OnToolCall</code> handler using the tool call ID:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">host.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">OnToolCall</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#D73A49;--shiki-dark:#F97583">func</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#E36209;--shiki-dark:#FFAB70">e</span><span style="color:#6F42C1;--shiki-dark:#B392F0"> kit</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">ToolCallEvent</span><span style="color:#24292E;--shiki-dark:#E1E4E8">) {</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">    if</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> e.ToolName </span><span style="color:#D73A49;--shiki-dark:#F97583">==</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> "subagent"</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> {</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">        host.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">SubscribeSubagent</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(e.ToolCallID, </span><span style="color:#D73A49;--shiki-dark:#F97583">func</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#E36209;--shiki-dark:#FFAB70">event</span><span style="color:#6F42C1;--shiki-dark:#B392F0"> kit</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Event</span><span style="color:#24292E;--shiki-dark:#E1E4E8">) {</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">            switch</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> ev </span><span style="color:#D73A49;--shiki-dark:#F97583">:=</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> event.(</span><span style="color:#D73A49;--shiki-dark:#F97583">type</span><span style="color:#24292E;--shiki-dark:#E1E4E8">) {</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">            case</span><span style="color:#6F42C1;--shiki-dark:#B392F0"> kit</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">MessageUpdateEvent</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">                fmt.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Print</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(ev.Chunk) </span><span style="color:#6A737D;--shiki-dark:#6A737D">// streaming text from child</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">            case</span><span style="color:#6F42C1;--shiki-dark:#B392F0"> kit</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">ToolCallEvent</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">                fmt.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Printf</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#032F62;--shiki-dark:#9ECBFF">"Child calling: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">%s\\n</span><span style="color:#032F62;--shiki-dark:#9ECBFF">"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">, ev.ToolName)</span></span>
<span class="line"><span style="color:#D73A49;--shiki-dark:#F97583">            case</span><span style="color:#6F42C1;--shiki-dark:#B392F0"> kit</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">ToolResultEvent</span><span style="color:#24292E;--shiki-dark:#E1E4E8">:</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">                fmt.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">Printf</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#032F62;--shiki-dark:#9ECBFF">"Child result: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">%s\\n</span><span style="color:#032F62;--shiki-dark:#9ECBFF">"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">, ev.ToolName)</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">            }</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">        })</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    }</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">})</span></span></code></pre>
<p>The listener receives the same event types as <code>Subscribe()</code> (<code>ToolCallEvent</code>, <code>MessageUpdateEvent</code>, <code>ReasoningDeltaEvent</code>, etc.) but scoped to the child agent's activity. Listeners are cleaned up automatically when the subagent completes.</p>
<p>If no listeners are registered for a tool call, no parent-listener dispatch occurs. Child events are still retained for <a href="#retained-run-snapshots">run snapshots</a> and the <a href="#inspecting-subagent-conversations">native inspector</a>.</p>`,headings:[{depth:2,text:`Subprocess pattern`,id:`subprocess-pattern`},{depth:2,text:`Built-in subagent tool`,id:`built-in-subagent-tool`},{depth:3,text:`Thinking level`,id:`thinking-level`},{depth:3,text:`Spawning limits and nested subagents`,id:`spawning-limits-and-nested-subagents`},{depth:3,text:`Subagent status bar`,id:`subagent-status-bar`},{depth:3,text:`Inspecting subagent conversations`,id:`inspecting-subagent-conversations`},{depth:3,text:`Command compatibility`,id:`command-compatibility`},{depth:3,text:`Killing a running subagent`,id:`killing-a-running-subagent`},{depth:2,text:`Session linking and resuming`,id:`session-linking-and-resuming`},{depth:2,text:`Named agents`,id:`named-agents`},{depth:3,text:`Definition files`,id:`definition-files`},{depth:3,text:`Discovery and precedence`,id:`discovery-and-precedence`},{depth:3,text:`Tool allowlists`,id:`tool-allowlists`},{depth:2,text:`Extension subagents`,id:`extension-subagents`},{depth:3,text:`Monitoring subagents from extensions`,id:`monitoring-subagents-from-extensions`},{depth:2,text:`Go SDK subagents`,id:`go-sdk-subagents`},{depth:3,text:`Retained run snapshots`,id:`retained-run-snapshots`},{depth:3,text:`Real-time subagent events`,id:`real-time-subagent-events`}],raw:`
# Subagents

Kit supports multi-agent orchestration through both subprocess spawning and in-process subagents. The built-in status bar above the parent activity line shows active runs and recent results.

## Subprocess pattern

Spawn Kit as a subprocess for isolated agent execution:

\`\`\`bash
kit "Analyze codebase" \\
    --json \\
    --no-session \\
    --no-extensions \\
    --quiet \\
    --model anthropic/claude-haiku-latest
\`\`\`

Key flags for subprocess usage:

| Flag | Purpose |
|------|---------|
| \`--quiet\` | Stdout only, no TUI |
| \`--no-session\` | Ephemeral, no persistence |
| \`--no-extensions\` | Prevent recursive extension loading |
| \`--json\` | Machine-readable output |
| \`--system-prompt\` | Custom system prompt (string or file path) |

Positional arguments are the prompt. \`@file\` arguments attach file content as context.

## Built-in subagent tool

Kit includes a built-in \`subagent\` tool that the LLM can use to delegate tasks to independent child agents:

\`\`\`
subagent(
    task: "Analyze the test files and summarize coverage",
    agent: "explore",                                  // optional named agent
    model: "anthropic/claude-haiku-latest",   // optional
    thinking_level: "low",                             // optional, see below
    system_prompt: "You are a test analysis expert.",  // optional
    timeout_seconds: 300,                              // optional, max 1800
    session_id: "..."                                  // optional, resume a previous subagent
)
\`\`\`

Subagents run as separate in-process Kit instances and inherit the parent's active tools; named-agent presets and tool allowlists can narrow that set further. They can run in parallel.

### Thinking level

A subagent inherits the thinking level of its parent. Thinking levels are model-specific, so the model of a subagent does not always support the level of the parent. Kit resolves the level against the subagent's model:

| Level | Result |
|-------|--------|
| Inherited, and the model supports it | The subagent uses the inherited level |
| Inherited, and the model does not support it | The subagent uses the level that the configuration gives to its model (\`modelSettings\`, or the \`params\` of a custom model). If there is none, it asks for no reasoning effort (\`off\`) |
| Set with \`thinking_level\`, and the model supports it | The subagent uses that level |
| Set with \`thinking_level\`, and the model does not support it | The call fails before the subagent starts. The error lists the supported levels |

Kit does not change an unsupported inherited level to the nearest level, because a higher level costs more and takes longer. Foreground subagents, background subagents and resumed sessions use the same rules. A resumed session resolves the level again on each call.

The tool result gives the model and the thinking level that the subagent used, also when the run failed or was killed. It also says when the subagent replaced an inherited level:

\`\`\`
Subagent completed successfully in 12s. (tokens: 1840 in / 212 out)
model: openrouter/deepseek/deepseek-v4.1-flash
thinking_level: off (the model does not support the inherited level "medium")
subagent_session_id: abc123...
\`\`\`

### Spawning limits and nested subagents

Kit provides control over subagent concurrency via CLI flags and configuration. When the LLM requests to spawn more subagents than the configured limit, the extra requests are **queued** and will automatically run as active subagents finish their tasks.

- **Root subagents (\`--max-subagents\`, default \`10\`):** Limits how many concurrent subagents the host agent can run (\`0\` for unlimited, \`-1\` to disable).
- **Nested subagents (\`--max-nested-subagents\`, default \`3\`):** Allows subagents to run nested child subagents concurrently up to the configured limit (\`0\` for unlimited, \`-1\` to disable nested delegation).
- **Strict recursion cap:** Nested subagents (depth &ge; 2) have the \`subagent\` tool stripped from their toolset and cannot spawn further subagents.

### Subagent status bar

The TUI shows a compact status bar above the parent activity line, so you can check child runs without opening their conversations. It includes in-process runs started by the LLM, extensions, or direct SDK calls, not separate Kit subprocesses.

| Indicator | Run status |
|-----------|------------|
| Blinking \`●\` | Starting or running |
| \`✓\` | Completed |
| \`✗\` | Failed or timed out |
| \`■\` | Stopped |

Each indicator shows the agent name, or \`agent\` when no name is set. Finished runs remain in the bar for 10 seconds after they end. The bar disappears when there are no active or recent runs. This display limit does not remove retained history: older runs remain available in the picker until history retention removes them.

### Inspecting subagent conversations

The native subagent inspector shows a subagent run in place of the parent conversation, with the same view as the parent: streamed text and reasoning, live shell output, tool results, and the activity row with the current tool and the elapsed time. Run \`/subagents\` to open the inspector on the newest retained run.

To choose a different run, press \`Ctrl+Alt+A\` while composing a prompt or while the parent agent works. The picker lists active and retained finished runs with their agent name, status, model, and first prompt line when available. Use Up/Down to choose a run and Enter to inspect it. Esc closes the picker without cancelling the parent turn. The status bar shows the shortcut when space permits, but the shortcut also works when the bar is hidden.

The inspector opens on the chosen run and shows siblings with the same \`ParentSessionID\`. Kit keeps a view for each run from the start of the run, so the inspector updates live and the parent conversation continues to update behind it. The composer is replaced by a bar with the agent name, the run status, the model, and the keys of the inspector. If a parent dialog opens (for example an extension prompt or a password prompt), Kit returns to the parent conversation. If no runs are retained, Kit shows \`No retained subagent runs.\` instead of opening the picker or inspector.

| Key | Action |
|-----|--------|
| Left / Right | Switch between sibling runs |
| Up / Down | Scroll one line |
| Page Up / Page Down | Scroll one page |
| Home / End | Go to the start / end |
| Esc | Return to the parent conversation |
| Ctrl+K | Stop the selected run if it is still active |

The conversation is read-only: you cannot send a follow-up prompt from this view. Stopping a run is still available. The inspector uses in-memory run history, not saved session files: it retains up to 100 finished runs plus all active runs, with up to 500 event records per run. Adjacent text, reasoning, and tool output chunks can be combined into one record. A warning shows when earlier event records have been dropped. Restarting Kit does not restore this history, and resuming a child session does not load its earlier transcript into the inspector.

### Command compatibility

\`/subagent-sessions\` and its alias \`/agents\` have been removed. Use \`/subagents\` or \`Ctrl+Alt+A\` instead. \`/subagents\` always opens the built-in inspector; an extension registered under that name no longer takes precedence.

The \`subagent-monitor.go\` example now uses \`/subagent-monitor\` for its transcript overlay. Its \`Ctrl+Alt+S\` shortcut is unchanged. Custom extensions that used \`/subagents\` must choose a different command name to remain accessible.

### Killing a running subagent

In the TUI, run \`/kill-subagent\` (alias \`/ks\`) while subagents run. A picker shows each running subagent with its agent name, run time, model and task. Select one and press Enter to stop it. The \`subagent\` tool call then returns this result to the parent agent:

\`\`\`
Subagent was killed by the user after 28s. It did not complete its task. Do not start it again unless the user asks you to.
\`\`\`

After this text, the result has the \`model:\` line of the subagent and, if the subagent had started, its \`thinking_level:\` line (see [Thinking level](#thinking-level)).

The parent turn continues. Esc closes the picker and does not cancel the turn. The picker lists all in-process subagents, including subagents that extensions start with \`SpawnSubagent\`.

## Session linking and resuming

Subagent runs are session-backed by default, and their sessions are linked to the parent in both directions:

- **Parent → child**: every successful \`subagent\` tool call returns the child's session ID as a \`subagent_session_id: <id>\` line in the tool-result text and as \`subagent_session_id\` in client metadata (also \`SubagentResult.SessionID\` in the SDK).
- **Child → parent**: when the parent is running with a persisted session, the child session's header records \`parent_session_id\` (the parent's session UUID), \`parent_session\` (the parent's file path), and \`subagent_task\` (the original task prompt), so viewers can navigate delegated work as a session tree.

Passing a previous run's \`subagent_session_id\` back via the \`session_id\` parameter resumes that child session instead of starting fresh — the subagent keeps its accumulated context (files read, findings, state), making iterative delegation cheap:

\`\`\`
subagent(task: "Research how session persistence works")
→ Subagent completed successfully in 12s.
  model: anthropic/claude-haiku-latest
  thinking_level: low
  subagent_session_id: abc123...

  Result:
  ...

subagent(task: "Now check how it handles errors", session_id: "abc123...")
→ follow-up runs in the same child session, reusing its context
\`\`\`

Copy the exact returned ID into \`session_id\`; do not use a run ID or tool call ID. The ID line appears before the result body, so truncating a long child response does not remove it. Client metadata is available to the UI and SDK, but is not sent to the model. Including the ID in the text lets the model resume the child and keeps the ID in saved parent conversation history after Kit restarts. Existing metadata consumers and SDK calls are unchanged.

Resumed sessions keep their original parent link; an unknown \`session_id\` is an error and fails before the child starts. If an older saved tool result has no ID line, use the child session's header ID or a previously recorded \`SubagentResult.SessionID\`; do not guess an ID. Resuming requires the saved child session to remain available and is incompatible with ephemeral (\`NoSession\`) runs.

## Named agents

Named agents are reusable subagent presets defined in markdown files. They are advertised in the \`subagent\` tool description, so the LLM can delegate to the right specialist by name — with a preset system prompt, model, tool allowlist, temperature, and timeout.

### Definition files

The filename (minus \`.md\`) is the agent name; YAML frontmatter configures it; the markdown body is the system prompt:

\`\`\`markdown
---
description: Reviews code for quality and best practices   # required
model: anthropic/claude-sonnet-4                           # optional model override
tools: [read, grep, find, ls]                              # optional tool allowlist
temperature: 0.1                                           # optional
timeout: 300                                               # optional, seconds
hidden: false                                              # optional: resolvable but not advertised
disabled: false                                            # optional: remove this agent (and anything it shadows)
---
You are in code review mode. Focus on correctness, security, and
maintainability. Report findings with file paths and line references.
\`\`\`

### Discovery and precedence

Definitions are discovered from (highest to lowest precedence):

| Location | Scope |
|----------|-------|
| \`<project>/.agents/agents/*.md\` | Project-local (cross-client convention) |
| \`<project>/.kit/agents/*.md\` | Project-local (Kit-specific) |
| \`~/.config/kit/agents/*.md\` | User-level (\`$XDG_CONFIG_HOME\` aware) |
| Built-in | Ships with Kit |

Higher-precedence definitions override lower ones by name, so a project can replace — or disable via \`disabled: true\` — a built-in or user-level agent.

Two built-in agents ship with Kit:

| Agent | Tools | Purpose |
|-------|-------|---------|
| \`general\` | all tools | General-purpose research and multi-step task execution |
| \`explore\` | \`read\`, \`grep\`, \`find\`, \`ls\` | Read-only codebase exploration |

### Tool allowlists

An agent without a \`tools:\` list gets the default subagent tool set (including \`subagent\` if nested subagents are enabled and depth < 2). With a \`tools:\` allowlist, the subagent is restricted to exactly those tools — a read-only \`explore\`-style agent cannot edit files or run commands. Explicit \`model\` / \`system_prompt\` / \`timeout_seconds\` arguments in the tool call override the agent's presets.

Disable named-agent discovery entirely with \`--no-agents\`, the \`no-agents\` config key, or \`KIT_NO_AGENTS=true\`.

\`--no-skills\` and \`--no-agents\` also apply to the subagents that the \`subagent\` tool starts.

## Extension subagents

Extensions can spawn subagents programmatically:

\`\`\`go
_, result, err := ctx.SpawnSubagent(ext.SubagentConfig{
    Prompt:       "Review this code for security issues",
    Model:        "anthropic/claude-sonnet-latest",
    SystemPrompt: "You are a security auditor.",
    Blocking:     true,
})
\`\`\`

With \`Blocking: false\` (the default), the subagent runs in a background goroutine and \`SpawnSubagent\` returns immediately with a non-nil handle (result is nil); use \`OnComplete\`/\`OnEvent\` callbacks or the handle to observe the run:

\`\`\`go
handle, _, err := ctx.SpawnSubagent(ext.SubagentConfig{
    Prompt: "Write unit tests for UserService",
    OnOutput: func(chunk string) {
        // Live assistant text chunks (e.g. update a widget)
    },
    OnComplete: func(result ext.SubagentResult) {
        ctx.SendMessage("Subagent finished:\\n" + result.Response)
    },
})
// handle.Kill()   — cancel the running subagent
// handle.Wait()   — block until completion, returns SubagentResult
// <-handle.Done() — channel that closes on completion
\`\`\`

Background subagents run in-process (no subprocess): they get their own session, event bus, and agent loop, inherit the parent's active tools minus the \`subagent\` tool, and do not load extensions. Sessions are persisted by default; set \`NoSession: true\` for ephemeral runs.

Set \`SessionID\` to a previous run's \`SubagentResult.SessionID\` to resume that subagent's session for follow-up prompts, and \`ParentSessionID\` to override the parent link recorded in the child session's header (it defaults to the host's active persisted session — see [Session linking and resuming](#session-linking-and-resuming)).

### Monitoring subagents from extensions

When the LLM (not the extension itself) spawns a subagent using the \`subagent\` tool, extensions can monitor its activity in real-time using three lifecycle event handlers:

\`\`\`go
// Track active subagents and display their output
var subagentWidgets map[string]*SubagentWidget

func Init(api ext.API) {
    // Subagent started by the main agent
    api.OnSubagentStart(func(e ext.SubagentStartEvent, ctx ext.Context) {
        // e.ToolCallID — unique ID for this subagent invocation
        // e.Task — the task/prompt sent to the subagent
        widget := NewWidget(e.ToolCallID, e.Task)
        subagentWidgets[e.ToolCallID] = widget
        ctx.SetWidget(widget.Config())
    })

    // Real-time streaming from subagent
    api.OnSubagentChunk(func(e ext.SubagentChunkEvent, ctx ext.Context) {
        // e.ToolCallID — matches the start event
        // e.ChunkType — "text", "tool_call", "tool_execution_start", "tool_result"
        // e.Content — text content
        // e.ToolName — tool name (for tool chunks)
        // e.IsError — true if tool result failed
        widget := subagentWidgets[e.ToolCallID]
        if widget != nil {
            widget.AddOutput(e)
            ctx.SetWidget(widget.Config())
        }
    })

    // Subagent completed
    api.OnSubagentEnd(func(e ext.SubagentEndEvent, ctx ext.Context) {
        // e.Response — final response from subagent
        // e.ErrorMsg — error message if subagent failed
        widget := subagentWidgets[e.ToolCallID]
        if widget != nil {
            widget.MarkComplete(e.Response, e.ErrorMsg)
            ctx.SetWidget(widget.Config())
            delete(subagentWidgets, e.ToolCallID)
        }
    })
}
\`\`\`

**Event structs:**

\`\`\`go
type SubagentStartEvent struct {
    ToolCallID string  // Unique ID for this subagent invocation
    Task       string  // The task/prompt sent to subagent
}

type SubagentChunkEvent struct {
    ToolCallID string  // Matches SubagentStartEvent.ToolCallID
    Task       string  // Task description
    ChunkType  string  // "text", "tool_call", "tool_execution_start", "tool_result"
    Content    string  // For text chunks
    ToolName   string  // For tool-related chunks
    IsError    bool    // For tool_result chunks
}

type SubagentEndEvent struct {
    ToolCallID string  // Matches start event
    Task       string  // Task description
    Response   string  // Final response from subagent
    ErrorMsg   string  // Error message if failed
}
\`\`\`

This enables building monitoring widgets that display real-time activity from all subagents spawned by the main agent.

## Go SDK subagents

The SDK provides in-process subagent spawning:

\`\`\`go
result, err := host.Subagent(ctx, kit.SubagentConfig{
    Prompt:       "Summarize the changes in this PR",
    Model:        "anthropic/claude-haiku-latest",
    SystemPrompt: "You are a code reviewer.",
    Timeout:      5 * time.Minute,
})
\`\`\`

Set \`Agent\` to run the task with a [named agent](#named-agents)'s presets; explicitly set fields still win:

\`\`\`go
result, err := host.Subagent(ctx, kit.SubagentConfig{
    Prompt: "Map out the session persistence flow",
    Agent:  "explore", // preset prompt + read-only tool allowlist
})
\`\`\`

Set \`SessionID\` to a previous run's \`SubagentResult.SessionID\` to resume that subagent's session, so follow-ups reuse its accumulated context instead of re-establishing it from scratch:

\`\`\`go
first, err := host.Subagent(ctx, kit.SubagentConfig{
    Prompt: "Research how session persistence works",
})

followUp, err := host.Subagent(ctx, kit.SubagentConfig{
    Prompt:    "Now check how it handles errors",
    SessionID: first.SessionID, // resume the same child session
})
\`\`\`

Set \`ThinkingLevel\` to give the subagent its own reasoning level. When it is empty, the subagent inherits the parent's level, with the [rules of the \`subagent\` tool](#thinking-level). The result reports what the subagent used:

\`\`\`go
result, err := host.Subagent(ctx, kit.SubagentConfig{
    Prompt:        "Summarize the changes in this PR",
    Model:         "openrouter/deepseek/deepseek-v4.1-flash",
    ThinkingLevel: "low", // an unsupported level is an error
})
// result.Model                    — resolved "provider/model"
// result.ThinkingLevel            — level that the subagent used
// result.UnsupportedThinkingLevel — parent level that the model does not support, if it was replaced
\`\`\`

New child sessions automatically record the parent's session ID in their header when the parent is session-backed (see [Session linking and resuming](#session-linking-and-resuming)); set \`ParentSessionID\` to override the recorded link.

Children inherit the parent's \`Options.Providers\`, so \`Model\` can name an app-supplied [custom provider backend](/sdk/overview#custom-provider-backends) (for example \`"local/qwen3-8b"\`).

Children also inherit the parent's discovery switches: \`Bare\`, \`SkipConfig\`, \`NoContextFiles\`, \`NoSkills\`, \`NoExtensions\` and \`NoAgents\`. A switch only goes from on to off, so a parent never turns a feature back on in a child. A subagent of an [isolated](/sdk/overview#isolated-agents) Kit therefore does not load \`.kit.yml\`, \`AGENTS.md\`, skills, extensions or named agents.

A parent with \`NoSession\` gives its children an in-memory session too, so a \`SessionID\` resume request is rejected. When \`Tools\` is nil, the child gets only the core tools that the parent enabled: a parent with \`DisableCoreTools\` gives it none, a parent with \`CoreToolList\` gives it only those tools, and a parent with \`Tools\` gives it those same tools.

List and stop running subagents with \`RunningSubagents\` and \`KillSubagent\`. The list includes subagents that the LLM starts through the \`subagent\` tool (the ID is the tool call ID), subagents that extensions start, and direct \`Subagent\` calls. A killed run returns \`kit.ErrSubagentKilled\`:

\`\`\`go
for _, sa := range host.RunningSubagents() {
    fmt.Println(sa.ID, sa.Agent, sa.Model, time.Since(sa.StartedAt), sa.Prompt)
}
if !host.KillSubagent(id) {
    // No subagent with this ID is running (it may have completed).
}

_, err := host.Subagent(ctx, cfg)
if errors.Is(err, kit.ErrSubagentKilled) {
    // Stopped with KillSubagent.
}
\`\`\`

### Retained run snapshots

Use \`SubagentRuns\` and \`GetSubagentRun\` to inspect active and finished runs without registering a live event listener. These methods include runs started by the LLM, extensions, and direct SDK calls.

| API | Use when |
|-----|----------|
| \`RunningSubagents() []RunningSubagent\` | You need only active runs, including child setup |
| \`SubagentRuns() []SubagentRun\` | You need retained active and finished runs, oldest first |
| \`GetSubagentRun(id string) (SubagentRun, bool)\` | You need a snapshot for one run ID |
| \`KillSubagent(id string) bool\` | You need to stop an active run |
| \`SubscribeSubagentRuns(func(SubagentRunUpdate)) func()\` | You need every change to every run (registration, each child event, each status change) as it happens |
| \`SubscribeSubagent\` / \`SubagentConfig.OnEvent\` | You need live event callbacks rather than retained history |

\`\`\`go
for _, run := range host.SubagentRuns() {
    fmt.Println(run.ID, run.Status, run.SessionID, run.ParentSessionID)
    if snapshot, ok := host.GetSubagentRun(run.ID); ok {
        fmt.Printf("Retained: %d events; dropped: %d\\n",
            len(snapshot.Events), snapshot.DroppedEvents)
    }
}
\`\`\`

\`SubagentRun.ID\` identifies an execution and is the ID to pass to \`GetSubagentRun\` or \`KillSubagent\`. It is not the child's \`SessionID\`, which you pass to \`SubagentConfig.SessionID\` to resume a session. \`ParentSessionID\` records the configured parent ID, or the host's session ID when no override is supplied. \`SessionID\` is empty until child setup succeeds.

\`Status\` is \`starting\`, \`running\`, \`completed\`, \`failed\`, \`stopped\`, or \`timed_out\`. \`FinishedAt\` is zero until the run ends; \`Error\` describes a failed, stopped, or timed-out run when available.

History is local to the host Kit instance. It retains up to 100 finished runs plus all active runs and up to 500 event records per run. \`Events\` is in emission order; adjacent text, reasoning, and tool output chunks can be combined. \`DroppedEvents\` counts records removed by the event limit. Snapshot calls copy the event slice, but do not deep-copy payloads inside each event. \`GetSubagentRun\` returns \`false\` for an unknown or evicted ID. History is also available for \`NoSession\` runs, but it is not restored from saved sessions.

\`SubscribeSubagentRuns\` calls its listener synchronously for each change, so the listener must return quickly. Each \`SubagentRunUpdate\` carries the run ID, the child event (nil for a status-only change), the status and error after the change, and \`Seq\`. \`Seq\` increases by one for each update of a run and matches \`SubagentRun.Seq\`, so a consumer that starts from a snapshot can skip the updates that the snapshot already contains. Subscribe before you take the snapshot, or a change between the two calls is lost. Buffer the updates under a mutex until the snapshot is ready:

\`\`\`go
var (
    mu      sync.Mutex
    ready   bool
    pending []kit.SubagentRunUpdate
    lastSeq uint64
)
apply := func(u kit.SubagentRunUpdate) { // call with mu held
    if u.Seq <= lastSeq {
        return // already in the snapshot
    }
    lastSeq = u.Seq
    // apply u.Event / u.Status (must not block)
}
unsub := host.SubscribeSubagentRuns(func(u kit.SubagentRunUpdate) {
    if u.RunID != id {
        return // another run
    }
    mu.Lock()
    defer mu.Unlock()
    if !ready {
        pending = append(pending, u)
        return
    }
    apply(u)
})
defer unsub()

snapshot, _ := host.GetSubagentRun(id)
mu.Lock()
lastSeq, ready = snapshot.Seq, true
for _, u := range pending {
    apply(u)
}
pending = nil
mu.Unlock()
\`\`\`

\`RunningSubagents\` still lists only active runs, and \`KillSubagent\` still returns \`false\` when the run is no longer active. Existing live callbacks continue to receive events; retention does not replace them.

Inspect the discovered definitions:

\`\`\`go
defs := host.GetAgents()             // snapshot of discovered definitions
def, ok := host.GetAgent("explore")  // lookup by name

// Standalone discovery without a Kit instance:
defs, err := kit.LoadAgentDefinitions("") // "" = current working directory
\`\`\`

### Real-time subagent events

Use \`SubscribeSubagent\` to receive real-time events from LLM-initiated subagents (i.e., when the model uses the \`subagent\` tool). Register inside an \`OnToolCall\` handler using the tool call ID:

\`\`\`go
host.OnToolCall(func(e kit.ToolCallEvent) {
    if e.ToolName == "subagent" {
        host.SubscribeSubagent(e.ToolCallID, func(event kit.Event) {
            switch ev := event.(type) {
            case kit.MessageUpdateEvent:
                fmt.Print(ev.Chunk) // streaming text from child
            case kit.ToolCallEvent:
                fmt.Printf("Child calling: %s\\n", ev.ToolName)
            case kit.ToolResultEvent:
                fmt.Printf("Child result: %s\\n", ev.ToolName)
            }
        })
    }
})
\`\`\`

The listener receives the same event types as \`Subscribe()\` (\`ToolCallEvent\`, \`MessageUpdateEvent\`, \`ReasoningDeltaEvent\`, etc.) but scoped to the child agent's activity. Listeners are cleaned up automatically when the subagent completes.

If no listeners are registered for a tool call, no parent-listener dispatch occurs. Child events are still retained for [run snapshots](#retained-run-snapshots) and the [native inspector](#inspecting-subagent-conversations).
`};export{e as default};