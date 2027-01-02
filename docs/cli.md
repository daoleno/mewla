# Commands

Look up any `mewla` command; groups follow `mewla --help`.

`mewla <command> --help` prints a command's flags; a group named alone
(`mewla worker`) lists its subcommands. Commands that talk to the running
daemon use its local control socket, not the network. Most accept `--json`.

## Start

| Command | What it does |
| --- | --- |
| `mewla` | Start Mewla on 127.0.0.1:9876 (same as `mewla serve`) |
| `mewla --lan` | Also listen on Wi-Fi/LAN and Tailscale; the app encrypts, trusted networks only |

## Connect a phone or browser

| Command | What it does |
| --- | --- |
| `mewla login [-name <word>] [-with google\|apple\|github\|email] [-email <address>]` | Remote access: an HTTPS address that works from any network; `-email` signs in with a code typed in the terminal |
| `mewla account [add [-with <way>] \| remove <way> [<address>]]` | How your Mewla account signs in: list, add or remove Google, Apple, GitHub or email |
| `mewla logout [-delete-account]` | Turn remote access off; `-delete-account` deletes the account (in the app: tap the cat, your computer, **Name, address and rules**, **Delete Mewla account**) |
| `mewla web [--print]` | Open the web UI here, paired; `--print` prints the addresses |
| `mewla pair [address]` | One-time QR and links to pair a phone or browser |
| `mewla pair --details` | Also every paste and browser link |
| `mewla address list / add <https-url> / remove <address>` | The addresses phones and browsers use |
| `mewla devices list` | Paired phones and browsers |
| `mewla devices add` | Open Add a browser for five minutes |
| `mewla devices pending` | Browsers waiting to be let in (no codes) |
| `mewla devices approve <code>` | Let in the browser that shows this six-digit code |
| `mewla devices cancel` | Close Add a browser; whoever waits is refused |
| `mewla devices revoke -id <device-id>` | Revoke a paired device |
| `mewla devices log [-id <device-id>]` | Who asked to pair, who got in, and what each device did |

See [Connect and pair](connect-and-pair.md).

## Set up and maintain

| Command | What it does |
| --- | --- |
| `mewla doctor [--json]` | Is this computer ready? state, port, agents |
| `mewla deps [-agent codex]` | Offer an agent CLI's official install; `-agent` installs it and Brain runs on it |
| `mewla setup` | Guided first-run setup: pick Brain's agent |
| `mewla setup remote` | Over SSH: sign in with a code, run in the background, pair a phone |
| `mewla boot install / status / uninstall` | Start at login (systemd user unit, LaunchAgent, logon task) |
| `mewla boot give-back` | Once Mewla has stopped: Codex and Claude Code get their own settings back |
| `mewla host status` | The session host that keeps Session terminals running |
| `mewla attach [name / brain / id]` | Show a live Session here and type into it; Ctrl-\ detaches |
| `mewla attach --all` | Tile every live Session; Enter opens one, Ctrl-] back, q leaves |
| `mewla update [--check]` | Verify and install the latest release, then restart onto it |
| `mewla restart [-if-older]` | Restart onto the installed version; Sessions keep running |
| `mewla telemetry status / on / off / show / reset` | Anonymous usage counts |
| `mewla version [--json]` | Version, commit and platform |

`attach` with no argument opens a picker of live Sessions (arrows move, typing
filters, Tab tiles them all). The terminal you last typed in or resized sets
the Session's size. What usage counts send:
[Security and privacy](security-and-privacy.md#usage-counts). Install and
update details: [Install and update](install-daemon.md).

## Agents and tools

### Brain and Work

| Command | What it does |
| --- | --- |
| `mewla brain executors` | Brain's agent and the agents available |
| `mewla brain use <executor>` | Move Brain to another agent; the thread stays |
| `mewla brain executors add <name> -like claude / codex` | A second sign-in as its own executor |
| `mewla brain executors login <name>` | Sign in to that executor's account |
| `mewla brain workspace` | Path to Brain's notes |
| `mewla brain thing list / move / rename / close` | What each Work belongs to: one row on the Work page. `worker spawn` and `brain work create` need `-thing <id>` or `-new-thing "<name>"`; `worker spawn -work <id>` takes neither |
| `mewla brain live-text on / off / status` | Show replies while they are written (Brain, Codex and Pi Sessions, and Claude Sessions while Interactive cards are on) |
| `mewla ui --help` / `check <file>` / `build <file>` | Interactive cards: whether they're on, the format, and checking a card ([Sessions](sessions.md#interactive-cards-labs)) |
| `mewla comic make --text-file <file>` / `--picture <file>` | A comic of a moment, drawn in Brain's chat while Comics is on; `mewla comic --help` says whether it is ([Sessions](sessions.md#comics-labs)) |
| `mewla feed show` / `again` / `on` / `off` | The Feed: its cards and what you did with them, a round now, its switch in Settings ([Sessions](sessions.md#feed)) |
| `mewla brain work list [-all] [-id <work>]` | Work items; `-id` shows one |
| `mewla memory search "<phrase>" [--from user] [--since 30d]` | What you said or decided in Brain chat |
| `mewla memory show <id> [--around 3]` | A found message with the messages around it |

See [Brain and Work](brain-and-work.md).

### Workers

| Command | What it does |
| --- | --- |
| `mewla worker list` | Workers and their state |
| `mewla worker status / capture / close -id <session>` | Capture: the transcript |
| `mewla worker send -id <session> --work-id <work> -text "Also update the tests"` | Message a Worker |
| `mewla worker send -id <session> -command /compact` | The agent's own /compact |
| `mewla worker answer -id <session> -prompt <id> -choice 1` | Answer a blocking prompt |
| `mewla worker approvals` | Decisions agents wait on; approve answers one |

`worker spawn`, `progress`, `release`, `receipt`, `brain context`, `brain
playbooks`, `brain gc` and the other `brain work` actions are what Brain and
its Workers call.

### Calendar, Triggers, Watch

| Command | What it does |
| --- | --- |
| `mewla calendar list / get / create / update / cancel / run / snooze / done` | Calendar items |
| `mewla trigger list / get / create / messages / check / pause / resume / delete` | Triggers |
| `mewla watch status / projects / signals / problems` | What Watch collects |
| `mewla watch enable / disable` | Judgment on or off; costs tokens |
| `mewla watch problem label <id> real / not / later [--note "why"]` | Tell Watch whether a problem was real |
| `mewla watch triage [--backlog]`, `mewla watch brief` | Triage now; the latest brief |

See [Calendar](calendar.md), [Triggers](calendar.md#triggers),
[Watch](watch.md).

### Extensions and services

| Command | What it does |
| --- | --- |
| `mewla connections list` | Connected Extensions accounts |
| `mewla connections import-gh` | Copy your gh login into the daemon's vault |
| `mewla aws / gcloud / gws <args>` | The connected cloud CLI; changes need `--mewla-authorize` |
| `mewla providers image-model / fallback / local / usage` | Codex image model, connection fallback, local model servers |
| `mewla service list` | Services Workers can see |
| `mewla service register -unit my-preview.service -name "Docs preview" -port 3080` | Register a service |
| `mewla service unregister -unit my-preview.service` | Remove it |
| `mewla agents mcp connect [-for claude / codex]` | Let a terminal agent hand work to Brain |
| `mewla agents mcp list / approve / deny / revoke / requests` | Outside agents and their requests |

See [Extensions](extensions.md), [Services](sessions.md#services),
[Agents outside Mewla](outside-agents.md).

### Screen, Chrome and other computers

| Command | What it does |
| --- | --- |
| `mewla screen status / list` | Support, permissions, allowed devices; what Screen lists |
| `mewla screen disable` | Screen off; every device must be allowed again |
| `mewla screen enable [-allow-sleep]` | Turn Screen on |
| `mewla agent-use status / on / off / fix` | Agents use your Chrome; the app's one switch, in Settings › Permissions |
| `mewla computers list [-all]` | Other Mewla computers this Brain can use |
| `mewla computers invite`, then `mewla computers add <invite>` on the other | Connect two computers without the app |
| `mewla computers allow <computer> [-no]` | Let that computer use this one |
| `mewla computers read / ls <computer>:<path>` | Read a file or list a folder there |
| `mewla computers run <computer> -- <command>` | Run a command there |
| `mewla computers rules [<computer>]` | A computer's own rules; every Worker started there gets them |
| `mewla computers rules -set TEXT` (or `-file F`, `-clear`) | Write this computer's rules |
| `mewla computers remove <computer>` | Forget a computer |

See [Screen](screen.md), [Agents in your browser](your-browser.md),
[Your other computers](computers.md).

### Machine

| Command | What it does |
| --- | --- |
| `mewla resources` | One resource sample as JSON |
| `mewla heavy run [-wait 60m] [-mem 6] -- <command>` | Run a heavy job (VM, emulator, Gradle/Xcode/release build, full multi-service gate) once the machine has room; several run at once |
| `mewla heavy run -lock PATH -- <command>` | The same as a mutex on PATH: one job at a time for one device (a shared emulator lane), no admission by resources |
| `mewla heavy status` | Running jobs (who, since when, CPU and memory now), waiting jobs with why, and the room left |
| `mewla gc status [--all]` | What this Session holds and what Mewla collected |
| `mewla gc plan` | Which finished worktrees and overgrown build folders Mewla would take now, and why it leaves the rest; takes nothing |
| `mewla gc why <pid / path>` | What holds it, or "not Mewla's" |
| `mewla gc keep <path> --until 7d --why "<reason>"` | Keep scratch past the Session, or a worktree where it is (30 days at most) |
| `mewla gc release <path / id>`, `mewla gc restore <id>` | Trash it now or end a keep; put a trashed item back |

`mewla heavy` is for VMs, emulators, Gradle/Xcode/release builds and full
multi-service gates. Unit tests, typecheck and lint never take it. A heavy job
starts when the machine has room: memory available is at least the job's
`-mem` (6 GiB by default) plus a 2 GiB reserve, and CPU and IO pressure are
under the lines Mewla already calls strained (PSI on Linux; memory pressure and
load per core on macOS). Several jobs run at once; after one starts, the next
waits 20 seconds so its footprint shows first. A job that waits says once why
("memory 3.1 GiB free, needs 8") and who uses the room, and `mewla heavy status`
lists the running and waiting jobs. Give `-lock PATH` only for one device a job
needs alone, such as a shared emulator lane: jobs naming the same path run one
at a time. `-wait 0` refuses at once with exit code 75 when there is no room.

See [Usage and resources](usage-and-resources.md#resources).

## Mail

Receive-only email addresses for an agent's task, on the Agent Mail Extension
(turn it on in Extensions). Output is JSON; mail text is third-party data.

| Command | What it does |
| --- | --- |
| `mewla mail new --for "sign-up at example.com"` | A new address (JSON, `.address`), open 7 days (`--days` up to 90) |
| `mewla mail wait ADDRESS --from example.com --timeout 3m` | Next unread mail: text, codes, links |
| `mewla mail messages [ADDRESS] [--limit N]` | Received messages |
| `mewla mail read ID [--html]` | Read one |
| `mewla mail attachment ID N --out PATH` | Save attachment N |
| `mewla mail list [--all]` | Your agents' addresses |
| `mewla mail keep ADDRESS --days N` | Also past the end of the Session |
| `mewla mail release ADDRESS` | Mail to it is refused from now on |

An address is released when its Session ends unless kept. See
[Agent Mail](extensions.md#agent-mail).

## Flags

| Flag | What it does |
| --- | --- |
| `-lan` | Listen on all networks (the app encrypts; trusted networks only) |
| `-addr host:port` | Listen on `host:port` instead of `127.0.0.1:9876` |
| `-loopback-only` | This computer only: no listeners on Wi-Fi/LAN or Tailscale |
| `-state-dir dir` | State directory (default `~/.mewla`); pass it to every command that should use it |
| `-relay-config path` | Mewla Relay config for a self-hosted relay (default `<state-dir>/relay.json`) |
| `-v`, `--version` | Print the version and exit |

To run a throwaway Mewla beside your own, set `MEWLA_STATE_ROOT=/absolute/dir`
for it and every command that talks to it, and give it its own `-addr` port.
All Mewla state moves there; `HOME` stays, so your agents stay signed in.
