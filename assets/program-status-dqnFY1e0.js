var e={frontmatter:{title:`Program Status`,description:`Kit tells the terminal if it works, waits for you, is done or failed, with the Program Status Protocol (OSC 7501).`,hidden:!1,toc:!0,ogImage:`/og-image.png`,draft:!1},html:`<h1 id="program-status"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#program-status"><span class="icon icon-link"></span></a>Program Status</h1>
<p>A turn can run for many minutes. During that time you frequently work in a
different tab, pane or session, and you must look at Kit again and again to
know if it is done or if it waits for an answer.</p>
<p>The interactive UI tells the terminal what it does, with the
<a href="https://www.superlogical.com/rex/docs/build/program-status">Program Status Protocol</a>
(OSC 7501). A terminal that knows the protocol can show the state where you
look: in the tab, in the sidebar or in a notification. A terminal that does
not know the sequence ignores it, so there is nothing to set up.</p>
<p>The protocol is a draft (revision 0.4). Its details can change, and Kit will
follow it.</p>
<h2 id="what-kit-reports"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#what-kit-reports"><span class="icon icon-link"></span></a>What Kit reports</h2>
<table>
<thead>
<tr>
<th>Condition in Kit</th>
<th>State</th>
<th>Text</th>
</tr>
</thead>
<tbody>
<tr>
<td>The agent or a <code>!</code> shell command runs</td>
<td><code>working</code></td>
<td>The name of the tool that runs, or <code>2 tools</code></td>
</tr>
<tr>
<td>A retry waits</td>
<td><code>working</code></td>
<td><code>Retry 2</code></td>
</tr>
<tr>
<td>A prompt or an overlay of an extension opens during a turn</td>
<td><code>blocked</code>, with a kind</td>
<td><code>Approval needed</code>, <code>Answer needed</code> or <code>Password needed</code></td>
</tr>
<tr>
<td>The turn ends correctly</td>
<td><code>done</code>, then <code>idle</code> when you next press a key</td>
<td>—</td>
</tr>
<tr>
<td>The turn fails</td>
<td><code>error</code>, then <code>idle</code> when you next press a key</td>
<td>A general cause, for example <code>Rate limit</code>, or no text</td>
</tr>
<tr>
<td>You cancel the turn</td>
<td><code>idle</code></td>
<td>—</td>
</tr>
<tr>
<td>A subagent runs</td>
<td><code>working</code>, as the child record <code>sub/&lt;id&gt;</code></td>
<td>The name of the agent, as the title</td>
</tr>
<tr>
<td>A background job runs</td>
<td><code>working</code>, as the child record <code>job/&lt;id&gt;</code></td>
<td>The type of the job, as the title</td>
</tr>
<tr>
<td>Kit stops</td>
<td>All records are cleared</td>
<td>—</td>
</tr>
</tbody>
</table>
<p>Each report has <code>app=kit</code>. The kind of a blocked turn is <code>permission</code>,
<code>question</code> or <code>auth</code>:</p>
<ul>
<li>The <code>sudo</code> password prompt of the shell tool is <code>auth</code>.</li>
<li>A prompt of an extension is <code>question</code>, unless the extension
<a href="#extensions">sets a different kind</a>.</li>
<li>An overlay of an extension is <code>question</code>.</li>
</ul>
<p><code>done</code> and <code>error</code> tell you that there is a result that you did not see. A
key press, a paste or a mouse click in Kit shows that you are there, so the
state goes back to <code>idle</code>. A turn that ends while more messages are in the
queue is not <code>done</code>: the next turn starts immediately.</p>
<p>A selector that you open yourself (<code>/model</code>, <code>/theme</code>, the session list) is
not <code>blocked</code>. No turn waits behind it, and you are there.</p>
<h2 id="what-the-text-contains"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#what-the-text-contains"><span class="icon icon-link"></span></a>What the text contains</h2>
<p>A terminal can show the text of a report in a notification, or send it to a
different device. Kit thus keeps the text general. It contains the name of a
tool, and it never contains the arguments of the tool, your prompt, the
question of a prompt or text from the model.</p>
<p>The name of a tool is in the text only if it is a tool that Kit gave to the
model. If the model calls a tool that does not exist, the name is text from
the model, and the report says <code>1 tool</code>.</p>
<p>The text of a failed turn is a general cause: <code>Rate limit</code>,
<code>Authentication failed</code>, <code>Provider not available</code>, <code>Context window full</code> or
<code>Request refused</code>. It is empty when Kit does not know the cause. The text of
the error itself is not in the report, because it can contain an address, the
name of an account or a part of the request. You find it in the transcript.</p>
<p>Text that a tool or the model prints cannot send a report: Kit draws the
transcript as cells, and an escape sequence in the transcript does not get to
the terminal.</p>
<h2 id="sessions"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#sessions"><span class="icon icon-link"></span></a>Sessions</h2>
<p>With a <a href="/advanced/remote-sessions">detachable session</a>, the reports go
through the daemon to each client that is attached, and the daemon keeps the
last report of each session:</p>
<ul>
<li>The session picker (<code>kit session attach</code>, <code>Ctrl+] s</code>) shows a mark for a
session that is not idle: <code>◐ working</code>, <code>▲ blocked</code>, <code>✓ done</code> or <code>✗ error</code>,
with the text of the report. Type <code>blocked</code> in the search line to find the
sessions that wait for you.</li>
<li>When you attach, your terminal gets the current state of the session. The
session reported it only once, possibly a long time before.</li>
<li>When you detach, switch or lose the connection, the client clears the
records in your terminal. The terminal then does not show the state of a
session that it does not show any more.</li>
</ul>
<p>The text that the picker shows comes from the program in the session, and for
a paired host from a different machine. The picker shows it as plain text: it
removes control characters and the characters that change the direction of
text.</p>
<h2 id="terminal-multiplexers"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#terminal-multiplexers"><span class="icon icon-link"></span></a>Terminal multiplexers</h2>
<p>tmux does not pass a sequence that it does not know to the terminal around
it (tested with tmux 3.8). Kit in a tmux pane works as before, but the
terminal outside tmux does not get the state. Other multiplexers can do the
same. Kit does not wrap the sequence for passthrough.</p>
<h2 id="turn-it-off"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#turn-it-off"><span class="icon icon-link"></span></a>Turn it off</h2>
<p>The reports are on by default. To turn them off, set the key in <code>.kit.yml</code>:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">program-status</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#005CC5;--shiki-dark:#79B8FF">false</span></span></code></pre>
<p>or set <code>KIT_PROGRAM_STATUS=false</code> in the environment. Do this if your
terminal shows the sequence as text.</p>
<p>The setting has an effect in two places:</p>
<ul>
<li>A Kit session reads it when it starts. With the setting off, the session
sends no reports. A session that runs already keeps the setting that it
started with.</li>
<li>The client that shows a <a href="/advanced/remote-sessions">detachable session</a> in
your terminal (<code>kit</code>, <code>kit session attach</code>) reads it each time it starts.
With the setting off, the client removes all OSC 7501 sequences from the
output before it writes to your terminal. Your terminal thus gets none from
a session that still sends reports: a session that is older than the
setting, or a session on a paired host.</li>
</ul>
<p><code>kit remote</code> does not read <code>.kit.yml</code>. For its client, use the environment
variable.</p>
<p>The session picker gets the state from the daemon and not from your terminal.
It continues to show the state of each session that sends reports.</p>
<p>Only the interactive UI sends reports. Non-interactive runs (<code>kit "prompt"</code>,
<code>--quiet</code>, <code>--json</code>) and ACP mode do not.</p>
<h2 id="extensions"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#extensions"><span class="icon icon-link"></span></a>Extensions</h2>
<p>A prompt that opens during a turn stops the turn until you answer. Kit
reports the session as <code>blocked</code> with the kind <code>question</code>. An extension that
asks for an approval can say so, and a terminal can then show a different
mark for it:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">result </span><span style="color:#D73A49;--shiki-dark:#F97583">:=</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> ctx.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">PromptConfirm</span><span style="color:#24292E;--shiki-dark:#E1E4E8">(</span><span style="color:#6F42C1;--shiki-dark:#B392F0">ext</span><span style="color:#24292E;--shiki-dark:#E1E4E8">.</span><span style="color:#6F42C1;--shiki-dark:#B392F0">PromptConfirmConfig</span><span style="color:#24292E;--shiki-dark:#E1E4E8">{</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    Message: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">"Allow this command?"</span><span style="color:#24292E;--shiki-dark:#E1E4E8">,</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">    Kind:    ext.PromptKindPermission,</span></span>
<span class="line"><span style="color:#24292E;--shiki-dark:#E1E4E8">})</span></span></code></pre>
<table>
<thead>
<tr>
<th>Kind</th>
<th>Use it for</th>
</tr>
</thead>
<tbody>
<tr>
<td><code>ext.PromptKindQuestion</code></td>
<td>A prompt that asks for an answer (the default)</td>
</tr>
<tr>
<td><code>ext.PromptKindPermission</code></td>
<td>A prompt that asks you to approve an operation, for example a tool call</td>
</tr>
<tr>
<td><code>ext.PromptKindAuth</code></td>
<td>A prompt that asks for a login, a token or a password</td>
</tr>
</tbody>
</table>
<p><code>PromptSelectConfig</code>, <code>PromptMultiSelectConfig</code>, <code>PromptConfirmConfig</code> and
<code>PromptInputConfig</code> all have the <code>Kind</code> field. The kind does not change how
the prompt looks or works. Kit sends only the kind, not the message of the
prompt.</p>`,headings:[{depth:2,text:`What Kit reports`,id:`what-kit-reports`},{depth:2,text:`What the text contains`,id:`what-the-text-contains`},{depth:2,text:`Sessions`,id:`sessions`},{depth:2,text:`Terminal multiplexers`,id:`terminal-multiplexers`},{depth:2,text:`Turn it off`,id:`turn-it-off`},{depth:2,text:`Extensions`,id:`extensions`}],raw:`
# Program Status

A turn can run for many minutes. During that time you frequently work in a
different tab, pane or session, and you must look at Kit again and again to
know if it is done or if it waits for an answer.

The interactive UI tells the terminal what it does, with the
[Program Status Protocol](https://www.superlogical.com/rex/docs/build/program-status)
(OSC 7501). A terminal that knows the protocol can show the state where you
look: in the tab, in the sidebar or in a notification. A terminal that does
not know the sequence ignores it, so there is nothing to set up.

The protocol is a draft (revision 0.4). Its details can change, and Kit will
follow it.

## What Kit reports

| Condition in Kit | State | Text |
|------------------|-------|------|
| The agent or a \`!\` shell command runs | \`working\` | The name of the tool that runs, or \`2 tools\` |
| A retry waits | \`working\` | \`Retry 2\` |
| A prompt or an overlay of an extension opens during a turn | \`blocked\`, with a kind | \`Approval needed\`, \`Answer needed\` or \`Password needed\` |
| The turn ends correctly | \`done\`, then \`idle\` when you next press a key | — |
| The turn fails | \`error\`, then \`idle\` when you next press a key | A general cause, for example \`Rate limit\`, or no text |
| You cancel the turn | \`idle\` | — |
| A subagent runs | \`working\`, as the child record \`sub/<id>\` | The name of the agent, as the title |
| A background job runs | \`working\`, as the child record \`job/<id>\` | The type of the job, as the title |
| Kit stops | All records are cleared | — |

Each report has \`app=kit\`. The kind of a blocked turn is \`permission\`,
\`question\` or \`auth\`:

- The \`sudo\` password prompt of the shell tool is \`auth\`.
- A prompt of an extension is \`question\`, unless the extension
  [sets a different kind](#extensions).
- An overlay of an extension is \`question\`.

\`done\` and \`error\` tell you that there is a result that you did not see. A
key press, a paste or a mouse click in Kit shows that you are there, so the
state goes back to \`idle\`. A turn that ends while more messages are in the
queue is not \`done\`: the next turn starts immediately.

A selector that you open yourself (\`/model\`, \`/theme\`, the session list) is
not \`blocked\`. No turn waits behind it, and you are there.

## What the text contains

A terminal can show the text of a report in a notification, or send it to a
different device. Kit thus keeps the text general. It contains the name of a
tool, and it never contains the arguments of the tool, your prompt, the
question of a prompt or text from the model.

The name of a tool is in the text only if it is a tool that Kit gave to the
model. If the model calls a tool that does not exist, the name is text from
the model, and the report says \`1 tool\`.

The text of a failed turn is a general cause: \`Rate limit\`,
\`Authentication failed\`, \`Provider not available\`, \`Context window full\` or
\`Request refused\`. It is empty when Kit does not know the cause. The text of
the error itself is not in the report, because it can contain an address, the
name of an account or a part of the request. You find it in the transcript.

Text that a tool or the model prints cannot send a report: Kit draws the
transcript as cells, and an escape sequence in the transcript does not get to
the terminal.

## Sessions

With a [detachable session](/advanced/remote-sessions), the reports go
through the daemon to each client that is attached, and the daemon keeps the
last report of each session:

- The session picker (\`kit session attach\`, \`Ctrl+] s\`) shows a mark for a
  session that is not idle: \`◐ working\`, \`▲ blocked\`, \`✓ done\` or \`✗ error\`,
  with the text of the report. Type \`blocked\` in the search line to find the
  sessions that wait for you.
- When you attach, your terminal gets the current state of the session. The
  session reported it only once, possibly a long time before.
- When you detach, switch or lose the connection, the client clears the
  records in your terminal. The terminal then does not show the state of a
  session that it does not show any more.

The text that the picker shows comes from the program in the session, and for
a paired host from a different machine. The picker shows it as plain text: it
removes control characters and the characters that change the direction of
text.

## Terminal multiplexers

tmux does not pass a sequence that it does not know to the terminal around
it (tested with tmux 3.8). Kit in a tmux pane works as before, but the
terminal outside tmux does not get the state. Other multiplexers can do the
same. Kit does not wrap the sequence for passthrough.

## Turn it off

The reports are on by default. To turn them off, set the key in \`.kit.yml\`:

\`\`\`yaml
program-status: false
\`\`\`

or set \`KIT_PROGRAM_STATUS=false\` in the environment. Do this if your
terminal shows the sequence as text.

The setting has an effect in two places:

- A Kit session reads it when it starts. With the setting off, the session
  sends no reports. A session that runs already keeps the setting that it
  started with.
- The client that shows a [detachable session](/advanced/remote-sessions) in
  your terminal (\`kit\`, \`kit session attach\`) reads it each time it starts.
  With the setting off, the client removes all OSC 7501 sequences from the
  output before it writes to your terminal. Your terminal thus gets none from
  a session that still sends reports: a session that is older than the
  setting, or a session on a paired host.

\`kit remote\` does not read \`.kit.yml\`. For its client, use the environment
variable.

The session picker gets the state from the daemon and not from your terminal.
It continues to show the state of each session that sends reports.

Only the interactive UI sends reports. Non-interactive runs (\`kit "prompt"\`,
\`--quiet\`, \`--json\`) and ACP mode do not.

## Extensions

A prompt that opens during a turn stops the turn until you answer. Kit
reports the session as \`blocked\` with the kind \`question\`. An extension that
asks for an approval can say so, and a terminal can then show a different
mark for it:

\`\`\`go
result := ctx.PromptConfirm(ext.PromptConfirmConfig{
    Message: "Allow this command?",
    Kind:    ext.PromptKindPermission,
})
\`\`\`

| Kind | Use it for |
|------|-----------|
| \`ext.PromptKindQuestion\` | A prompt that asks for an answer (the default) |
| \`ext.PromptKindPermission\` | A prompt that asks you to approve an operation, for example a tool call |
| \`ext.PromptKindAuth\` | A prompt that asks for a login, a token or a password |

\`PromptSelectConfig\`, \`PromptMultiSelectConfig\`, \`PromptConfirmConfig\` and
\`PromptInputConfig\` all have the \`Kind\` field. The kind does not change how
the prompt looks or works. Kit sends only the kind, not the message of the
prompt.
`};export{e as default};