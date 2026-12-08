var e={frontmatter:{title:`Remote Sessions`,description:`Run Kit in detachable sessions — on this machine, or on another over an end-to-end encrypted iroh connection.`,hidden:!1,toc:!0,ogImage:`/og-image.png`,draft:!1},html:`<h1 id="remote-sessions"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#remote-sessions"><span class="icon icon-link"></span></a>Remote Sessions</h1>
<p>Kit can run as a daemon that hosts <strong>detachable sessions</strong>: a session keeps
running when you close the terminal, and you can reattach to it later,
switch between several like tmux, or share one with someone else. The
daemon can be on this machine or on another.</p>
<p>When a daemon is running on this machine, <strong><code>kit</code> itself is detachable</strong> —
there is nothing extra to type:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#005CC5;--shiki-dark:#79B8FF">cd</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> ~/project</span></span>
<span class="line"><span style="color:#6F42C1;--shiki-dark:#B392F0">kit</span><span style="color:#6A737D;--shiki-dark:#6A737D">                 # same command, same directory, same flags</span></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D"># Ctrl+] d          # detach; the agent keeps working</span></span>
<span class="line"><span style="color:#6F42C1;--shiki-dark:#B392F0">kit</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> attach</span><span style="color:#6A737D;--shiki-dark:#6A737D">          # come back to it</span></span></code></pre>
<p>When no daemon is running, <code>kit</code> runs in your terminal exactly as it
always has. See <a href="#detachable-by-default">Detachable by default</a> for the
exact rule, and skip to <a href="#sessions-on-this-machine">Sessions on this
machine</a> for the local setup — no pairing and
no configuration are needed.</p>
<p>The rest of this page covers <strong>remote</strong> sessions. All work — the agent,
tools, extensions, sessions — happens on the daemon host; your local
terminal just renders it. The transport is <a href="https://iroh.computer">iroh</a>:
a direct, end-to-end encrypted QUIC connection that holes through NATs and
falls back to relays.</p>
<p>Access is <strong>pairing-based</strong>. A client pairs with the host once — with a
one-time code and an explicit accept/reject on the host's terminal — and
from then on reconnects by name with its own signing key. For normal
reconnects no code is needed, and the host can revoke any client at any
time. (If the host's daemon identity file is deleted, its endpoint id
rotates and every client pairs again.)</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D"># On the host: start the daemon</span></span>
<span class="line"><span style="color:#6F42C1;--shiki-dark:#B392F0">kit</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> daemon</span></span>
<span class="line"></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D"># On the host: open a pairing window (shows a one-time code)</span></span>
<span class="line"><span style="color:#6F42C1;--shiki-dark:#B392F0">kit</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> daemon</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> pair</span></span>
<span class="line"></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D"># On the client: pair (the host terminal asks you to accept)</span></span>
<span class="line"><span style="color:#6F42C1;--shiki-dark:#B392F0">kit</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> remote</span><span style="color:#005CC5;--shiki-dark:#79B8FF"> --pair</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> A1B2C3D4</span></span>
<span class="line"><span style="color:#6F42C1;--shiki-dark:#B392F0">Save</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> this</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> host</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> as</span><span style="color:#24292E;--shiki-dark:#E1E4E8"> [workstation]: homelab</span></span>
<span class="line"></span>
<span class="line"><span style="color:#6A737D;--shiki-dark:#6A737D"># On the client: connect — no code needed, ever again</span></span>
<span class="line"><span style="color:#6F42C1;--shiki-dark:#B392F0">kit</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> remote</span><span style="color:#005CC5;--shiki-dark:#79B8FF"> --host</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> homelab</span></span></code></pre>
<p>On connection the daemon reports its <strong>live sessions</strong>; when any exist, an
in-client picker lets you attach to one (the session's screen repaints
exactly where it left off) or start a new one — a fresh child shows the
working-directory picker (starting in the daemon user's home directory).
The session behaves exactly like a local one: extensions, widgets, tool
rendering, and session persistence all run on the daemon host.</p>
<h2 id="requirements"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#requirements"><span class="icon icon-link"></span></a>Requirements</h2>
<ul>
<li>Both machines run a recent <code>kit</code> build. The iroh transport is part of
the single <code>kit</code> binary — no extra components.</li>
<li>Outbound internet access for iroh discovery and, when a direct path cannot
be punched, the n0 relay fleet.</li>
</ul>
<h2 id="commands"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#commands"><span class="icon icon-link"></span></a>Commands</h2>
<table>
<thead>
<tr>
<th>Command</th>
<th>Side</th>
<th>Purpose</th>
</tr>
</thead>
<tbody>
<tr>
<td><code>kit daemon</code></td>
<td>host</td>
<td>Host sessions for paired clients</td>
</tr>
<tr>
<td><code>kit daemon pair</code></td>
<td>host</td>
<td>Open a 10-minute pairing window; confirm requests on this terminal</td>
</tr>
<tr>
<td><code>kit daemon pair --list</code></td>
<td>host</td>
<td>List paired clients with fingerprints</td>
</tr>
<tr>
<td><code>kit daemon pair --revoke &lt;fp&gt;</code></td>
<td>host</td>
<td>Revoke a paired client</td>
</tr>
<tr>
<td><code>kit daemon status</code></td>
<td>host</td>
<td>Endpoint, paired clients, active sessions</td>
</tr>
<tr>
<td><code>kit remote --pair &lt;code&gt;</code></td>
<td>client</td>
<td>Pair with a host and save it under a name</td>
</tr>
<tr>
<td><code>kit remote --host &lt;name&gt;</code></td>
<td>client</td>
<td>Connect to a paired host</td>
</tr>
<tr>
<td><code>kit remote --list</code></td>
<td>client</td>
<td>List saved hosts</td>
</tr>
<tr>
<td><code>kit remote --forget &lt;name&gt;</code></td>
<td>client</td>
<td>Forget a saved host</td>
</tr>
<tr>
<td><code>kit attach</code></td>
<td>either</td>
<td>Pick a session on this machine <strong>or any paired host</strong> (starts a local daemon if needed)</td>
</tr>
<tr>
<td><code>kit attach --host &lt;name&gt;</code></td>
<td>client</td>
<td>Attach on a paired host, with session switching</td>
</tr>
<tr>
<td><code>kit attach --all</code></td>
<td>client</td>
<td>Pick across every paired host <strong>without</strong> starting a local daemon first</td>
</tr>
<tr>
<td><code>kit ls</code></td>
<td>either</td>
<td>List live sessions (<code>--all</code> includes paired hosts)</td>
</tr>
<tr>
<td><code>kit --no-daemon</code></td>
<td>either</td>
<td>Run in this terminal, even when a daemon could host the session</td>
</tr>
</tbody>
</table>
<h2 id="detachable-by-default"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#detachable-by-default"><span class="icon icon-link"></span></a>Detachable by default</h2>
<p>A plain <code>kit</code> becomes a daemon-hosted session whenever the local daemon is
running. The session is the <strong>same command</strong>: it starts in the directory
you ran it from, with the arguments you gave it, and with the credentials
and <code>PATH</code> from your shell. Nothing about the agent, the extensions, or
session persistence changes — only where the process lives.</p>
<p>Start the daemon once and it stays:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#6F42C1;--shiki-dark:#B392F0">kit</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> daemon</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> service</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> install</span><span style="color:#6A737D;--shiki-dark:#6A737D">   # systemd user service (recommended)</span></span>
<span class="line"><span style="color:#6F42C1;--shiki-dark:#B392F0">kit</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> daemon</span><span style="color:#6A737D;--shiki-dark:#6A737D">                   # or run it in a terminal</span></span></code></pre>
<p>Kit runs <strong>in your terminal</strong>, undetachable, whenever hosting it would
change what the command means:</p>
<table>
<thead>
<tr>
<th>Case</th>
<th>Why</th>
</tr>
</thead>
<tbody>
<tr>
<td>No daemon is running</td>
<td>Nothing to host it; this is the default state</td>
</tr>
<tr>
<td><code>--no-daemon</code>, or <code>KIT_NO_DAEMON=1</code></td>
<td>You asked for this terminal</td>
</tr>
<tr>
<td><code>daemon-mode: never</code> in the config</td>
<td>Same, as a standing preference</td>
</tr>
<tr>
<td>A one-shot prompt (<code>kit "..."</code>, <code>kit @file.go "..."</code>)</td>
<td>The caller is waiting for output, not for a session to detach from</td>
</tr>
<tr>
<td><code>--quiet</code> or <code>--json</code></td>
<td>Consumed by a pipe; a relayed terminal is the wrong shape</td>
</tr>
<tr>
<td>stdin or stdout is not a terminal</td>
<td>A session is a relayed PTY; there is nothing to relay</td>
</tr>
<tr>
<td>Already inside a session</td>
<td>Including a <code>kit</code> the agent runs from its own shell tool</td>
</tr>
</tbody>
</table>
<p>Set the standing preference in any <code>.kit.yml</code>:</p>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">daemon-mode</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">auto</span><span style="color:#6A737D;--shiki-dark:#6A737D">    # host when a daemon is running (the default)</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">daemon-mode</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">never</span><span style="color:#6A737D;--shiki-dark:#6A737D">   # always run in this terminal</span></span>
<span class="line"><span style="color:#22863A;--shiki-dark:#85E89D">daemon-mode</span><span style="color:#24292E;--shiki-dark:#E1E4E8">: </span><span style="color:#032F62;--shiki-dark:#9ECBFF">always</span><span style="color:#6A737D;--shiki-dark:#6A737D">  # start a daemon on demand, then host</span></span></code></pre>
<p><code>always</code> starts a daemon for you the first time you need one. If it cannot
be started, kit runs in your terminal and says so rather than failing.</p>
<p>Only the <strong>local socket</strong> carries your directory, arguments and
environment. A paired remote client never does — a directory from another
machine names nothing here, and accepting an argument list from a peer
would make pairing equivalent to arbitrary execution. Remote sessions
therefore still open the working-directory picker, as they always have.</p>
<p>A session gets the <strong>full environment</strong> of the terminal you ran <code>kit</code> in,
as a <code>kit</code> run in that terminal would. This includes API keys for tools,
and the variables of a <code>direnv</code> or <code>nix develop</code> shell. A variable that you
unset in the terminal is also unset in the session. The daemon's own
environment is not used, except for the variables the daemon owns (its
runtime and cache directories, the terminal description, and the
per-session files). The daemon never takes these from a client.
Variables that describe only your shell (<code>PWD</code>, <code>OLDPWD</code>, <code>SHLVL</code>, <code>_</code>,
<code>SSH_TTY</code>) are not sent.</p>
<p>A large environment is sent in more than one frame. A daemon from an
older release cannot join the frames. For that daemon, kit removes the
largest variables until the environment fits, tells you which variables
it removed, and uses the daemon's values for them. Restart the daemon with
the current kit to send the full environment.</p>
<h2 id="sessions-on-this-machine"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#sessions-on-this-machine"><span class="icon icon-link"></span></a>Sessions on this machine</h2>
<p><code>kit attach</code> gives you the same detachable sessions without any pairing:
it talks to a daemon on this machine over a Unix socket in
<code>$XDG_RUNTIME_DIR/kit/</code>, and starts one if none is running. The socket is
<code>0600</code> inside a <code>0700</code> directory and every connection's peer uid is
checked, so only your own processes can reach it.</p>
<p>Where plain <code>kit</code> starts a session <strong>here</strong>, <code>kit attach</code> asks <em>which</em>
session — so it is the command to reach for when you want to go back to
something, or start one somewhere else. A new session from <code>kit attach</code>
opens the working-directory picker, rooted in the directory you ran it
from.</p>
<p>The picker it opens is <strong>not</strong> limited to this machine: it lists the local
daemon's sessions followed by those on every paired host, each group under
its host name. Plain <code>kit attach</code> is therefore the one command that shows
everything you can attach to, wherever it is running — you only need
<code>--host</code> to go straight to a particular machine.</p>
<p>That means <code>kit attach</code> queries your paired hosts before it can draw, so a
host that is asleep costs the picker up to eight seconds (the same
per-host timeout as <code>Ctrl+] w</code>, and hosts are queried in parallel, so it
is eight seconds total rather than eight per host). <code>kit attach --new</code> and
<code>kit attach &lt;id&gt;</code> skip the query, because neither one opens a picker.</p>
<p>When nothing is live anywhere — no local sessions and no reachable remote
ones — <code>kit attach</code> skips the picker entirely and starts a new session,
which opens the working-directory picker.</p>
<p>Each row of the picker shows what its session does, when the session is not
idle: <code>◐ working</code>, <code>▲ blocked</code> (it waits for you), <code>✓ done</code> or <code>✗ error</code>.
The session reports this with the Program Status Protocol, and a terminal
that knows the protocol gets the same state when you attach. See
<a href="/advanced/program-status#sessions">Program Status</a>.</p>
<p><code>kit attach --all</code> lists the same sessions, with one difference: it draws
the picker <em>before</em> connecting anywhere, so choosing a remote session does
not start a local daemon you were not going to use. Plain <code>kit attach</code>
dials the local daemon first — starting one if none is running — because
that is where it looks for sessions before asking anyone else.</p>
<h2 id="sessions-and-daemon-restarts"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#sessions-and-daemon-restarts"><span class="icon icon-link"></span></a>Sessions and daemon restarts</h2>
<p>A session survives a <strong>client</strong> disconnect <em>and</em> a restart of the
<strong>daemon</strong>. Each session runs in a supervisor process of its own, which
owns the terminal and the kit process inside it; the daemon holds only a
socket to that supervisor. Stopping, restarting or upgrading the daemon
costs the socket and nothing else.</p>
<p>This is forced by the kernel rather than chosen. A pseudo-terminal master
cannot be re-opened for an existing slave, so whichever process holds the
master is the only one that can ever reach the session. Keeping it in the
daemon made the daemon's lifetime the session's lifetime; moving it into
a process whose only job is to hold it removes the coupling.</p>
<p>What that means in practice:</p>
<ul>
<li><code>systemctl --user restart kit</code> leaves every session running. The new
daemon scans for supervisor sockets, dials each one, and <strong>adopts</strong> the
sessions with their ids, names, working directories and uptimes intact.</li>
<li>A client that was attached does not exit. It keeps the screen, says
<code>The daemon went away. Session N is still running — reconnecting…</code>, and
reattaches by itself once a daemon answers. The supervisor replays the
recent output, so the screen comes back rather than staying blank.</li>
<li>The same holds for a hard crash: <code>SIGKILL</code>, a panic, or the OOM killer
takes the daemon and leaves the supervisors alone.</li>
<li>The generated systemd unit sets <code>KillMode=process</code> for this reason. The
default (<code>control-group</code>) and <code>KillMode=mixed</code> both end by killing
everything left in the cgroup, which would destroy every session on an
ordinary restart.</li>
</ul>
<p>A session ends when the work inside it ends: you exit the kit TUI, or you
stop the session deliberately. Nothing else stops it.</p>
<p>Two cases still end with the daemon, and both are reported rather than
silent:</p>
<ul>
<li>A daemon that could not start a supervisor hosts that session itself
and says so in the log. It works normally and dies with the daemon.</li>
<li>Windows has no local socket transport yet, so a Windows daemon hosts
every session itself. It does not advertise the <code>reattach</code> capability,
so clients do not promise the user something the daemon cannot deliver.</li>
</ul>
<p>On the next start the daemon sweeps only what it can prove is both <strong>its
own</strong> and <strong>unreachable</strong>: a session recorded by a previous run whose
terminal died with it. A supervisor it could not talk to — one speaking
another protocol version, say — is left strictly alone, because the work
inside it is real and an unreadable supervisor is no reason to destroy it.</p>
<p>A session is only ever signalled when the daemon can <strong>prove</strong> it owns
it: the process is checked against a marker inherited from the daemon
that spawned it. A process that cannot be identified is left alone, so
one daemon can never disturb another's sessions, and a recycled pid can
never be mistaken for a session.</p>
<p>Session ids are never reused. An id is written into the session's socket
name, into its scratch files, and into whatever you wrote down to
reattach with, so a new session is always numbered above every id that
has ever been handed out.</p>
<h2 id="versions-and-compatibility"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#versions-and-compatibility"><span class="icon icon-link"></span></a>Versions and compatibility</h2>
<p>A client and a daemon are two separate installations of the same program,
and nothing guarantees they were released together: upgrading the package
replaces the binary on disk while the daemon started from the old one
keeps running.</p>
<p>Compatibility is therefore decided by a <strong>protocol version</strong>, not by the
release version. It changes only when the wire format changes in a way
that an older peer genuinely cannot follow, which is rare. Everything
added since — new frames, new fields, new capabilities — is negotiated
through a <strong>feature bitmap</strong> instead: a peer that lacks a bit simply does
not get that behaviour, and the connection is unaffected.</p>
<p>So a daemon from an older release and a client from a newer one talk
normally, as long as the protocol version matches. A daemon so old that
it predates the capability exchange entirely is also fine: saying nothing
is read as "protocol v1, no optional features", which is exactly what
such a daemon is.</p>
<p><code>kit daemon status</code> reports both numbers:</p>
<pre><code>kit daemon is running (pid 4242, up 3d2h)
  Build:            v0.9.1
                    (this kit is v0.10.0 — restart the daemon to match)
  Protocol:         1
  Active sessions:  3
    surviving a restart: 3
</code></pre>
<p>The build line is information, never a reason to refuse a connection. It
is there for the moment you wonder why a feature you just installed is
missing from a daemon you started three weeks ago.</p>
<h2 id="session-keys"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#session-keys"><span class="icon icon-link"></span></a>Session keys</h2>
<p>Inside an attached session, <code>Ctrl+]</code> is the multiplexer prefix:</p>
<table>
<thead>
<tr>
<th>Chord</th>
<th>Action</th>
</tr>
</thead>
<tbody>
<tr>
<td><code>Ctrl+] d</code></td>
<td>Detach; the session keeps running</td>
</tr>
<tr>
<td><code>Ctrl+] s</code></td>
<td>Switch to another session</td>
</tr>
<tr>
<td><code>Ctrl+] c</code></td>
<td>Start a new session, in the same directory</td>
</tr>
<tr>
<td><code>Ctrl+] n</code> / <code>Ctrl+] p</code></td>
<td>Next / previous session</td>
</tr>
<tr>
<td><code>Ctrl+] w</code></td>
<td>Switch across paired hosts</td>
</tr>
<tr>
<td><code>Ctrl+] Ctrl+]</code></td>
<td>Send a literal <code>Ctrl+]</code> to the session</td>
</tr>
</tbody>
</table>
<p>The prefix is deliberately <strong>not</strong> <code>Ctrl+X</code>: that one belongs to the
session itself (<code>Ctrl+X s</code> steers, <code>Ctrl+X e</code> opens <code>$EDITOR</code>, and so on),
and every chord the client took would stop working over a connection. With
a separate prefix the keymap is identical whether kit runs locally or
through a session. <code>Ctrl+X d</code> still detaches, for compatibility.</p>
<p><code>Ctrl+] d</code> <strong>detaches</strong>: your terminal returns to the local shell and the
session keeps running on the host — type <code>/quit</code> inside the session to end
it for good. The parting message names the session (<code>kit attach 3</code>, or
<code>kit attach --host mev 3</code>), so reattaching is a copy away. Detached
sessions are listed on the next connect, so you can pick up exactly where
you left off.</p>
<p><code>Ctrl+] w</code> lists every <strong>other</strong> daemon: the paired hosts when you are on
this machine, and the paired hosts plus this machine when you are on a
remote one. There is always a way back home. Hosts are queried in
parallel, so one sleeping laptop no longer holds up the list; hosts that
do not answer within eight seconds are dropped from it, and <code>kit ls --all</code>
names them.</p>
<p>Several clients can also <strong>attach to the same session</strong> (tmux-style shared
view): every attached terminal mirrors the same screen, keystrokes from any
client go into the shared session, and the PTY is resized to the smallest
attached window. Pairing is the authorization — any paired client may list
and attach to any session. Attach rights end where pairing ends: revoking a
client cuts off all of its sessions.</p>
<h2 id="how-pairing-works"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#how-pairing-works"><span class="icon icon-link"></span></a>How pairing works</h2>
<ol>
<li><code>kit daemon pair</code> generates a fresh one-time code and opens a bootstrap
endpoint for <strong>10 minutes</strong> (or until one client pairs).</li>
<li><code>kit remote --pair &lt;code&gt;</code> proves knowledge of the code and presents the
client's signing public key.</li>
<li>The host terminal shows the request (<code>client fp=379d…8510</code>) and asks
<strong>Accept? [y/N]</strong> — the default is reject. Requests arriving while no
terminal can confirm (e.g. the service runs headless) are always denied.</li>
<li>On accept, the client's public key joins the host's allowlist
(<code>~/.config/kit/daemon/authorized.json</code>), and the client stores the
host's endpoint id (<code>~/.config/kit/remote/hosts.json</code>). The code is
burned.</li>
</ol>
<p>The code itself never grants access: it only makes the pairing window
reachable, and a human still has to approve. Pairing requests that fail the
code check never reach the prompt.</p>
<h2 id="how-reconnection-works"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#how-reconnection-works"><span class="icon icon-link"></span></a>How reconnection works</h2>
<p><code>kit remote --host &lt;name&gt;</code> dials the stored endpoint id and signs the
handshake with the client's private signing key; the host verifies the
signature against its allowlist. iroh's QUIC handshake additionally
authenticates the daemon against the stored endpoint id, so a malicious or
poisoned endpoint cannot impersonate the host.</p>
<h2 id="clipboard-images"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#clipboard-images"><span class="icon icon-link"></span></a>Clipboard images</h2>
<p><code>Ctrl-V</code> in a remote session attaches an image from the <strong>client
machine's</strong> clipboard: the client reads its own clipboard (via xclip /
wl-paste / osascript), streams the image over the tunnel, and the daemon
hands it to the session as a pending attachment — the same inline
thumbnail preview and <code>[N image(s) attached]</code> indicator a local paste
gets. Add your text and submit; <code>Ctrl-U</code> clears it.</p>
<ul>
<li>The clipboard tools must be installed on the <strong>client</strong> machine; the
daemon host needs none.</li>
<li><code>Ctrl-V</code> with no image on the clipboard is forwarded to the session
unchanged, so host-side <code>Ctrl-V</code> behavior (e.g. quoted-insert in an
embedded shell) is preserved.</li>
<li>The preview's rendering quality follows the same terminal detection as
local sessions — the daemon probes the real terminal through the
connection, so a kitty client gets true graphics and anything else gets
the half-block thumbnail. <code>KIT_IMAGE_PROTOCOL</code> works here too.</li>
<li>If the client runs inside <strong>tmux, screen or zellij</strong>, the session is told
so and renders accordingly (see <a href="#terminal-and-colors">Terminal and colors</a>).
Without that, a multiplexer answers the graphics probe on the terminal's
behalf and then discards the graphics themselves, and the pasted image
shows as an empty box.</li>
<li>Works in kitty (which reports <code>Ctrl-V</code> through the kitty keyboard
protocol) and in legacy terminals alike.</li>
</ul>
<h2 id="terminal-and-colors"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#terminal-and-colors"><span class="icon icon-link"></span></a>Terminal and colors</h2>
<p>A session renders into <strong>your</strong> terminal, but the daemon that spawns it
cannot see that terminal: between the two sits a pseudo-terminal, which
reports no color depth and answers no background-color query. So the
client describes its own terminal when it attaches, and the daemon starts
the session against that description — much as <code>ssh</code> forwards <code>TERM</code>.</p>
<p>Four things are forwarded:</p>
<table>
<thead>
<tr>
<th>Value</th>
<th>Source on the client</th>
<th>Seen by the session as</th>
</tr>
</thead>
<tbody>
<tr>
<td><code>TERM</code></td>
<td>the client's environment</td>
<td><code>TERM</code></td>
</tr>
<tr>
<td><code>COLORTERM</code></td>
<td>the client's environment</td>
<td><code>COLORTERM</code></td>
</tr>
<tr>
<td>Terminal background color</td>
<td>an OSC query the client runs before it hands over the terminal</td>
<td><code>KIT_REMOTE_BACKGROUND</code></td>
</tr>
<tr>
<td>Terminal multiplexer</td>
<td><code>TMUX</code> / <code>ZELLIJ</code> / <code>TERM</code> on the client</td>
<td><code>KIT_REMOTE_MULTIPLEXER</code></td>
</tr>
</tbody>
</table>
<p>The background color is what decides whether a theme renders its light or
its dark palette, so it is resolved on the client: the session's own query
would have to cross the pseudo-terminal — and, for a remote session, the
network — before it could draw its first frame. A terminal that does not
answer is forwarded as <code>unknown</code>, which reads as dark and stops the
session asking a question already known to go unanswered.</p>
<p>This applies to <strong>local sessions too</strong>, not just remote ones: a daemon
outlives the terminal that started it, and one started by systemd never
had a terminal at all. Without the forward, a session inherits the
daemon's environment and a 24-bit theme degrades to 256 colors. That
degradation is not an even dimming — every color snaps to the nearest cell
of a coarse cube, so the near-black surfaces a dark theme is built from
land on saturated corners and the session appears in colors the theme
never defines.</p>
<p>A few details worth knowing:</p>
<ul>
<li>The multiplexer is forwarded for the same reason the background color
is: <code>TMUX</code> and <code>ZELLIJ</code> name the pane of the process that reads them, so
they never cross the wire, and a session that cannot see the
multiplexer draws inline graphics the multiplexer throws away. The
daemon's own multiplexer variables are dropped along with them — a
daemon started from inside tmux describes a pane on the wrong machine.</li>
<li>If your terminal sets <code>TERM</code> but no <code>COLORTERM</code>, the daemon's own
<code>COLORTERM</code> is dropped rather than inherited — claiming a color depth
your terminal never advertised is the same misreport in the other
direction.</li>
<li>If neither side names a <code>TERM</code>, the session falls back to
<code>xterm-256color</code>.</li>
<li>Each session keeps the description of the client that <strong>started</strong> it.
In a <a href="#session-keys">shared session</a>, or after reattaching from a
different terminal, the palette stays the one the session was created
with; start a new session to pick up a new terminal's capabilities.</li>
<li>Everything on the <a href="/themes">Themes</a> page works normally inside a
session — <code>/theme</code>, config files, and the persisted preference are all
read on the daemon host.</li>
</ul>
<h2 id="security-notes"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#security-notes"><span class="icon icon-link"></span></a>Security notes</h2>
<ul>
<li>The client's signing key lives in <code>~/.config/kit/remote/identity.key</code>
(0600). The host stores only public keys — there are no shared secrets.</li>
<li>Deleting the host's <code>~/.config/kit/daemon/identity.key</code> changes its
endpoint id; every client must pair again.</li>
<li>Revocation is immediate and one-sided: <code>kit daemon pair --revoke &lt;fp&gt;</code>
(prefix matching works; ambiguous prefixes are refused).</li>
<li>The daemon holds a per-user lock; a second instance refuses to start. See
<code>kit daemon status</code>.</li>
</ul>
<h2 id="systemd"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#systemd"><span class="icon icon-link"></span></a>systemd</h2>
<pre class="shiki shiki-themes github-light github-dark" style="background-color:#fff;--shiki-dark-bg:#24292e;color:#24292e;--shiki-dark:#e1e4e8" tabindex="0"><code><span class="line"><span style="color:#6F42C1;--shiki-dark:#B392F0">kit</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> daemon</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> service</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> install</span><span style="color:#6A737D;--shiki-dark:#6A737D">   # writes ~/.config/systemd/user/kit.service, enables + starts it</span></span>
<span class="line"><span style="color:#6F42C1;--shiki-dark:#B392F0">kit</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> daemon</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> status</span><span style="color:#6A737D;--shiki-dark:#6A737D">            # endpoint, paired clients, active sessions</span></span>
<span class="line"><span style="color:#6F42C1;--shiki-dark:#B392F0">systemctl</span><span style="color:#005CC5;--shiki-dark:#79B8FF"> --user</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> status</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> kit</span><span style="color:#6A737D;--shiki-dark:#6A737D">  # manage the service directly</span></span>
<span class="line"><span style="color:#6F42C1;--shiki-dark:#B392F0">kit</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> daemon</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> service</span><span style="color:#032F62;--shiki-dark:#9ECBFF"> remove</span><span style="color:#6A737D;--shiki-dark:#6A737D">    # stop and uninstall</span></span></code></pre>
<p><code>install</code> captures provider credentials from your current shell
(<code>*_API_KEY</code>, <code>*_TOKEN</code>, <code>PROVIDER_*</code>, and similar) into
<code>~/.config/kit/daemon.env</code>, which the unit loads via <code>EnvironmentFile</code>. Edit
that file and run <code>systemctl --user restart kit</code> when keys change. The
service runs without a terminal, so pairing requests are denied while it is
the only thing running — pair interactively with <code>kit daemon pair</code> (the
allowlist is shared).</p>
<h2 id="troubleshooting"><a class="heading-anchor" aria-hidden="" tabindex="-1" href="#troubleshooting"><span class="icon icon-link"></span></a>Troubleshooting</h2>
<table>
<thead>
<tr>
<th>Symptom</th>
<th>Cause and fix</th>
</tr>
</thead>
<tbody>
<tr>
<td><code>another instance is already running</code></td>
<td>A daemon (or service) already holds the lock — see <code>kit daemon status</code></td>
</tr>
<tr>
<td><code>no daemon is live for this pairing code</code></td>
<td>The pairing window expired or a client already paired; open a new one with <code>kit daemon pair</code></td>
</tr>
<tr>
<td><code>the pairing request was rejected on the host</code></td>
<td>The request reached the host and was declined; ask the host user to rerun <code>kit daemon pair</code></td>
</tr>
<tr>
<td><code>the host no longer knows this machine</code></td>
<td>The client was revoked — pair again</td>
</tr>
<tr>
<td><code>could not reach the daemon</code></td>
<td>Network or relay issue; check connectivity on both sides</td>
</tr>
<tr>
<td>Session dies with <code>API key not provided</code></td>
<td>The daemon environment is missing provider keys — for the systemd service, edit <code>~/.config/kit/daemon.env</code> and restart</td>
</tr>
<tr>
<td>Detached by accident</td>
<td>Just reconnect with <code>kit remote --host &lt;name&gt;</code>; the daemon keeps running</td>
</tr>
</tbody>
</table>`,headings:[{depth:2,text:`Requirements`,id:`requirements`},{depth:2,text:`Commands`,id:`commands`},{depth:2,text:`Detachable by default`,id:`detachable-by-default`},{depth:2,text:`Sessions on this machine`,id:`sessions-on-this-machine`},{depth:2,text:`Sessions and daemon restarts`,id:`sessions-and-daemon-restarts`},{depth:2,text:`Versions and compatibility`,id:`versions-and-compatibility`},{depth:2,text:`Session keys`,id:`session-keys`},{depth:2,text:`How pairing works`,id:`how-pairing-works`},{depth:2,text:`How reconnection works`,id:`how-reconnection-works`},{depth:2,text:`Clipboard images`,id:`clipboard-images`},{depth:2,text:`Terminal and colors`,id:`terminal-and-colors`},{depth:2,text:`Security notes`,id:`security-notes`},{depth:2,text:`systemd`,id:`systemd`},{depth:2,text:`Troubleshooting`,id:`troubleshooting`}],raw:`
# Remote Sessions

Kit can run as a daemon that hosts **detachable sessions**: a session keeps
running when you close the terminal, and you can reattach to it later,
switch between several like tmux, or share one with someone else. The
daemon can be on this machine or on another.

When a daemon is running on this machine, **\`kit\` itself is detachable** —
there is nothing extra to type:

\`\`\`bash
cd ~/project
kit                 # same command, same directory, same flags
# Ctrl+] d          # detach; the agent keeps working
kit attach          # come back to it
\`\`\`

When no daemon is running, \`kit\` runs in your terminal exactly as it
always has. See [Detachable by default](#detachable-by-default) for the
exact rule, and skip to [Sessions on this
machine](#sessions-on-this-machine) for the local setup — no pairing and
no configuration are needed.

The rest of this page covers **remote** sessions. All work — the agent,
tools, extensions, sessions — happens on the daemon host; your local
terminal just renders it. The transport is [iroh](https://iroh.computer):
a direct, end-to-end encrypted QUIC connection that holes through NATs and
falls back to relays.

Access is **pairing-based**. A client pairs with the host once — with a
one-time code and an explicit accept/reject on the host's terminal — and
from then on reconnects by name with its own signing key. For normal
reconnects no code is needed, and the host can revoke any client at any
time. (If the host's daemon identity file is deleted, its endpoint id
rotates and every client pairs again.)

\`\`\`bash
# On the host: start the daemon
kit daemon

# On the host: open a pairing window (shows a one-time code)
kit daemon pair

# On the client: pair (the host terminal asks you to accept)
kit remote --pair A1B2C3D4
Save this host as [workstation]: homelab

# On the client: connect — no code needed, ever again
kit remote --host homelab
\`\`\`

On connection the daemon reports its **live sessions**; when any exist, an
in-client picker lets you attach to one (the session's screen repaints
exactly where it left off) or start a new one — a fresh child shows the
working-directory picker (starting in the daemon user's home directory).
The session behaves exactly like a local one: extensions, widgets, tool
rendering, and session persistence all run on the daemon host.

## Requirements

- Both machines run a recent \`kit\` build. The iroh transport is part of
  the single \`kit\` binary — no extra components.
- Outbound internet access for iroh discovery and, when a direct path cannot
  be punched, the n0 relay fleet.

## Commands

| Command | Side | Purpose |
|---------|------|---------|
| \`kit daemon\` | host | Host sessions for paired clients |
| \`kit daemon pair\` | host | Open a 10-minute pairing window; confirm requests on this terminal |
| \`kit daemon pair --list\` | host | List paired clients with fingerprints |
| \`kit daemon pair --revoke <fp>\` | host | Revoke a paired client |
| \`kit daemon status\` | host | Endpoint, paired clients, active sessions |
| \`kit remote --pair <code>\` | client | Pair with a host and save it under a name |
| \`kit remote --host <name>\` | client | Connect to a paired host |
| \`kit remote --list\` | client | List saved hosts |
| \`kit remote --forget <name>\` | client | Forget a saved host |
| \`kit attach\` | either | Pick a session on this machine **or any paired host** (starts a local daemon if needed) |
| \`kit attach --host <name>\` | client | Attach on a paired host, with session switching |
| \`kit attach --all\` | client | Pick across every paired host **without** starting a local daemon first |
| \`kit ls\` | either | List live sessions (\`--all\` includes paired hosts) |
| \`kit --no-daemon\` | either | Run in this terminal, even when a daemon could host the session |

## Detachable by default

A plain \`kit\` becomes a daemon-hosted session whenever the local daemon is
running. The session is the **same command**: it starts in the directory
you ran it from, with the arguments you gave it, and with the credentials
and \`PATH\` from your shell. Nothing about the agent, the extensions, or
session persistence changes — only where the process lives.

Start the daemon once and it stays:

\`\`\`bash
kit daemon service install   # systemd user service (recommended)
kit daemon                   # or run it in a terminal
\`\`\`

Kit runs **in your terminal**, undetachable, whenever hosting it would
change what the command means:

| Case | Why |
|------|-----|
| No daemon is running | Nothing to host it; this is the default state |
| \`--no-daemon\`, or \`KIT_NO_DAEMON=1\` | You asked for this terminal |
| \`daemon-mode: never\` in the config | Same, as a standing preference |
| A one-shot prompt (\`kit "..."\`, \`kit @file.go "..."\`) | The caller is waiting for output, not for a session to detach from |
| \`--quiet\` or \`--json\` | Consumed by a pipe; a relayed terminal is the wrong shape |
| stdin or stdout is not a terminal | A session is a relayed PTY; there is nothing to relay |
| Already inside a session | Including a \`kit\` the agent runs from its own shell tool |

Set the standing preference in any \`.kit.yml\`:

\`\`\`yaml
daemon-mode: auto    # host when a daemon is running (the default)
daemon-mode: never   # always run in this terminal
daemon-mode: always  # start a daemon on demand, then host
\`\`\`

\`always\` starts a daemon for you the first time you need one. If it cannot
be started, kit runs in your terminal and says so rather than failing.

Only the **local socket** carries your directory, arguments and
environment. A paired remote client never does — a directory from another
machine names nothing here, and accepting an argument list from a peer
would make pairing equivalent to arbitrary execution. Remote sessions
therefore still open the working-directory picker, as they always have.

A session gets the **full environment** of the terminal you ran \`kit\` in,
as a \`kit\` run in that terminal would. This includes API keys for tools,
and the variables of a \`direnv\` or \`nix develop\` shell. A variable that you
unset in the terminal is also unset in the session. The daemon's own
environment is not used, except for the variables the daemon owns (its
runtime and cache directories, the terminal description, and the
per-session files). The daemon never takes these from a client.
Variables that describe only your shell (\`PWD\`, \`OLDPWD\`, \`SHLVL\`, \`_\`,
\`SSH_TTY\`) are not sent.

A large environment is sent in more than one frame. A daemon from an
older release cannot join the frames. For that daemon, kit removes the
largest variables until the environment fits, tells you which variables
it removed, and uses the daemon's values for them. Restart the daemon with
the current kit to send the full environment.

## Sessions on this machine

\`kit attach\` gives you the same detachable sessions without any pairing:
it talks to a daemon on this machine over a Unix socket in
\`$XDG_RUNTIME_DIR/kit/\`, and starts one if none is running. The socket is
\`0600\` inside a \`0700\` directory and every connection's peer uid is
checked, so only your own processes can reach it.

Where plain \`kit\` starts a session **here**, \`kit attach\` asks *which*
session — so it is the command to reach for when you want to go back to
something, or start one somewhere else. A new session from \`kit attach\`
opens the working-directory picker, rooted in the directory you ran it
from.

The picker it opens is **not** limited to this machine: it lists the local
daemon's sessions followed by those on every paired host, each group under
its host name. Plain \`kit attach\` is therefore the one command that shows
everything you can attach to, wherever it is running — you only need
\`--host\` to go straight to a particular machine.

That means \`kit attach\` queries your paired hosts before it can draw, so a
host that is asleep costs the picker up to eight seconds (the same
per-host timeout as \`Ctrl+] w\`, and hosts are queried in parallel, so it
is eight seconds total rather than eight per host). \`kit attach --new\` and
\`kit attach <id>\` skip the query, because neither one opens a picker.

When nothing is live anywhere — no local sessions and no reachable remote
ones — \`kit attach\` skips the picker entirely and starts a new session,
which opens the working-directory picker.

Each row of the picker shows what its session does, when the session is not
idle: \`◐ working\`, \`▲ blocked\` (it waits for you), \`✓ done\` or \`✗ error\`.
The session reports this with the Program Status Protocol, and a terminal
that knows the protocol gets the same state when you attach. See
[Program Status](/advanced/program-status#sessions).

\`kit attach --all\` lists the same sessions, with one difference: it draws
the picker *before* connecting anywhere, so choosing a remote session does
not start a local daemon you were not going to use. Plain \`kit attach\`
dials the local daemon first — starting one if none is running — because
that is where it looks for sessions before asking anyone else.

## Sessions and daemon restarts

A session survives a **client** disconnect *and* a restart of the
**daemon**. Each session runs in a supervisor process of its own, which
owns the terminal and the kit process inside it; the daemon holds only a
socket to that supervisor. Stopping, restarting or upgrading the daemon
costs the socket and nothing else.

This is forced by the kernel rather than chosen. A pseudo-terminal master
cannot be re-opened for an existing slave, so whichever process holds the
master is the only one that can ever reach the session. Keeping it in the
daemon made the daemon's lifetime the session's lifetime; moving it into
a process whose only job is to hold it removes the coupling.

What that means in practice:

- \`systemctl --user restart kit\` leaves every session running. The new
  daemon scans for supervisor sockets, dials each one, and **adopts** the
  sessions with their ids, names, working directories and uptimes intact.
- A client that was attached does not exit. It keeps the screen, says
  \`The daemon went away. Session N is still running — reconnecting…\`, and
  reattaches by itself once a daemon answers. The supervisor replays the
  recent output, so the screen comes back rather than staying blank.
- The same holds for a hard crash: \`SIGKILL\`, a panic, or the OOM killer
  takes the daemon and leaves the supervisors alone.
- The generated systemd unit sets \`KillMode=process\` for this reason. The
  default (\`control-group\`) and \`KillMode=mixed\` both end by killing
  everything left in the cgroup, which would destroy every session on an
  ordinary restart.

A session ends when the work inside it ends: you exit the kit TUI, or you
stop the session deliberately. Nothing else stops it.

Two cases still end with the daemon, and both are reported rather than
silent:

- A daemon that could not start a supervisor hosts that session itself
  and says so in the log. It works normally and dies with the daemon.
- Windows has no local socket transport yet, so a Windows daemon hosts
  every session itself. It does not advertise the \`reattach\` capability,
  so clients do not promise the user something the daemon cannot deliver.

On the next start the daemon sweeps only what it can prove is both **its
own** and **unreachable**: a session recorded by a previous run whose
terminal died with it. A supervisor it could not talk to — one speaking
another protocol version, say — is left strictly alone, because the work
inside it is real and an unreadable supervisor is no reason to destroy it.

A session is only ever signalled when the daemon can **prove** it owns
it: the process is checked against a marker inherited from the daemon
that spawned it. A process that cannot be identified is left alone, so
one daemon can never disturb another's sessions, and a recycled pid can
never be mistaken for a session.

Session ids are never reused. An id is written into the session's socket
name, into its scratch files, and into whatever you wrote down to
reattach with, so a new session is always numbered above every id that
has ever been handed out.

## Versions and compatibility

A client and a daemon are two separate installations of the same program,
and nothing guarantees they were released together: upgrading the package
replaces the binary on disk while the daemon started from the old one
keeps running.

Compatibility is therefore decided by a **protocol version**, not by the
release version. It changes only when the wire format changes in a way
that an older peer genuinely cannot follow, which is rare. Everything
added since — new frames, new fields, new capabilities — is negotiated
through a **feature bitmap** instead: a peer that lacks a bit simply does
not get that behaviour, and the connection is unaffected.

So a daemon from an older release and a client from a newer one talk
normally, as long as the protocol version matches. A daemon so old that
it predates the capability exchange entirely is also fine: saying nothing
is read as "protocol v1, no optional features", which is exactly what
such a daemon is.

\`kit daemon status\` reports both numbers:

\`\`\`
kit daemon is running (pid 4242, up 3d2h)
  Build:            v0.9.1
                    (this kit is v0.10.0 — restart the daemon to match)
  Protocol:         1
  Active sessions:  3
    surviving a restart: 3
\`\`\`

The build line is information, never a reason to refuse a connection. It
is there for the moment you wonder why a feature you just installed is
missing from a daemon you started three weeks ago.

## Session keys

Inside an attached session, \`Ctrl+]\` is the multiplexer prefix:

| Chord | Action |
|-------|--------|
| \`Ctrl+] d\` | Detach; the session keeps running |
| \`Ctrl+] s\` | Switch to another session |
| \`Ctrl+] c\` | Start a new session, in the same directory |
| \`Ctrl+] n\` / \`Ctrl+] p\` | Next / previous session |
| \`Ctrl+] w\` | Switch across paired hosts |
| \`Ctrl+] Ctrl+]\` | Send a literal \`Ctrl+]\` to the session |

The prefix is deliberately **not** \`Ctrl+X\`: that one belongs to the
session itself (\`Ctrl+X s\` steers, \`Ctrl+X e\` opens \`$EDITOR\`, and so on),
and every chord the client took would stop working over a connection. With
a separate prefix the keymap is identical whether kit runs locally or
through a session. \`Ctrl+X d\` still detaches, for compatibility.

\`Ctrl+] d\` **detaches**: your terminal returns to the local shell and the
session keeps running on the host — type \`/quit\` inside the session to end
it for good. The parting message names the session (\`kit attach 3\`, or
\`kit attach --host mev 3\`), so reattaching is a copy away. Detached
sessions are listed on the next connect, so you can pick up exactly where
you left off.

\`Ctrl+] w\` lists every **other** daemon: the paired hosts when you are on
this machine, and the paired hosts plus this machine when you are on a
remote one. There is always a way back home. Hosts are queried in
parallel, so one sleeping laptop no longer holds up the list; hosts that
do not answer within eight seconds are dropped from it, and \`kit ls --all\`
names them.

Several clients can also **attach to the same session** (tmux-style shared
view): every attached terminal mirrors the same screen, keystrokes from any
client go into the shared session, and the PTY is resized to the smallest
attached window. Pairing is the authorization — any paired client may list
and attach to any session. Attach rights end where pairing ends: revoking a
client cuts off all of its sessions.

## How pairing works

1. \`kit daemon pair\` generates a fresh one-time code and opens a bootstrap
   endpoint for **10 minutes** (or until one client pairs).
2. \`kit remote --pair <code>\` proves knowledge of the code and presents the
   client's signing public key.
3. The host terminal shows the request (\`client fp=379d…8510\`) and asks
   **Accept? [y/N]** — the default is reject. Requests arriving while no
   terminal can confirm (e.g. the service runs headless) are always denied.
4. On accept, the client's public key joins the host's allowlist
   (\`~/.config/kit/daemon/authorized.json\`), and the client stores the
   host's endpoint id (\`~/.config/kit/remote/hosts.json\`). The code is
   burned.

The code itself never grants access: it only makes the pairing window
reachable, and a human still has to approve. Pairing requests that fail the
code check never reach the prompt.

## How reconnection works

\`kit remote --host <name>\` dials the stored endpoint id and signs the
handshake with the client's private signing key; the host verifies the
signature against its allowlist. iroh's QUIC handshake additionally
authenticates the daemon against the stored endpoint id, so a malicious or
poisoned endpoint cannot impersonate the host.

## Clipboard images

\`Ctrl-V\` in a remote session attaches an image from the **client
machine's** clipboard: the client reads its own clipboard (via xclip /
wl-paste / osascript), streams the image over the tunnel, and the daemon
hands it to the session as a pending attachment — the same inline
thumbnail preview and \`[N image(s) attached]\` indicator a local paste
gets. Add your text and submit; \`Ctrl-U\` clears it.

- The clipboard tools must be installed on the **client** machine; the
  daemon host needs none.
- \`Ctrl-V\` with no image on the clipboard is forwarded to the session
  unchanged, so host-side \`Ctrl-V\` behavior (e.g. quoted-insert in an
  embedded shell) is preserved.
- The preview's rendering quality follows the same terminal detection as
  local sessions — the daemon probes the real terminal through the
  connection, so a kitty client gets true graphics and anything else gets
  the half-block thumbnail. \`KIT_IMAGE_PROTOCOL\` works here too.
- If the client runs inside **tmux, screen or zellij**, the session is told
  so and renders accordingly (see [Terminal and colors](#terminal-and-colors)).
  Without that, a multiplexer answers the graphics probe on the terminal's
  behalf and then discards the graphics themselves, and the pasted image
  shows as an empty box.
- Works in kitty (which reports \`Ctrl-V\` through the kitty keyboard
  protocol) and in legacy terminals alike.

## Terminal and colors

A session renders into **your** terminal, but the daemon that spawns it
cannot see that terminal: between the two sits a pseudo-terminal, which
reports no color depth and answers no background-color query. So the
client describes its own terminal when it attaches, and the daemon starts
the session against that description — much as \`ssh\` forwards \`TERM\`.

Four things are forwarded:

| Value | Source on the client | Seen by the session as |
|-------|----------------------|------------------------|
| \`TERM\` | the client's environment | \`TERM\` |
| \`COLORTERM\` | the client's environment | \`COLORTERM\` |
| Terminal background color | an OSC query the client runs before it hands over the terminal | \`KIT_REMOTE_BACKGROUND\` |
| Terminal multiplexer | \`TMUX\` / \`ZELLIJ\` / \`TERM\` on the client | \`KIT_REMOTE_MULTIPLEXER\` |

The background color is what decides whether a theme renders its light or
its dark palette, so it is resolved on the client: the session's own query
would have to cross the pseudo-terminal — and, for a remote session, the
network — before it could draw its first frame. A terminal that does not
answer is forwarded as \`unknown\`, which reads as dark and stops the
session asking a question already known to go unanswered.

This applies to **local sessions too**, not just remote ones: a daemon
outlives the terminal that started it, and one started by systemd never
had a terminal at all. Without the forward, a session inherits the
daemon's environment and a 24-bit theme degrades to 256 colors. That
degradation is not an even dimming — every color snaps to the nearest cell
of a coarse cube, so the near-black surfaces a dark theme is built from
land on saturated corners and the session appears in colors the theme
never defines.

A few details worth knowing:

- The multiplexer is forwarded for the same reason the background color
  is: \`TMUX\` and \`ZELLIJ\` name the pane of the process that reads them, so
  they never cross the wire, and a session that cannot see the
  multiplexer draws inline graphics the multiplexer throws away. The
  daemon's own multiplexer variables are dropped along with them — a
  daemon started from inside tmux describes a pane on the wrong machine.
- If your terminal sets \`TERM\` but no \`COLORTERM\`, the daemon's own
  \`COLORTERM\` is dropped rather than inherited — claiming a color depth
  your terminal never advertised is the same misreport in the other
  direction.
- If neither side names a \`TERM\`, the session falls back to
  \`xterm-256color\`.
- Each session keeps the description of the client that **started** it.
  In a [shared session](#session-keys), or after reattaching from a
  different terminal, the palette stays the one the session was created
  with; start a new session to pick up a new terminal's capabilities.
- Everything on the [Themes](/themes) page works normally inside a
  session — \`/theme\`, config files, and the persisted preference are all
  read on the daemon host.

## Security notes

- The client's signing key lives in \`~/.config/kit/remote/identity.key\`
  (0600). The host stores only public keys — there are no shared secrets.
- Deleting the host's \`~/.config/kit/daemon/identity.key\` changes its
  endpoint id; every client must pair again.
- Revocation is immediate and one-sided: \`kit daemon pair --revoke <fp>\`
  (prefix matching works; ambiguous prefixes are refused).
- The daemon holds a per-user lock; a second instance refuses to start. See
  \`kit daemon status\`.

## systemd

\`\`\`bash
kit daemon service install   # writes ~/.config/systemd/user/kit.service, enables + starts it
kit daemon status            # endpoint, paired clients, active sessions
systemctl --user status kit  # manage the service directly
kit daemon service remove    # stop and uninstall
\`\`\`

\`install\` captures provider credentials from your current shell
(\`*_API_KEY\`, \`*_TOKEN\`, \`PROVIDER_*\`, and similar) into
\`~/.config/kit/daemon.env\`, which the unit loads via \`EnvironmentFile\`. Edit
that file and run \`systemctl --user restart kit\` when keys change. The
service runs without a terminal, so pairing requests are denied while it is
the only thing running — pair interactively with \`kit daemon pair\` (the
allowlist is shared).

## Troubleshooting

| Symptom | Cause and fix |
|---------|---------------|
| \`another instance is already running\` | A daemon (or service) already holds the lock — see \`kit daemon status\` |
| \`no daemon is live for this pairing code\` | The pairing window expired or a client already paired; open a new one with \`kit daemon pair\` |
| \`the pairing request was rejected on the host\` | The request reached the host and was declined; ask the host user to rerun \`kit daemon pair\` |
| \`the host no longer knows this machine\` | The client was revoked — pair again |
| \`could not reach the daemon\` | Network or relay issue; check connectivity on both sides |
| Session dies with \`API key not provided\` | The daemon environment is missing provider keys — for the systemd service, edit \`~/.config/kit/daemon.env\` and restart |
| Detached by accident | Just reconnect with \`kit remote --host <name>\`; the daemon keeps running |
`};export{e as default};