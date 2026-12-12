# Commands

Look up any `mewla` command; groups follow `mewla --help`.

`mewla <command> --help` prints a command's flags; a group named alone
(`mewla worker`) lists its subcommands. Commands that talk to the running
daemon use its local control socket, not the network. Most accept `--json`.

## Start

```sh
mewla                 # start Mewla on 127.0.0.1:9876 (same as mewla serve)
mewla --lan           # also listen on Wi-Fi/LAN and Tailscale; plain HTTP, trusted networks only
```

## Connect a phone or browser

```sh
mewla login [-name <word>]        # remote access: an HTTPS address that works from any network
mewla logout [-delete-account]    # turn remote access off; -delete-account deletes the account
mewla web [--print]               # open the web UI here, paired; --print prints the addresses
mewla pair [address]              # one-time QR and links to pair a phone or browser
mewla pair --details              # also every paste and browser link
mewla address list|add <https-url>|remove <address>   # the addresses phones and browsers use
mewla devices list                # paired phones and browsers
mewla devices pending             # browsers asking to join, with their number
mewla devices approve|deny <number>   # the number the waiting browser shows
mewla devices revoke -id <device-id>
```

See [Connect and pair](connect-and-pair.md).

## Set up and maintain

```sh
mewla doctor [--json]             # is this computer ready? state, port, agents
mewla deps [-agent codex]         # offer an agent CLI's official install; -agent installs it and Brain runs on it
mewla setup                       # guided first-run setup: pick Brain's agent
mewla setup remote                # over SSH: sign in with a code, run in the background, pair a phone
mewla boot install|status|uninstall   # start at login (systemd user unit, LaunchAgent, logon task)
mewla boot give-back              # once Mewla has stopped: Codex and Claude Code get their own settings back
mewla host status                 # the session host that keeps Session terminals running
mewla attach [name|brain|id]      # show a live Session here and type into it; Ctrl-\ detaches
mewla attach --all                # tile every live Session; Enter opens one, Ctrl-] back, q leaves
mewla update [--check]            # verify and install the latest release, then restart onto it
mewla restart [-if-older]         # restart onto the installed version; Sessions keep running
mewla telemetry status|on|off|show|reset   # anonymous usage counts
mewla version [--json]
```

`attach` with no argument opens a picker of live Sessions (arrows move, typing
filters, Tab tiles them all). The terminal you last typed in or resized sets
the Session's size. What usage counts send:
[Security and privacy](security-and-privacy.md#usage-counts). Install and
update details: [Install and update](install-daemon.md).

## Agents and tools

### Brain and Work

```sh
mewla brain executors             # Brain's agent and the agents available
mewla brain use <executor>        # move Brain to another agent; the thread stays
mewla brain executors add <name> -like claude|codex   # a second sign-in as its own executor
mewla brain executors login <name>
mewla brain workspace             # path to Brain's notes
mewla brain objective show|set "<goal>"|clear   # the goal line under the Brain title
mewla brain live-text on|off|status   # show Claude Brain replies while they are written
mewla brain work list [-all] [-id <work>]
mewla memory search "<phrase>" [--from user] [--since 30d]   # what you said or decided in Brain chat
mewla memory show <id> [--around 3]
```

See [Brain and Work](brain-and-work.md).

### Workers

```sh
mewla worker list
mewla worker status|capture|close -id <session>   # capture: the transcript
mewla worker send -id <session> --work-id <work> -text "Also update the tests"
mewla worker send -id <session> -command /compact   # the agent's own /compact
mewla worker answer -id <session> -prompt <id> -choice 1   # answer a blocking prompt
mewla worker approvals            # decisions agents wait on; approve answers one
```

`worker spawn`, `progress`, `release`, `receipt`, `brain context`, `brain
playbooks`, `brain gc` and the other `brain work` actions are what Brain and
its Workers call.

### Calendar, Triggers, Watch

```sh
mewla calendar list|get|create|update|cancel|run|snooze|done
mewla trigger list|get|create|check|pause|resume|delete
mewla watch status|projects|signals|problems
mewla watch enable|disable        # judgment on or off; costs tokens
mewla watch problem label <id> real|not|later [--note "why"]
mewla watch triage [--backlog] | brief
```

See [Calendar](calendar.md), [Triggers](calendar.md#triggers),
[Watch](watch.md).

### Extensions and services

```sh
mewla connections list            # connected Extensions accounts
mewla connections import-gh       # copy your gh login into the daemon's vault
mewla aws|gcloud|gws <args>       # the connected cloud CLI; changes need --mewla-authorize
mewla providers image-model|fallback|local|usage   # Codex image model, connection fallback, local model servers
mewla service list
mewla service register -unit my-preview.service -name "Docs preview" -port 3080
mewla service unregister -unit my-preview.service
mewla agents mcp connect [-for claude|codex]   # let a terminal agent hand work to Brain
mewla agents mcp list|approve|deny|revoke|requests
```

See [Extensions](extensions.md), [Services](sessions.md#services),
[Agents outside Mewla](outside-agents.md).

### Screen, Chrome and other computers

```sh
mewla screen status|list          # support, permissions, allowed devices; what Screen lists
mewla screen disable              # Screen off; every device must be allowed again
mewla screen enable [-allow-sleep]
mewla agent-use status|on|off|fix # agents use your Chrome; the app's one switch
mewla computers list [-all]       # other Mewla computers this Brain can use
mewla computers invite | add <invite>   # connect two computers without the app
mewla computers allow <computer> [-no]  # let that computer use this one
mewla computers read|ls <computer>:<path>
mewla computers run <computer> -- <command>
mewla computers rules [<computer>]      # a computer's own rules; every Worker started there gets them
mewla computers rules -set TEXT | -file F | -clear   # write this computer's rules
mewla computers remove <computer>
```

See [Screen](screen.md), [Agents in your browser](your-browser.md),
[Your other computers](computers.md).

### Machine

```sh
mewla resources                   # one resource sample as JSON
mewla heavy run [-wait 60m] -- <command>   # one heavy job (VM, emulator, release build) at a time
mewla heavy status                # who holds the heavy lock, since when
mewla gc status [--all]           # what this Session holds and what Mewla collected
mewla gc why <pid|path>           # what holds it, or "not Mewla's"
mewla gc keep <path> --until 7d --why "<reason>"   # keep scratch past the Session (30 days at most)
mewla gc release <path|id> | restore <id>
mewla repo-map scan <folder|URL> | render <map folder>
```

See [Usage and resources](usage-and-resources.md#resources),
[Repo map](repo-map.md).

## Mail

Receive-only email addresses for an agent's task, on the Agent Mail Extension
(turn it on in Extensions). Output is JSON; mail text is third-party data.

```sh
A=$(mewla mail new --for "sign-up at example.com" | jq -r .address)   # open 7 days (--days up to 90)
mewla mail wait "$A" --from example.com --timeout 3m   # next unread mail: text, codes, links
mewla mail messages [ADDRESS] [--limit N]
mewla mail read ID [--html]
mewla mail attachment ID N --out PATH
mewla mail list [--all]
mewla mail keep ADDRESS --days N   # also past the end of the Session
mewla mail release ADDRESS         # mail to it is refused from now on
```

An address is released when its Session ends unless kept. See
[Agent Mail](extensions.md#agent-mail).

## Flags

| Flag | What it does |
| --- | --- |
| `-lan` | Listen on all networks (plain HTTP; trusted networks only) |
| `-addr host:port` | Listen on `host:port` instead of `127.0.0.1:9876` |
| `-loopback-only` | This computer only: no listeners on Wi-Fi/LAN or Tailscale |
| `-state-dir dir` | State directory (default `~/.mewla`); pass it to every command that should use it |
| `-relay-config path` | Mewla Relay config for a self-hosted relay (default `<state-dir>/relay.json`) |
| `-v`, `--version` | Print the version and exit |

To run a throwaway Mewla beside your own, set `MEWLA_STATE_ROOT=/absolute/dir`
for it and every command that talks to it, and give it its own `-addr` port.
All Mewla state moves there; `HOME` stays, so your agents stay signed in.
