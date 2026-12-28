# Executor internals

Engineering notes for executor launch, delegated adapters, credential routing,
delegated resource ownership and structured Chat. The user guide is
[Agents and executors](../executors.md).

## Session identity

Session identity follows the live provider executable. A Grok Worker launched
with `grok --model claude-opus-5-6-high` is a Grok Session; a model
argument containing `claude` does not select the Claude transcript reader.
Visible delegated Workers are included in the mobile Session index even when
their lifecycle status is `unknown`. That status means Mewla lacks authoritative
turn evidence, and does not mean the provider process stopped.

## Delegated launch adapters

Older `~/.mewla/executors.toml` files may still contain `delegated_executor`,
`delegated_model` or `delegated_reasoning`. They load normally, but these keys
are ignored, and `mewla doctor` prints a one-line note that they are retired.
Delete them at any time. The `mewla worker defaults` and `mewla brain set-delegated`
commands and the `MEWLA_DELEGATED_EXECUTOR` lock no longer exist.

Claude and Grok delegated launches reuse the existing unattended client
adapters. Claude runs in `--permission-mode bypassPermissions` by default for Brain
host, delegated Workers and Calendar `scheduled_action`. An explicit
`--permission-mode bypassPermissions` or `--dangerously-skip-permissions` in
the executor command is the person's own choice and is kept. `default`,
`acceptEdits`, `dontAsk` and `plan` can stop at a prompt, so they are rejected
for delegated work. An explicit `--permission-mode auto`, which earlier releases
wrote, is rewritten to `bypassPermissions` by `work.MigrateClaudeAutoMode` (a
token-aware rewrite that keeps every other byte of the command) wherever Claude
is launched: `LoadExecutors`, `HardenClaudeCommand` (Brain host),
`ScheduledActionCommand` (Workers, Calendar, `resolveSpawnCommand`) and the
WebSocket `create_session` handler, which still receives old app presets. The
Brain host also hardens Grok through `PrepareDelegatedCommand`, so a
host on any provider never stops at an approval prompt. Pi/DSH retain their native
client behavior; extensions and authentication may still require setup.

### Why Claude defaults to bypassPermissions

Mewla used to start Claude in Auto mode, where a classifier reviews each
non-read-only action. It blocked authorized work (production deploys and read-only
checks, writes to outside services, a Worker's tunnel, Tailscale changes), and a
Brain-relayed approval never reached a Worker's classifier, so the Worker stalled
and Brain did the job itself. `bypassPermissions` checks nothing, so a Worker
carries out its brief without asking. What still limits it is the brief, Brain's
review of the result, and the boundaries Mewla itself enforces; no component
reviews an individual action.

- **Settings payload.** A routed (Model Profile) launch carries
  `{"permissions":{"defaultMode":"bypassPermissions"},"skipDangerousModePermissionPrompt":true}`
  in its `--settings` JSON next to the loopback route env. Claude keeps only the
  last `--settings` on a command line (tried on 2.1.310: two payloads are not
  merged), so that one payload carries everything.
- **First-run dialog.** The first bypass-mode launch of a Claude home shows a
  warning that waits for a keypress. `skipDangerousModePermissionPrompt` in the
  `--settings` JSON suppresses it (checked on a fresh HOME: without the key the
  dialog appears, with it the TUI starts in `bypass permissions on`). Mewla
  carries the key in three places: the hook file it passes with `--settings` to
  every visible Claude (`agentevents/claude`: Workers, scheduled actions); an
  inline `--settings` on the Brain host command (`HardenClaudeCommand`: the host
  is a hidden Session, which gets no hook file); and the routed payload above.
  A command with its own `--settings` file is left alone, as it is for the hook file.
- **Hooks on a routed launch.** Because Claude keeps only one `--settings`, a
  launch whose `--settings` is inline JSON (every routed launch: Brain's
  Workers, app Sessions, scheduled actions) gets the hook file's `hooks` merged
  into that JSON by `agentevents/claude.Adapter.PrepareLaunch`, next to the route
  env; every other byte of the command is kept. Inline JSON that brings its own
  `hooks` or `disableAllHooks`, a `--settings` naming a file, or a command with
  two `--settings` is left as written and followed from its transcript. Until
  2026-11-13 the route payload made the adapter leave the hook file off, so no
  routed Claude had hooks: no SessionStart binding, hook events or hook-answered
  permissions; their prompts reached Brain only as screen dialogs. The hooks are
  launch plumbing, not something a person reads: every command shown (the app's
  `worker_session.command`, so `session_created` and the Session list and
  details, and `mewla worker` output) leaves Mewla's `agent-event` hooks out of
  the inline JSON (`work.ShownCommand`); the Session keeps the full command.
- **Reported transcript path of a resumed conversation.** Resumed from another
  folder, Claude 2.1.323 reports on `SessionStart` (source `resume`) the
  transcript path for the new cwd, which does not exist, and the born-in file on
  the later hooks (`UserPromptSubmit`, `Stop`); the daemon rebinds to the latter
  on the next hook, and until then a reported file that is not there is looked
  for by its conversation id.
- **Root.** Claude refuses bypass mode for uid 0 unless it runs in a container
  or sandbox (`IS_SANDBOX=1`, Docker, bubblewrap). The daemon is documented as
  not supported as root, and Mewla does not set `IS_SANDBOX`.
- **No Auto mode.** `auto` is migrated to `bypassPermissions` at launch, so no
  Mewla-launched Claude runs a classifier. The Brain host's inline `--settings`
  also carries `permissions.defaultMode`, matching the routed payload.

### Permission prompts of a delegated Worker

The hook file registers `PermissionRequest` besides the events it already
followed.

**Bypass mode** (`cmd/mewla/unasked.go`). Brain's host asks through its own
hook (`agent-event brain`), everyone else through `agent-event claude`. A prompt
whose payload says `permission_mode` is `bypassPermissions`, other than
`AskUserQuestion` and `ExitPlanMode`, is answered in the hook at once: allow, or
deny with the reason when a Bash or Monitor command deletes a protected place
(`daemon/deletecheck`, whose package comment lists them). The Work records
`permission.auto_allowed` or `permission.refused`; neither is actionable, so
Brain is not woken.

Two prompts are not answered and go the way of a mode that asks. One without
`permission_suggestions`: Claude sends the field with a prompt of its own checks
and leaves it out of one a rule or a hook's "ask" raised (seen on 2.1.358). One
an `ask` rule of the Session's settings may cover (`daemon/watcher/claude_ask.go`,
matched generously). A plain `allow` would override both, and an `allow` with
`updatedInput` keeps Claude's own check open too, so neither can be left to
Claude.

The hook asks with a 5 second limit (`control.AgentEventRequest.Quick`); a
prompt somebody must answer comes back `Hold`, and the hook asks again with the
long limit.

Claude draws its dialog while the hook runs, so the screen reader
(`daemon/watcher/unasked.go`) takes a permission dialog of such a Session for
work going on: no blocked turn, card, row or push. The mode is the last one a
hook reported, or else the transcript's last `permission-mode` record. A dialog
still there after 3 seconds (the daemon restarted while it asked, or the Claude
has no Mewla hooks) gets the Yes or No key, after the same delete check, only
when it is tied to its pending call in the transcript, gives Claude's `rm`
check as its reason and no `ask` rule may cover it; any other is shown after
those 3 seconds, and one that cannot be answered after 20. The worktrees a Session made are kept in
`agent-events/owned-worktrees.json`. Antigravity
(`--dangerously-skip-permissions`) and OpenCode (`--auto`) asks are answered
here too.

**A mode that asks.** For a Worker that Brain delegated (it has a Work and a turn;
`cmd/mewla/permission_gate.go`) a prompt takes this path:

1. **Brain first.** The daemon opens a `permission` approval and raises
   `needs_input` on the Worker's turn through the ordinary progress path, so Brain
   is woken by a normal `session.needs_input` with `"event":"prompt_blocked"`,
   the same event a dialog read from the pane raises (`watcher.PromptEventDetails`).
   `details.prompt` is the approval in the one prompt shape (`approvalPrompt`:
   id derived from the approval id, Allow and Deny numbered 1 and 2), and the
   details also carry the action, the approval id, the Work and `answer_with`.
   The app does not list the approval yet. The hook offers no "always" option:
   its decision output has only allow and deny.
   A request can come when the Worker has no live turn: it reported done and
   stopped (or never reported) while a background sub-agent kept running. A
   settled turn is immutable, and the Worker is no Work's Attempt any more, so
   the gate finds the Work through its last prompt (`Store.WorkOfSession`) and
   opens a turn for the request (`Watcher.OpenPromptTurn`: a prepared signal
   admission, no input sent) that the `needs_input` fact promotes. A stop is
   not the end of a signal turn (only the Worker's own report is), so there is
   no second path for it. Answering the request settles that turn as done again, so Brain
   reviews the result the Worker had reported (the request's blocked review
   had taken its place); the Worker's older turn id is no longer current, and a
   report on it fails with "turn identity does not match the current delegated
   prompt". The pane gate does the same for a dialog no hook holds (a Worker a
   background result woke into an AskUserQuestion after its turn ended): once the
   same dialog has stood three seconds, `syncPromptGate` opens the turn through
   `OpenPromptTurn` on the Work found by `SessionWorkLedger`, and settles it when
   the dialog goes away. A prompt's id rests on its words, not on the clocks on
   it (the "will automatically deny this request in …" notice, bracketed times,
   spinners), so it survives the countdown. A send while the provider's Activity
   has settled but the Worker has not reported its signal turn continues that
   turn's Attempt (a Fresh admission would be refused as "Work already has an
   active Attempt"). A
   fact that does not block its turn is an error, and the approval then goes to
   the user.
2. **Brain answers** with `mewla worker answer -id W -prompt P -choice N -basis
   "<brief sentence>"`. `handleWorkerAnswer` finds the held approval by its prompt
   id (a sub-agent's dialog has no pane prompt) and decides it; the pane prompt's
   id for the same dialog resolves to the same decision. Allow requires the basis:
   the sentence of the brief that authorizes the action
   (`playbooks/permission-block.md` says what to allow, escalate or refuse).
   `-escalate -basis "<why>"` hands it to the user.
   Brain's answer (any option) also resolves the `needs_input` review it was
   handed with a `wait` on the Worker's Session Turn, so ending the Host turn
   leaves no unresolved review and Brain is not woken again; the user's
   later answer is not Brain's disposition and does not touch the review.
3. **The user, only if needed.** On `escalate`, or if Brain does not answer within
   three minutes, the approval becomes an ordinary approval card in the app.
4. **No Worker waits at a prompt.** If nobody answers before the hook's own
   timeout (590 s), the prompt is denied with a message saying so. A daemon that
   is stopping ends pending questions at once instead of holding the shutdown.
5. **Record.** Every answer (approved, refused, escalated, timed out) is written
   to the Work as `permission.*` with who answered and the basis, and the
   Worker's `needs_input` is cleared.

A session that is not a delegated Worker keeps its old behavior: a prompt becomes
an approval card at once.

### Prompts read from the pane

A prompt no hook reports (a plan approval, AskUserQuestion, a startup menu, a
Codex approval, a permission request the hook did not carry) is read from the
Worker's pane into one `classifier.Prompt` (`daemon/classifier/prompt.go`) and
filed as blocked progress, so Brain gets `session.needs_input` with
`"event":"prompt_blocked"`, `details.prompt` (id, kind, options or every question)
and `details.answer_with`. A choice prompt's questions are completed from the
Claude transcript (`Watcher.SetPromptEnricher`). Brain answers with `mewla worker
answer -id W -prompt P -choice N` or `-answers '[...]'`; the phone sends
`answer_prompt` with `prompt_answer {prompt_id, number | answers}` and gets
`prompt_answered` or `answer_prompt_gone|refused|failed`. Both go through
`server.AnswerPanePrompt`, which re-reads the pane, refuses a prompt whose id
changed without sending a key, resolves a hook-held permission request through
the hub, and drives a choice with the same code as `answer_choice`.
`worker send` refuses with `prompt_open` while a prompt is open.

**What a pane-read id for a command dialog proves.** A Claude permission or Codex
approval is answerable only when its id is exact (`classifier.PromptIdentity`: the
displayed text of the dialog, caret and countdown excluded). The watcher reads
the Session's screen and history from the session host, with whether it is on
its alternate screen and the Session's own `origin` label.
- Claude's dialog begins at a solid rule at column 0 that is followed by the tool's
  header line ("Bash command"); the header tells the rule from a line of dashes in
  the request. Measured on Claude 2.1.318 (alternate screen, no scrollback): the box
  is header, `╌` separator, request rows (multi-line ones behind a ` │ ` gutter),
  `╌` separator, warning rows. Claude paints trailing blanks of arbitrary width
  after its rows, request rows and an empty command line included, so for Claude
  they are not evidence and are left out of the id; a blank row stays a row. A
  request taller than the pane is not cut by Claude: the box grows and its head,
  rule included, scrolls off the screen. Such a dialog is blocked with no id: the
  event carries `details.prompt_unidentified` (the reason) and `details.next`
  instead of `answer_with`, `worker status` shows `prompt_id` (or `prompt_unidentified`), and
  `worker answer` refuses with the same reason. Its exact request is the
  `PermissionRequest` hook's: while the hook holds the decision the pane gate stays
  silent and Brain answers the hook's prompt id, or the approval id `worker
  approvals` lists (`worker answer -prompt <either>`, or `worker approve`). The
  hook is told the decision; no key is sent, so nothing on the screen has to be
  matched (proved 11-15 on Claude 2.1.325: a 60-line Bash command in a 200x50
  Session, answered by approval id, ran).
- Codex 0.166.0's TUI runs on the alternate screen (measured: `alternate_on=1`, no
  scrollback, the origin marker printed on the main screen is not in the capture).
  There the capture is the TUI's own screen with nothing to evict, and Codex cuts a
  long request to fit (`[… 63 lines] ^a view all`; a dialog showing that is refused,
  because the screen never holds the whole command). Observed at 40 and 14 rows on
  that version only.
- On the main screen (an inline Codex) the id needs the origin marker as the
  capture's first line: Mewla's launch of every Worker Session prints
  `mewla-origin <nonce>` (concealed) before anything else, and the session host evicts
  the oldest lines first. How full the scrollback is proves nothing.
  No marker (a Session started outside Mewla, `clear-history`, `ESC[3J`, a shell rc that
  clears the screen) means blocked with no id, and `worker answer` sends no key.
- Blanks: Codex pads its grid with blanks of arbitrary width, so blanks outside the
  request (heading, Environment/Reason rows, separators, menu) are provider UI and
  normalized; inside the request a blank row, or blanks painted after text that more
  request text follows, refuse the dialog. A renderer that never paints trailing
  blanks would show `'a '` and `'a'` alike; that collision is not detectable from
  cells.

Where the request is structured instead of drawn: a Codex that Mewla starts runs
attached to its app-server (`codex --remote unix://…/codex-ctl-*.sock`), whose
`item/commandExecution/requestApproval` and `item/fileChange/requestApproval`
requests carry the exact command (`agentevents/codex`); `worker approvals` lists them
and `worker approve` answers without keys. Delegated Codex runs with
`--dangerously-bypass-approvals-and-sandbox`, so it does not stop at those dialogs
at all; MCP elicitation is not carried and stays pane-only.

That socket, like every unix socket Mewla binds under its state directory (the
control socket, Pi's events, DSH Sessions, the agent displays' sockets), keeps
its path there only while the path fits a unix socket's address (under 108
bytes, 104 on a Mac). A longer state directory gets a short name derived from
the full path in a private per-user directory, `/tmp/mewla-<uid>` (0700, owned
by the user, refused otherwise) or `%LOCALAPPDATA%\Mewla\run` on Windows
(`platform.SocketPath`). A Codex socket that moves there takes its `.pid` and
`.log` files with it. Lifecycle locks always stay in the state directory's `run`
folder.

One dialog is reported once. A permission dialog on the screen while its hook
holds the decision is the hook's to report (`Watcher.SetApprovalHold`: the pane
gate files nothing); if the pane gate filed first, the hook skips its own event
(`permissionGate.paneFiled`) and the pane prompt id is answered through the same
hub decision.

The `PermissionDenied` hook and the `PreToolUse` retry grant that answered
Auto-mode refusals are gone, and so is the Brain host's `Bash(mewla worker approve
*)` allow rule: with nothing reviewing Brain's commands it needs no exception. A
hook file written by an older daemon is rewritten at the next daemon start; a
Claude still running with the old file keeps sending `PermissionDenied`, which the
daemon answers with an empty OK.

All delegated Codex launches, including explicit commands and resume, use the
same client adapter and run autonomously by default. Explicit interactive
approval/sandbox flags fail with an explanation instead of silently bypassing
policy or adding conflicting flags. Shell composition is not a supported Codex
launch command. Ordinary manual/hidden Sessions retain their own policies.

Delegated launches answer the provider's folder trust before it starts, and Mewla
writes nothing to the user's Codex config. Codex is told on its own command line:
`--config 'projects={"<cwd>"={trust_level="trusted"}}'` (an inline table; Codex
0.163 accepts but does not honour the dotted `projects."<cwd>".trust_level` form
for a path), for the cwd and its resolved symlink spelling only, never a parent.
When Codex runs as a TUI attached to an app-server of Mewla's (`--remote`), the
app-server is the process that loads the folder's own config and the TUI shows no
trust screen, so the same override is also forwarded to the app-server command
(`daemon/codextrust`; both the plain wrapper and the Model Profile wrapper do it).
Mewla also passes `--dangerously-bypass-hook-trust` and
`-c check_for_update_on_startup=false`; the latter prevents a startup update
picker from consuming the brief's Enter and exiting into npm. Claude Code has no
per-launch way to trust a folder (`--settings` with a `projects` map was tried on 2.1.310: the dialog still appears), so its effective `.claude.json` gets
`projects[<cwd>].hasTrustDialogAccepted = true` (the key Claude's own errors tell
a person to set), independently of `bypassPermissions`; that is the one write to
another tool's configuration that remains, and unrelated settings are retained.
The Claude Brain host is a hidden Session, which the watcher does not prepare, so
the Brain service makes the same write for the Brain workspace before it creates
the host (`trustHostWorkspace`; Claude only, and a failed write is logged while the
host still starts).
Claude's undocumented `CLAUDE_CODE_SANDBOXED` environment variable also skips the
dialog but is Anthropic's internal switch for its own hosted sandboxes and widens
more than trust, so it is deliberately not used. Mewla never answers a Codex trust
screen on a person's behalf either.
OpenCode's delegated launch uses `--auto`. Initial input still waits for the provider's
composer, and update menus are explicitly excluded from readiness.

Claude input readiness is the pair of an empty composer (`❯`) and the
permission-mode footer below it, with blocked overlays evaluated from the current
composer onward. The `Claude Code vX.Y.Z` banner is not required: `claude --resume`
replays the transcript, which scrolls the banner out of the pane while the TUI is
already usable, so requiring that banner made every resumed Worker fail as
input-not-ready and tore its pane down.

Claude 2.1.285 wraps bracketed terminal paste in `<pasted_content>`. For delegated
input, Mewla types the short instruction `Execute: ` outside that wrapper before
pasting the unchanged brief. This makes the assignment explicit in the same
user turn, without a second prompt or a permission-policy override. Manual
Session input retains native paste semantics.

`worker spawn -work ID` automatically retires an old ordinary delegated
preparation when an authoritative inventory proves its Session absent. Unknown
server reachability retains the fence. A retired preparation records unknown
delivery and rejects late signals; it does not claim successful execution or
definite non-submission. The normal inventory pass and explicit Session close
use the same retirement boundary. Accepted/ambiguous and Host/review admissions
keep their existing handling rules. A final presence check prevents spawn from

## Keeping agents up to date

`daemon/agentupkeep` does it (`agentupkeep.Keeper`; it runs
only in the daemon on the default state folder, never in one beside it or with
`MEWLA_BRAIN_HOST_EXECUTOR=none`). `agentcopy.Resolve` finds the copy a Session
starts and what installed it, through mise shims. Lookup follows the Session's
interactive login shell. Before every update command, including a fallback
or a Codex service update, `startUpdate` refreshes preferences, checks pins,
the installation and its version, and checks for work and cancellation.
Only a command that has passed these checks can outlive its caller.

What differs from one agent to the next is a `kind` (`kinds.go`): where it is
installed from (`install.go`, `install_own.go`), what holds an install back
beside Mewla's own Sessions (`outside.go`), and how it is tried
(`check_agents_unix.go`).

A pass stages the release in a temporary folder and tries it on a bench: a home
of its own, a stand-in model on this computer, no account, no tokens and no way
to the network. Mewla's launch line starts it, `watcher.InputReady` reads its
screen, the message goes the way Mewla sends it (typed, `codexctl`, pi's
extension, OpenCode's service), its command has to run, and Mewla's conversation
reader has to find the turn. Then the version that runs now does a turn, and the
new one goes on with that conversation. For OpenCode the old screen stays open
meanwhile and has to show a turn made on the new service; if it does not, that
version waits until no OpenCode is open. When the new one fails, the old one is
asked for the same turn first: if that fails too, the check is at fault and
nothing is condemned. One that fails is remembered as skipped in
`<state>/agent-updates.json` and reported as `agent_update`, which Brain's Watch
reads. Running out of time is never a failure (`errCheckLate`): a screen is
unreadable only when it shows the whole turn and still does not read as ready.
A crash is a failure: a program cut in half ends that way. Being killed is one
only when it happens three times in a row (macOS kills a program with a broken
signature each time).

Before replacing a working copy, the keeper puts a backup in a unique
`.mewla-kept-*` folder on the same disk. The updater holds `agent-install.lock`
across a daemon restart. The install journal records the paths before the
write. Only the writer can record the result and the revisions it left
(`Written`). The keeper checks those revisions before accepting a version
or putting the backup back. One race remains between the last check and
each rename if another program writes the same path.

After an interruption, `Keeper.Launching` waits for a surviving writer
before asking the executable at its path for its version. This follows both
links of a standalone Codex install. A stale journal alone cannot prevent
a Session or Brain from starting. This also applies before the first pass.

When the journal has no matching `Written`, including a 0.5.20 cask journal,
the keeper checks the recorded program in place. A successful check retires
the journal and Mewla's backup. If the check fails, the backup stays and
updates wait for another check. A manual replacement is checked afresh.
During unpacking npm and Homebrew can leave a partial directory while the
launcher is missing. Recovery requires the original package or cask release
under the manager’s temporary name with its recorded identity intact.
A matching metadata directory alone is insufficient. For manual recovery
the page uses the recorded release and prefix. For a Homebrew cask the copied command restores
the saved release and links its executable offline. Homebrew's receipt stays
unchanged, so a version mismatch leaves further upgrades to Homebrew.

During Mewla's own install, visible, hidden and relaunched Sessions wait
through the final check. Cancellation or a two-minute timeout stops that
launch. The restart CLI waits between control requests while an agent install
is active, including one that began during the executable probe.
npm under mise can exit 127 after installing a working version.
For Homebrew the keeper requires a successful command, matching receipt,
target and tested binary, and checks the final path. Only the launcher,
affected releases and their metadata are included in the cask backup.

Codex's background service updates itself hourly while its detached updater
lives. The first Session to run `codex` starts both, so they carry that
Session's marker and unit. `workerproc.SharedServices` keeps them out of what a
Session's end stops, and `watcher.KeepSharedServicesApart` moves them to a unit
of their own on Linux. OpenCode's `serve --service` is kept apart the same way.
OpenCode replaces that service when a newer one starts first, which cancels the
command of every running turn, so the keeper restarts it itself while nothing
runs.

Claude Code and Antigravity use the same preflight and recovery as Codex. Their native
updaters get a day to work, recorded across restarts in `behind_since`.
`native.go` runs the original command with `update` in a disposable installation.
A plain `claude update` can write the install method into the user's settings,
and on npm 12 can replace a working binary with a stub when postinstall is
blocked. Mewla leaves the JavaScript package managers' Claude installations
alone. The native Claude launcher must point into its own versions directory.
A native agy must be a regular program in the default location with evidence
of its updater. A user rollback, policy, incomplete shell probe or unreadable
settings prevent an install, including on a retry.

`agent_cask.go` verifies the Homebrew receipt, tap, target, pin, dependencies,
artifacts and checksum. This includes the Codex cask. After the last brew
query the keeper rechecks the agent's version, ownership, settings and
activity before calling upgrade. Only the launcher, affected releases and
their metadata are eligible for rollback. The agy wrapper disables the built-in updater. The cask's own
wrapper, metadata and binary are kept together for recovery. Both native and
cask installations are checked again from the final path before the backup
is dropped. A new version never gets a second, unconstrained update command.

For Claude the trial includes the stream-json model list. Brain checks the
version pair that actually resumed. If the old release is no longer available
and that pair was never checked, it waits. Antigravity uses the Session's ACP
initialize call with no account. Mewla checks the version, protocol and
session/load capability. This cannot prove signed-in continuation, so it never
moves an Antigravity Brain. The Session's own ACP connection supplies its models.
An explicit agy executable is passed through the session wrapper. The lookup
cache follows link changes and atomic file replacements even with matching
timestamps and sizes. An existing Claude Session can still run the old binary,
so its model picker uses that executable where the OS identifies it.
If the file is unlinked, the picker can use an answer for that same Session,
process ID and start token. Without one, the menu is unavailable.

For the other agents, Grok's and OpenCode's own installers hold
one file: the one that was tried goes in, and their update command, which would
download it again, is the second try. For other supported installs outside Homebrew the agent's own
update command (`kind.update`) goes first, for it knows ways of installing it that
Mewla does not (`install_other.go`: Vite+, yarn), and `source.Install` second. It is held
to the copy that Sessions run: `codex update` runs a plain `npm install -g`, which
without `npm_config_prefix` went to another Node's copy (12-24). Success is again
what runs afterwards. A command that does not know its install changes nothing, and
the agent is left alone. `codex update` restarts Codex's background service under
whatever turn, so an install with that service gets `source.Install` alone, and
Vite+ and yarn wait for the service. Never `grok update --version`: it writes
`auto_update = false` into the person's config.

Only `opencode upgrade` is told the version. When another one than the
tried is there afterwards, it is tried where it is (`finishUpdate`), with launches
still held, and the working copy comes back if it fails.

Whether something is at work is asked before the trial, before the install and,
where the agent has a background service of its version (`stale`), after it
(`finishUpdate`). If a turn began in between, the version of before is put back at once,
because the next screen of the new one would restart the service under that turn;
the update waits for its end. What is left is the third of a second that the
service's own restart takes. Not knowing (no process list, a service that does not
answer) counts as at work.

A saved trial binds the installation (`samePlace`), source, version and
digest of the tested program. The resume check includes the previous
version. A change of prefix or artifact voids that proof. The same rule
applies to a second attempt to move Brain. Claude needs a known source
version, and a live Session's model list follows its original executable.

`brain.go` moves Brain's Session. The version it was started with is noted in
`<state>/agent-updates.json`; one from before the note counts as behind when its
program has changed on disk since it started. A move may be declined, for Brain
may be at work by then: it counts as moved once its new Session is seen, and until
then the next look asks again. It is started again by
`brain.Service.RestartHost`, the native resume a lost Session takes too. A pi
from a package manager that is Brain's own ends before the install and starts
after it.

The real thing, in throwaway homes (the `ghosttyvt` flags of
`scripts/test-ghosttyvt.sh`). The first takes `MEWLA_TEST_CODEX`, `_GROK`, `_PI`,
`_OPENCODE` and `_CLAUDE`, each with an older one in `…_OLD` to go on from; the
second kills a daemon and its updater in the middle of the install; the third
has a screen open and a turn at work:

```sh
MEWLA_TEST_CODEX=/path/to/codex go test -tags ghosttyvt ./agentupkeep -run TestRealAgentsPassTheCheck
MEWLA_TEST_AGENT_UPDATE=npm go test -tags ghosttyvt ./agentupkeep -run TestRealCodexIsUpdated
MEWLA_TEST_OPENCODE=/newer/opencode MEWLA_TEST_OPENCODE_OLD=/older/opencode go test -tags ghosttyvt ./agentupkeep -run TestRealOpenCode
MEWLA_TEST_PI_FROM=1.8.0 go test -tags ghosttyvt ./agentupkeep -run TestRealPiIsUpdated
```

## Credentials and gateway routing

### Machine-level gateway

Mewla runs one local gateway (`127.0.0.1:3425`, or the next free port) for every
client. It is a passthrough: each request goes to the currently selected
Provider connection for that client, with the placeholder credential replaced by
the connection's stored key. The body is forwarded unchanged, except that a
Claude `[1m]` model suffix is removed because no Provider serves it. Claude
requests go to the selected Claude connection whatever model they name; Codex
requests are resolved by model, preferring the selected Codex connection.

On every start, the daemon projects the gateway into each client's own
configuration, so a process started outside Mewla (a plain shell, an IDE) is
routed without a wrapper:

- Codex: a marked block in `CODEX_HOME/config.toml`, with an exact backup of
  the previous file. Its `http_headers` carry the actor marker (Codex's
  image_gen) and the gateway token.
- Claude Code: `env.ANTHROPIC_BASE_URL` (the gateway root, no `/v1`) and, unless
  the connection uses native login, a non-secret `env.ANTHROPIC_AUTH_TOKEN`
  placeholder in `~/.claude/settings.json` (`CLAUDE_CONFIG_DIR`-aware). Every
  other key is preserved and symlinks are followed. The original bytes are
  backed up under the daemon state directory, and the user's previous values
  for these two keys are restored if no Claude connection is selected. A value
  the user edits afterwards is never overwritten on restore.
- Both: `env.ANTHROPIC_CUSTOM_HEADERS` gets the line
  `X-Mewla-Gateway-Token: <token>` beside any headers the user had there, and
  the settings file becomes 0600. Release removes Mewla's line (even from a
  value the user edited since) and restores the user's own value.

**Gateway token.** Loopback is not authentication: Lima usernet, `ssh -L`,
Docker/Colima forwards and reverse proxies all arrive from `127.0.0.1`, and the
gateway attaches the stored Provider credentials. So every request must carry
`X-Mewla-Gateway-Token` (constant-time compare; otherwise 403
`gateway_token_invalid`, not 401, because Claude Code retries a 401 quietly for
minutes; a gateway with no token loaded answers 503). The header is a separate
one because native passthrough forwards the client's own
`Authorization`; the gateway and the Session router strip it from everything
they forward (HTTP and WebSocket); Claude Code itself sends
`ANTHROPIC_CUSTOM_HEADERS` to whatever base URL it is pointed at, a project's
settings included. The token is only as private as the home folder: a VM that
mounts it (Lima does, read-only, by default) can read it. The token lives in
`<state>/codex-gateway/gateway-token` (JSON `token`, `created_at`, 0600). The
daemon makes it on start when missing, replaces it (with a warning) when it is
not a token or is readable by others, and refuses to start the gateway when
the file exists but cannot be read. A changed file (`mewla providers
gateway-token -rotate`) is taken up within the 3 s config watch and written
into both configs. The Codex judgment run passes the provider table's
`http_headers` through `env_http_headers`, so no header value is on its
command line.

A Codex process reads `config.toml` when it starts (Claude Code 2.1 re-reads
its settings before each request; with Codex 0.179's app-server daemon, a
later turn may go through a fresh app-server that has the token, which depends
on the version), so a Codex running when the token was made cannot send it. Without the token a request is still admitted
when the process holding the
client socket (Linux `/proc/net/tcp` + `/proc/*/fd`; macOS `lsof` +
`kern.proc.pid`; Windows `GetExtendedTcpTable`) is run by the same user,
started before the token's `created_at` (+10 s), and is named `codex`,
`codex-*` or `claude` (not `node`/`bun` as such: a long-running Node process
is as likely a dev proxy relaying to localhost). A VM or container forward fails this:
its host end is the forwarder (limactl, ssh, qemu, gvproxy, docker-proxy).
The grace ends by itself as those processes exit; each admission is logged
once per connection.

Selecting a Provider connection is the only control: there is no enable step
and no separate client command. While the daemon is stopped, the projected
endpoint refuses connections; restore the backup or edit the two `env` keys to
use a client without Mewla.

For **Official login / Direct**, authenticate each CLI on the daemon host using
its own login flow. For a custom Codex or Claude endpoint, **Settings > Agents >
Model Providers** stores the supplied API key on the current daemon through
Mewla's credential store. The mobile form does not display stored secrets; leaving
an existing key empty preserves it. Switching the current server rebinds the
configuration. Selecting a Provider connection does not change the Brain
executor. Provider settings own the connection, endpoint, credentials, model
catalog, and exposed model scope; they do not own an Agent default model. A
Claude Code launch with no Agent-level model request omits `--model`, so Claude
Code inherits the local model saved through `/model` in its settings. An
Agent-level model selection is passed only for that Session. Codex follows the
same contract: an empty launch override leaves model selection to the local
Codex configuration and the first request model is routed unchanged.

Provider model availability prefers the live Provider catalog and its last-known-good
cache. When discovery is unavailable, Mewla projects local Codex/Claude contract
IDs, installed caches, models.dev metadata and exact configured/session IDs as
display-only candidates with a freshness warning; those fallback rows do not
reject a custom Agent request. When a connection has a discovered (reliable) list and a
request names a model that list lacks, the Router first does one live rediscovery of that
connection (shared by concurrent requests, skipped if the list was fetched in the last
30 seconds) and refuses only a model the upstream really does not list; the 404 names the
model and the connection, and says the list could not be refreshed when the upstream was
unreachable. There is no periodic refresh: the list changes only on an explicit sync or
this on-miss lookup. Mewla may enrich discovered rows from the
secret-free public `models.dev` metadata cache (display name, limits, capabilities,
prices, and release date); that metadata never adds a routable model or re-enables
one disabled in Settings. The `daemon/modelfacts` package owns the one download and
its cache file (`models-dev.json` in the state directory); Stats reference prices and
this metadata both parse that same copy, so the catalog is fetched once. It refreshes
in the background and can be manually refreshed through the daemon control path.
For a custom Claude gateway, enter its endpoint root (including any proxy path,
optionally ending in `/v1`). A model ID is an Agent/Session choice, not a
connection requirement. When a gateway has no `/models` endpoint, Mewla keeps
last-known-good and local candidates for the Provider catalog; a Session may
still start and its request model is passed through. Failed model discovery
does not verify or invalidate the key. Mewla routes managed Claude requests through its
session-bound loopback and injects the saved upstream key there. The launch uses
session-specific Claude settings to keep a pre-existing native settings file's
endpoint or authentication environment from redirecting that managed session;
native-login sessions retain their own authentication behavior. The same
session settings set `permissions.defaultMode` to `bypassPermissions`, so a routed
Claude launch starts in bypass mode; an explicit
`--permission-mode` or `--dangerously-skip-permissions` on the launch command
still takes precedence. The session settings outrank the machine-level
gateway projection in `~/.claude/settings.json`, so a managed session keeps its
own route.
Brain and other control-plane callers use the executor catalog name `claude`
through the provider-neutral `mewla worker spawn -executor claude` and
`mewla worker send` protocol; Claude-specific startup and input readiness remain

Any `[[executors]]` entry with `name` + `command` overrides or extends the map. Unknown tools are treated as custom agents in a Session.

## Delegated resource lifecycle

Visible Brain-delegated sessions and Calendar-launched Work run as plain processes in the session host. Mewla does not create cgroups/scopes, apply memory or process limits, run a supervisor, enforce pool budgets, or refuse launches because of resource pressure.

Each delegated Session retains a daemon-namespaced ownership token and a short private temporary directory under `~/.mewla/t/<digest>`. `TMPDIR`, `TMP`, `TEMP`, and `MEWLA_BUILD_TMPDIR` point there. The inherited `MEWLA_WORKER_RESOURCE_UNIT` identifies descendants even after detachment. Observed PID/start-time identities are persisted in ownership leases; cleanup follows these identities and child relationships, checks the boot identity and PID generation, sends TERM, then KILL only to remaining exact owned processes. User sessions and the Brain host are outside delegated cleanup. Closing a Worker or accepting completed Work still performs this cleanup. Observation alone never kills an orphan.

Live Sessions from the previous release are re-observed after daemon restart. Legacy scope-shaped tokens and lease metadata remain readable; the old processes/scopes keep running and end naturally. No startup migration stops them or creates new scopes. Only explicit ownership cleanup terminates their owned descendants.

Delegated working directories on volatile/memory-backed storage are still rejected to preserve durable work. Edit the supplied repository directly; use `MEWLA_WORKTREE_ROOT` only for justified isolation. Ownership markers protect temporary-directory deletion, including against replaced symlink roots.

See [resource telemetry](../resource-telemetry.md) for the machine snapshot, pressure thresholds and Brain events. `mewla resources --json` reads the cached snapshot. Brain can ask a Worker to release tools, close it with `mewla worker close`, or stop one selected owned tool tree with `mewla worker release -id SESSION -pid PID -start START` using the exact identity in `consumers[].processes`. Release refuses the live provider and its ancestors and does not close the Session.

The Ghostty native build uses a disposable worktree because it must apply verified patches to an exact pinned source revision without mutating the shared checkout. Inside a delegated session that worktree lives under `MEWLA_WORKTREE_ROOT` (default `~/.mewla/worktrees`), not the owned temporary directory. Build temp may use the short owned `TMPDIR`/`MEWLA_BUILD_TMPDIR`. A direct developer build uses `~/.cache/mewla/build-tmp` on Linux or `~/Library/Caches/mewla/build-tmp` on macOS; set `MEWLA_BUILD_TMPDIR` to another durable absolute path when needed. This build-specific isolation does not imply one worktree per agent task.

## When a Brain handling ends

A review event handed to the Brain host is one handling, bound to the host's exact provider Turn. Brain records its disposition while the Turn runs: a follow-up (`mewla worker send -work-id`), accepting or cancelling the Work, or answering a Worker prompt. The handling ends only when the ledger shows that exact Turn terminal (done, failed, unknown or ownership lost) with no disposition and no follow-up in flight. The projected pane state of the host is never the end: it reads `unknown` while the Turn is still running, and trusting it ended every handling a few seconds after delivery. A follow-up that is prepared but not yet accepted by the provider counts as a disposition in flight; its acceptance resolves the review, and an aborted one ends the handling on the next lane pass.

`mewla brain work update` on a Work is also the disposition while a handling of that Work is live, with no handling id passed: `-status waiting` or `needs_input` waits on the Work's Brain thread, `-status done`/`cancelled` accepts or cancels, and anything else (`-status running`, `-question`, prose fields) continues. Without a live handling it is an ordinary update, and `-status running` is refused. `mewla brain work resolve` stays for an exact-capability disposition.

## Structured chat update contract

Work/session Chat and Brain Chat use the same provider-neutral structured conversation subscription. The daemon publishes each logical event with a stable `id`; a provider-backed progressive update reuses that ID with new content and `partial: true`, and the canonical final update reuses it with `partial: false`. `transient: true` identifies a structured provider projection that may legitimately be absent from a later snapshot, so reconnect cleanup cannot duplicate an ephemeral reasoning/tool/status row. These optional fields preserve compatibility with older clients. `partial` describes lifecycle, not token granularity: it never authorizes the app to split or time-animate a completed body.

A Brain-scoped subscription wakes every 220 ms and projects only what moved. Each tick reads a key for the provider conversation (the reader's parse stamp, the facts the load adds around the events, the rewind overlay and whether the Session is attached) and a key for the Brain side (the Store's change counter, the Calendar's generation and the computers' handoff token). Equal keys project nothing; a moved Brain side projects the Brain overlay again over the provider conversation of the last projection; a moved provider conversation sanitizes and fingerprints again. The keys are read before the projection and remembered after every projection that ran, whether or not it changed the answer, so a write that does not show in the conversation costs one projection and not one per tick. The event fingerprint covers every field the client receives; a field it left out would be a change that never arrives.

Update granularity is intentionally limited to what each current Mewla adapter receives:

- **Genuine text delta — Grok:** `updates.jsonl` exposes native message/reasoning deltas and cumulative tool-output snapshots. Mewla follows the native `promptId + streamStartMs + kind` identity and incrementally tails that file; `chat_history.jsonl` supplies canonical final records.
- **Block-level — Codex:** rollout JSONL exposes semantic `agent_reasoning` records plus tool/status lifecycle events. The current rollout adapter receives the final assistant answer as one completed `agent_message`, not assistant text deltas.
- **Block-level — Claude Code:** Claude project JSONL contains completed semantic message/thinking/tool/turn records. Mewla publishes newly persisted blocks promptly but does not pretend that a complete block is token streaming.
- **Block-level — Pi:** Mewla owns an absolute `--session` JSONL path per live Session and projects the active parent chain after Pi's late first-assistant flush.
- **Block-level — OpenCode:** OpenCode 2 only. A delegated launch passes its own `--session ses_*`; Mewla reads that session through the background service's API (`opencode api session.message.list`), refreshing only the newest pages when the service's database file changes, and projects text, reasoning and tool content. Sessions started outside Mewla bind by exact CWD plus start window.

The CLIs themselves have richer direct protocols that the current terminal/transcript integration does not own: Codex app-server emits item-keyed assistant/reasoning/output deltas, Claude supports `stream-json` with partial message events. Genuine delta support for those providers requires a daemon-owned structured executor runtime that owns process or app-server I/O, translates native lifecycle notifications into this reducer, persists reconnectable snapshots, and coordinates send/interrupt/terminal attachment. Adding flags to the existing interactive command is not sufficient, and parsing raw NDJSON from terminal chrome would violate the protocol boundary.

On Linux, managed Claude sessions read project JSONL from the owning process's `CLAUDE_CONFIG_DIR` (or its `HOME/.claude`) when available. Other hosts retain the established default-home lookup; custom per-process config roots have not been verified there. A live Claude process that registered itself in that root's `sessions/<pid>.json` (matching `procStart` and cwd) binds exactly the transcript of that record's `sessionId`, before any resume or start-time heuristic (including an explicit `--resume`, because the process can move to a new session in place with `/branch`; the Brain Host binding follows the same record): Workers launched seconds apart in one directory otherwise look like near-tie candidates and would read as lost provider evidence. Until that transcript exists the Session has no transcript, never a sibling's; a stale, missing or malformed record falls back to the lookup below. On all hosts, an explicit `--resume <id>` binds only that ID, even when its transcript is older than the ordinary discovery window; if the file is missing, Mewla does not select a different same-directory chat. Claude keeps a conversation under the project folder of the cwd it was started in, and keeps appending there when it is resumed from another folder (`claude --resume <id>` in a worktree), so a registry record's or `--resume`'s id that the cwd's project folder does not hold is looked for by that id in every project folder of the same config root (a hit is remembered; a miss is looked for again after 15 s). Likewise an unbound `codex resume <id>` (not wrapped in an app-server) reads that thread's rollout from Codex's state database by id, whatever folder the thread was started in; a rollout the process holds open still wins. Selecting a Claude Provider connection updates future launches and retargets every routed, running Claude session in the same transaction: the process keeps its loopback route URL and client model, and its next request reaches the newly selected connection. After a cross-provider switch the route stays transparent except for one thing: thinking blocks are signed by the backend that produced them, and other backends reject them. The router learns which signatures the current connection issued (from its streamed or JSON replies) and drops only thinking it did not issue. Every other byte reaches the new connection unchanged, so upstreams that verify Claude Code requests still accept them. The learned set is held in memory; after a daemon restart a switched Session drops its older thinking once and relearns. Codex Responses routes instead strip provider-side state (`previous_response_id`, reasoning items, `item_reference`). The per-session Provider/model picker stays unavailable because no native process-control owner can acknowledge a model change.
