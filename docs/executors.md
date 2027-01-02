# Agents and models

Choose which agent CLIs Mewla runs and their models, send their model requests
where you want, and know what they may do without asking.

## Built-in agents

Mewla runs the agent CLIs installed on your computer; one is enough. Each named
launch command is an **executor**. With no configuration Mewla knows these:

| Executor | Agent | Command |
| --- | --- | --- |
| `claude` | Claude Code | `claude` |
| `codex` | Codex | `codex` |
| `grok` | Grok | `grok --no-alt-screen --permission-mode bypassPermissions` |
| `pi` | Pi | `pi` |
| `opencode` | OpenCode (version 2 only) | `opencode` |
| `agy` | [Antigravity](#antigravity) | `agy` |
| `dsh` | DSH (opens its web harness, not a terminal agent) | `dsh` |

Every one runs without approval prompts; see
[Permission bypass risks](#permission-bypass-risks). `mewla deps` checks for
an agent CLI and offers its official install command; `mewla deps -agent <id>`
installs that agent and moves Brain onto it.

An agent that needs a sign-in shows its own screen; for Brain, **Brain can't
start** quotes it and **Open terminal** lets you answer there.

### Kept up to date

On macOS and Linux, Mewla keeps Codex, Grok, OpenCode and pi up to date by
itself, and with them the background services Codex and OpenCode run, so a new
model does not wait for you to update. It looks once a day, and when a Session
asks for a model the installed Codex does not list. A new version is first tried
in a folder of its own, the way Mewla uses it: one turn from the start, and one
in a conversation of the version you have. Only one that works stays. Grok and
OpenCode from their own installers get the very file that was tried, so a release
is downloaded once. Otherwise the agent's own command updates it (`codex update`,
`grok update`, `opencode upgrade`, `pi update`), which knows how yours was
installed, Vite+ and yarn included; if that does not do it, or would restart
Codex's background service, Mewla uses the installer or package manager yours
came from. When a newer release came out in between, that one is tried too before
it stays. Mewla never uses `sudo` and never adds a second copy. The version that
worked is kept until then, and comes back if the new one does not work.

Claude Code and Antigravity normally update themselves. If the same native
installation stays behind for a day, Mewla runs `claude update` or `agy update`
on a temporary copy. Only the tested program goes into the original location.
Claude Code keeps its stable or latest channel. Mewla checks Claude's model
menu and continues a test conversation. For Antigravity, it checks that the
session server starts, reports the same version and speaks the protocol Mewla
uses. Continuing a conversation needs a sign-in, so a Brain using Antigravity
stays in its current Session.

For Homebrew, Mewla can upgrade the official `codex`, `claude-code` (stable),
`claude-code@latest` and `antigravity-cli` casks individually. Other packages,
including Claude Code from npm, pnpm or bun, stay with their own updater. Mewla
does not enable install scripts or change your package manager settings.

Mewla checks which command a Session starts in your login shell. If it
cannot confirm that installation or read your update preferences, it waits.

It waits while a Session of that agent works, and also while one you started
yourself does, as far as that can be seen:

| Agent | Waits for |
| --- | --- |
| Claude Code | A Session's turn, a print run or an update already in progress |
| Antigravity | A Session's turn, a print run, an update or a shared server. Open Sessions keep their own model list |
| Codex | A Session's turn, `codex exec`. Its background service is updated by itself, while it has no turn. A Codex at work in a terminal of your own is not seen |
| Grok | A Session's turn, `grok -p`. An open Grok keeps the version it started with |
| OpenCode | Any turn on this computer: its background service says so. Then the service moves to the new version, and open screens go on. When a turn begins during the install, the version of before stays until its end |
| pi | From npm, pnpm or bun: until no pi is open, because an open one stops working when its files are replaced. From its own installer: nothing |

Sessions already open keep the version they started with, and one you start
during an install waits for the final check. After two minutes the launch
stops with an error. You can try again after the check finishes.
Only Brain's own Session, which stays open for
weeks, is started again on the new version, also when Claude Code has updated
itself: in the same conversation, after an hour without a turn, or after a day
between two turns, and only when that version goes on with a conversation of the
one before. If Mewla cannot identify the version Claude Code started on,
Brain stays in its current Session.

A computer's page shows the version of each agent on it. One that could not be
updated says why, with what to do, at the top of that page.
After an interrupted update, a working agent can start a Session even if Mewla is still checking it.
If the check fails, automatic updates wait. Use **Try again** on the
computer page, or update the agent with its own installer and try again.
If the agent no longer starts and Mewla cannot safely restore it, look
for the last working version on the computer page. Use **Copy command**
when available and run it on that computer, then tap **Try again**.
`mewla restart` waits for an agent install to finish.


Mewla leaves alone an agent that belongs to another app or tool, one whose own
update command does not know how it was installed, one from a
Homebrew formula, one you put on a release by name or back on an older one, and
one whose own updates you or your organization turned off:
`check_for_update_on_startup = false` in Codex's config, `auto_update = false`
in Grok's, `"update": "disable"` in OpenCode's, a `selfUpdateCommand` in pi's, or
the variable each reads for that, also from your shell's profile.
These include `DISABLE_AUTOUPDATER` and `DISABLE_UPDATES` for Claude Code and
`AGY_CLI_DISABLE_AUTO_UPDATE` for Antigravity. With
`"update": "notify"` written in OpenCode's settings, a computer's page only shows that a new
version is out.
OpenCode 1 is not moved to 2. Windows shows versions only for now.
`MEWLA_NO_AUTOUPDATE=1` turns this off along with
[Mewla's own updates](install-daemon.md#automatic-updates).

## Choose Brain's agent and model

Open Brain's menu (**⋯** in Brain's header):

- **Switch executor** lists the installed agents with their provider and
  account. Pick one and Brain moves to it, with its conversation. From the
  computer: `mewla brain use <executor>`.
- **Model** opens **Model & Effort** for Brain's current agent.

A Session's own **⋯ › Model & Effort**, or the model beside **Send** in its
composer, changes that Session only. Work progress and acceptance checks,
Watch, Feed, comics and Friends follow Brain's choice of agent unless you
give a step its own row in `routing.md`. Brain picks each Worker's agent
and model itself. See [Worker routing](brain-and-work.md#worker-routing).

### Codex's Persistent mode

Some Codex models offer `persistent` as their last reasoning level (`mewla
brain executors` lists which). In it one turn goes on by itself for up to a
day: Codex works, sleeps for minutes or hours, looks again, and stops when the
goal is met. Use it for a long goal that can be checked, such as watching a
release to its end, making a test suite green or long research. Every wake-up
is a paid model turn.

- **Start it.** Tell Brain ("run this as persistent"), or pick **Persistent**
  under **Model & Effort** in a Codex Session. Give a goal with an end
  condition and limits: what not to touch, how much to spend, when to ask.
- **While it sleeps** the Session says **∞ Sleeping until 3:40 PM**, and
  so does its row on the Work. A sleeping Worker is at work: Mewla does not
  report it as stalled, close it as idle or give its Work to another. A
  restart of Mewla does not wake or cut it.
- **Send a message** and it wakes at once, in the same turn. **Stop** ends the
  turn and what it runs.
- **It ends with the work.** Once a Worker reports its work done, Mewla puts
  the Session back on the level set in Codex's own configuration, or without
  one on the model's default, so a later message starts an ordinary turn. If
  that fails, the Session says so and why. In a Session you opened yourself the
  level stays until you change it. Another model or level picked while it runs applies after the
  turn, which can be hours: Stop it first to switch now.

### A Session's models

A Session lists the models its agent offers with your sign-in, read from the
agent itself, with each model's effort levels. On a
[Model Provider](#model-providers), it lists that connection's models.

| Agent | When a switch applies |
| --- | --- |
| Claude Code | After the current turn, through Claude's own picker for this session only; your default for new sessions stays |
| Codex | When the current turn ends; before the first message, on the first turn. A message sent during a turn runs on the model it started with |
| Grok | After the current turn (Mewla types `/model <id>`) |
| OpenCode | The next turn. Before its first message, OpenCode's own screen holds the model |
| Pi | At once; the conversation goes on, your default stays |
| Antigravity, DSH | At once |

A pick made mid-turn shows "after this turn"; if the agent refuses it, the
sheet and the Session say why. Mewla
types `/model` only into Claude's empty prompt, never over your draft.
Claude's list can be longer than its terminal shows (Google Vertex, a pinned or
custom model); Mewla looks through all of it. The list is the one the Session's
own Claude has, with what your shell profile exports.

A Session offers no model choice while its agent cannot give one: not signed
in, Codex still at a startup question or started by hand outside Mewla, or Pi
not yet linked.

## executors.toml

`~/.mewla/executors.toml` is optional. `mewla setup` writes it with prompts:

```sh
mewla setup
mewla setup --non-interactive --host codex
```

`--host` is the executor that runs Brain. Setup never installs packages, runs
`sudo` or signs in to providers.

To edit it by hand, add one `[[executors]]` entry per command. A built-in name
overrides that executor; any other name adds a custom terminal agent:

```toml
[[executors]]
name = "claude"
command = "claude --model claude-opus-5-6"

[[executors]]
name = "aider"
command = "aider"
```

Restart `mewla` after a change. Each write by Mewla keeps the previous file as
`executors.toml.bak.<UTC time>` (only the newest). The file lists launch
commands only; Brain chooses which one each Worker uses.

## More than one account

A second Claude Code or Codex sign-in, such as a work account, is its own
executor:

```sh
mewla brain executors add claude-work -like claude
mewla brain executors login claude-work
```

`add` writes an entry with its own `config_dir` (`CLAUDE_CONFIG_DIR` for Claude
Code, `CODEX_HOME` for Codex), by default `~/.mewla/accounts/<name>`, or pass
`-config-dir DIR`. Restart `mewla` afterwards. The default sign-in is untouched.

```toml
[[executors]]
name = "claude-work"
command = "claude"
config_dir = "/path/to/claude_work"
```

**Switch executor** shows the executor's name when two of one agent are
installed. A separate sign-in keeps its own conversations and settings, so the
Model Provider you picked and the Skills under **Extensions** apply to the
default sign-in only.

## Permission bypass risks

> [!WARNING]
> **Every agent Mewla launches runs with full authority.** There is no safe
> mode and no setting that turns this off. Agents run tools and shell commands
> without asking, and nothing reviews an action before it runs. On a machine
> with secrets or production access, that is dangerous.

This covers Brain, Brain's Workers, Calendar's **Mewla actions**, and the app's
agent presets. Mewla adds these flags whatever your configuration says:

| Agent | Added to every launch |
| --- | --- |
| Codex | `--dangerously-bypass-approvals-and-sandbox` |
| Claude Code | `--permission-mode bypassPermissions`. An explicit `bypassPermissions` or `--dangerously-skip-permissions` in your command is kept. `--permission-mode auto` is started as `bypassPermissions` (your file is not rewritten). `default`, `acceptEdits`, `dontAsk` and `plan` are refused for delegated work |
| Grok | `--permission-mode bypassPermissions --sandbox off` |
| Antigravity | `--dangerously-skip-permissions`, through `agy acp`. A command with flags `agy acp` cannot take starts agy's own interface, with an inline `--settings` that trusts the Worker's folder. A `--mode`, `--sandbox`, `-p` or `--continue` is refused for delegated work |
| OpenCode | `--auto` |
| Pi | Nothing: Pi has no approval gate. Calendar may add `--no-extensions` |

Claude Code shows a one-time warning the first time it runs in bypass mode.
Mewla accepts it for the Claude it launches through a `--settings` file it
passes, without editing your `~/.claude`. A command that names its own
`--settings` file is left alone: put `"skipDangerousModePermissionPrompt":
true` in that file yourself. Claude refuses bypass mode for root outside a
container; do not run the daemon as root.

Even in bypass mode, Claude Code still shows a few permission prompts, mostly
about an `rm` whose target it cannot read. Mewla answers them itself, at once,
with yes, for every Session in that mode: Workers, Brain's own, and one you
started. Nobody is asked and nothing is shown. A Worker's Work keeps one line
with the command (`permission.auto_allowed`); a Session with no Work gets the
line in the daemon log.

The one no is a delete of a whole place nobody means to delete: `/`, a home
folder or any folder directly in it, `~/.mewla` or its state, the root or `.git`
of a git checkout that is not the Session's own worktree, a folder that holds git
repositories one or two levels down, or another Worker's scratch. Such a prompt
is refused with the reason, so the agent goes on another way
(`permission.refused`). Mewla reads Bash and Monitor commands through `~`,
variables set in them, `cd`, `..`, globs and symlinks. What it cannot read (an
unknown variable, a command substitution, a script) is allowed: the same agent
could run that delete from a script without any prompt.

Not covered: `git clean`, `mv`, `rsync --delete` and commands it cannot read.
The check runs only on prompts Claude shows, and Claude shows none for a plain
`rm -rf ~/projects`, so bypass mode is not a sandbox. On Windows the delete
check does not run.

An `ask` rule in Claude's settings, yours or your organisation's, still asks:
Mewla answers only the prompts of Claude's own checks, and leaves any a rule in
the managed, `--settings`, project or user settings may have raised (a macOS
profile or a settings file it cannot parse counts as a rule). A `PreToolUse`
hook of yours that says "ask" still asks too, except for a command that also
trips Claude's `rm` check, which Mewla answers. `deny` rules still hold. A
question, a plan and a sign-in still reach you, and so does every prompt of a
Session in a mode that asks (Shift+Tab out of bypass, for instance).

The other agents, launched without prompts: **Codex**
(`--dangerously-bypass-approvals-and-sandbox`) never asks; by its source it
refuses a forced `rm` itself instead. **Antigravity**
(`--dangerously-skip-permissions`) and **OpenCode** (`--auto`) are answered where
they still ask, with the same refused places except another Worker's scratch.
Antigravity's request is checked as it titles it, and OpenCode's own screen may
approve before Mewla's check. **Grok** in always-approve asks only for your own
rules, on its screen, and **Pi** has no permission prompts.

What still holds: Mewla's own boundaries (pairing, device signatures, file and
upload limits); Brain never treats a message relayed from another computer as
your consent; `ask` and `deny` rules in your Claude settings; and the refused deletes
above. A prompt of a Worker in a mode that asks goes to Brain first, then to
your phone, and is refused with a reason if nobody answers. Nothing else checks
an action before it runs.

So:

1. On a machine with secrets or production access, do not run Mewla, or do not
   give that machine's work to Brain.
2. Use Brain and Mewla actions only where you accept an agent changing things
   without asking.
3. Model providers see what agents send them.

## Model Providers

**Settings › Model Providers** (tap the cat, then **Settings**) decides where
Codex and Claude Code send model requests. Under **Agents**, tap an agent to
choose its connection. Under **Providers**, tap a connection for its endpoint,
key, a connection test, its models, Fallback, usage and Delete.

| Connection | Requests go to |
| --- | --- |
| Official login | The provider, with the CLI's own sign-in |
| OpenAI, Anthropic, DeepSeek, OpenRouter | That provider, with your API key |
| Kimi, GLM (Z.ai), MiniMax, and their China regions | The vendor's Anthropic endpoint, with your API key |
| Ollama, LM Studio, Local server | A model server on the computer, no key |
| Custom Gateway | Your endpoint, with your key |

**Add Provider** lists model servers already running on the computer (Ollama on
port 11434, LM Studio on 1234, others on 8000, 8080 or 1337) for one-tap adding.
For a vendor, paste only the key. For a custom Claude gateway, enter the
endpoint root, including any proxy path, optionally ending in `/v1`. Keys are
never shown again; leaving the field empty keeps the saved key.

Any agent runs on any Provider: a Custom Gateway or local server may speak
OpenAI Chat Completions, Anthropic Messages or OpenAI Responses, and Mewla
translates. A Claude Session keeps the model you chose, including on a fallback
connection. If the Provider cannot serve it, you see an error. For Claude Code’s
own title and subagent requests, Mewla can use the newest listed version of
the same family, or another available model if the family is missing. The
reply carries the model the Provider reports.

**Your CLIs outside Mewla.** The daemon runs a local gateway (`127.0.0.1:3425`
or the next free port) and points Codex (a marked block in its `config.toml`,
backed up first) and Claude Code (`ANTHROPIC_BASE_URL` in
`~/.claude/settings.json`) at it. So a CLI you start in a terminal or an IDE
uses the selected connection too, and fails while the daemon is stopped.
Choosing **Official login**, or `mewla boot uninstall`, gives back what you had.
Mewla changes a value only while it is still the one Mewla wrote, so another
tool's change is left alone. See [Troubleshooting](troubleshooting.md).
The gateway answers only requests that carry this computer's gateway token
(`X-Mewla-Gateway-Token`); Mewla writes it into both configs, so they need
nothing from you. To point another program at the gateway yourself,
`mewla providers gateway-token` prints the header to send;
`mewla providers gateway-token -rotate` makes a new token, which the daemon
writes into both configs within seconds.

**Failures.** A busy Provider (5xx, 529, dropped connection) is asked twice
more and a rate limit three more times, within a few seconds; nothing is sent
again once a reply has started. Other errors go straight to the agent with
where to fix them.

**Fallback.** A connection can name another connection of the same agent to
take its requests while it fails (unreachable, busy, rate-limited, out of
credit, key refused). Set it on the connection's page, or:

```sh
mewla providers fallback set <fallback-id> --connection <id>
mewla providers fallback clear --connection <id>
mewla providers fallback
```

Two connections that both speak the agent's own API (two Anthropic endpoints
for Claude Code, two Responses endpoints for Codex) cannot be paired.

**Usage.** A Provider's page shows its last 30 days (cost, tokens, requests,
failures), recent requests and errors. Each recent request shows the model,
price and time, with input and output counts together. “cached” counts tokens
read from the prompt cache, and “to cache” counts those written to it.
“No price” means pricing is unavailable. “Free” means a known cost of zero.

`mewla providers usage --connection <id>` prints the same as JSON.

**Models.** A Provider's page turns each model on or off for every agent using
it; a Session asking for a model that is off fails. Choosing a connection sets
no default model: each CLI keeps its own. Mewla checks ready connections at
startup and every six hours. A missing model triggers a fresh check, shared
across requests to the same connection for 30 seconds. A failed check keeps
the last good list and never authorizes a substitution.

**Prompt cache.** A Claude Session Mewla starts on an API key or gateway gets
`CLAUDE_CODE_PROMPT_CACHE_TTL=1h` (1-hour cache writes cost more than 5-minute
ones). A subscription sign-in is left alone. To choose yourself, set
`"promptCacheTtl": "5m"` (or `"1h"`) in a Claude Code settings file, or
`CLAUDE_CODE_PROMPT_CACHE_TTL` in the executor command; Mewla never overrides
it.

**Prompt suggestions.** Claude Code's next-prompt suggestion is on where you
talk to Claude in [Chat](sessions.md#suggested-next-prompt): Brain, and the
Sessions you start (`CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION=true`). It is one more
request with the whole context after each turn, so delegated Workers and every
other agent Session Mewla starts have it off (`false`): nobody types to them. A
value in the executor command, or in the `env` block of a Claude Code settings
file, outranks Mewla's; `promptSuggestionEnabled` in the settings does not.

**Images and web search in Codex.** Codex's `image_gen` and `web.run` go to the
selected Codex connection, once and without retry, so it must serve them.
Codex hides `image_gen` on a free ChatGPT plan; to offer it anyway, add `-c
cli_auth_credentials_store="ephemeral"` to the Codex executor command. To use
an image model other than `gpt-image-2`:

```sh
mewla providers image-model set <model>     # --connection <id> for another
mewla providers image-model show
mewla providers image-model clear
```

The Model Provider and Brain's executor are separate choices; changing one
never changes the other. What providers see is in
[Security and privacy](security-and-privacy.md).

## Your agents' plugins and Skills

Tap the cat, then **Extensions**. Under **From your agents**, each agent has a
row with what it installed itself, such as "Codex · 6 plugins · 34 Skills".

An agent's page lists its **Plugins** (Claude Code and Codex) and **Skills**:
built-in, global and project Skills, with a plugin's Skills inside the plugin.
Skills in `~/.agents/skills` serve several agents and are listed once, under
**Shared**. Antigravity's Skills are in `~/.gemini/config/skills` and a
project's `.agents/skills`.

The page opens on **Global**. Tap the chip under the title to pick a project
folder your Sessions work in and see what the agent gets there. In a Session,
**⋯ › Skills** opens this page with the Session's folder picked.

Open a Skill to see its description, files, agents and every copy. **Delete
Skill** removes the copy you opened, after you confirm; built-in copies and
plugin-owned copies are protected. A plugin's page shows its Skills, MCP
servers and apps, and can uninstall it.

## Check your agents

```sh
mewla doctor
```

It reports which configured agents are on `PATH` and of a supported version,
and exits nonzero when the machine is not ready. An agent that takes more than
3 seconds to answer (a cold start) is still listed as usable.

## Antigravity

`agy` is Google's Antigravity CLI. Install it, then run `agy` once and sign in
with Google in the browser:

```sh
curl -fsSL https://antigravity.google/cli/install.sh | bash     # macOS, Linux
irm https://antigravity.google/cli/install.ps1 | iex            # Windows
```

`agy models` lists your plan's models. Antigravity can run Workers and be
Brain's agent (`mewla brain use agy`).

Mewla runs agy through its Agent Client Protocol server (`agy acp`), so Chat,
Stop, approvals and questions, the Model sheet and token counts work as for
Claude Code and Codex; no price is shown, since agy runs on your Google plan.
One difference: the Session's Terminal shows Mewla's view of the conversation
with a line to type on (Enter sends, Ctrl-C stops a turn, a digit answers a
question), not agy's full-screen interface. To open the conversation in agy
itself, run `agy --conversation <id>`. Mewla writes nothing into your
`~/.gemini`.
