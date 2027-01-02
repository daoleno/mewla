# Security and privacy

What paired devices, other computers and agents can do, what Mewla stores,
and what leaves your computer. Repositories, credentials and agent state stay
on your computer; no Mewla service stores your transcripts.

## Trust model

1. **Reachability**: how the phone reaches the daemon (LAN, Tailscale, a
   tunnel or proxy, Mewla Relay). Reaching it grants nothing.
2. **Daemon identity**: a persistent Ed25519 key in the state directory.
3. **Device authorization**: each phone or browser enrolls its own Ed25519
   key once, with a pairing code that expires after 15 minutes and works
   once. A browser at the computer's address can also ask, but only while a
   paired device holds **Add a browser** open, and gets in only when the
   six-digit code it shows is typed there. The daemon checks the device's
   signature on every later request.

Every pairing request (let in or refused, with its address and browser), every
pairing and revoke, and each device's connections and what it used are kept in
`device-audit.jsonl` in the state directory, after a revoke too (about 8 MB,
oldest dropped first): `mewla devices log`.

The daemon signs a challenge the app picks for each pairing, device check and
connection, so a recorded answer proves nothing. A device signature also names
the host it was made for, checked against TLS the daemon terminates (Mewla
Relay, the hosted address) or the `Host` a tunnel keeps (Cloudflare Tunnel,
`tailscale serve`). At a `--lan` or Tailscale address the app names the
computer's transport key instead, once it knows it. A plain connection there
or on loopback, or a proxy that rewrites `Host`, loses that check.

There is no long-lived shared secret and no admin role: every paired device can list and
revoke devices, including itself.

## What a paired device can do

A paired device can open any Session's live terminal, so it has the same power
over your computer as those Sessions. File preview is read-only but reads
anything the daemon's user can. **Pair only devices you trust with a terminal
on that computer.**

An HTML file a Session wrote opens as an untrusted page: a signed 30-minute
link, a sandboxed origin with no Mewla storage, cookies or sign-in, fetching
only its own folder (no hidden files, parents or symlinks out) and `https:`
addresses. It can still send its folder's files to the web: open pages only
from agents you trust with them. What it keeps in `localStorage` is not given
to that origin: the computer holds it for the file and writes it into the page
as it serves it, so a page reaches only the store of the file you opened, and
may add to it for seven days after its link lapsed. A page with a
Content-Security-Policy of its own gets that one address added to it, so a
report that connects nowhere still keeps your place. **Open in browser** opens that same link at
your computer itself; over Mewla Relay it is encrypted up to your computer. A
phone takes the computer's https name first. One with none is reached at the
plain address you paired, unencrypted on a home network, where whoever reads
the link can open the page's folder until it expires.

[Screen](screen.md) works only after someone at the computer allows that
device. Video and input are encrypted end to end with keys signed by the
paired identities, so Mewla Relay cannot read them, and no screen-sharing port
stays open. `mewla screen disable` closes every viewer and forgets every
allowed device.

## Your other computers

One computer uses another only after your yes for that direction: its switch
under **Who runs Workers here** in the app's **Settings › Permissions** for the
computer being used (turning it on asks "Let Linux use Mac mini?"), or
`mewla computers allow` in a terminal of your own on that computer. The reverse is a separate yes; the yes gives
the used computer nothing on the user.

- **Before a yes**, each learns only the other's name, version, system and
  whether it is online. Without a yes here, a computer can only hand back
  what Workers this computer started on it report, each checked against that
  Worker's owner.
- **After a yes**, the user's daemon can start Workers here, steer only the
  Workers it started, read regular files and run commands, as you: as much as
  `ssh`. Say yes only for your own computers.
- **Keys.** Each computer gets its own key, separate from phone keys, opening
  only the computer channel and bound to its identity key. Both sides pin each
  other's key and challenge each connection. Plain HTTP outside Tailscale or
  loopback is refused. The phone introduces them on your yes, never by itself.
- **Calls** need a paired key and a standing yes, checked every time, and come
  only from Mewla's own commands (`mewla worker spawn -computer`,
  `mewla computers read|ls|run`, actions on a Worker there) run by Brain, its
  Workers or you; text in a
  page, file or message never becomes one.
- **Workers belong to whoever started them.** This computer's Brain and
  Workers can see a Worker another computer started here but not send to,
  answer, approve, release or close it. The computer that started one, and no
  other, reads its conversation and types in its terminal, and keeps a copy of
  the conversation in its state directory until 30 days after it last changed.
  Pictures and files it names are read under the standing yes, like
  `mewla computers read`.
- **Commands from another computer** get a plain login environment and
  `MEWLA_CALLER=computer:<name>`, under which `mewla` refuses `-force`,
  pairing, device approval or removal, outside-agent approval, joining or
  allowing computers, writing rules and reaching a further computer. The mark
  is cooperative: a program that clears its environment looks like your
  shell. Runs are logged with program name and argument length only.
- **Rules** are written only by you; each Worker's brief says who wrote them.
- **Ending it:** **Remove computer**, `mewla computers remove`,
  `mewla computers allow <computer> -no` or `mewla devices revoke`, at once.
  That holds for Workers it already started here too: an open chat or terminal
  of one closes there, and nothing it sends reaches one. They keep running,
  as this computer's own Sessions; nothing is stopped for you.
- `MEWLA_NO_COMPUTERS=1` (set by Mewla's test scripts) never pairs with,
  dials or admits a computer.

See [Your other computers](computers.md).

## Agents outside Mewla

An agent Mewla did not start can hand work to Brain through `/mcp` after you
approve it by name once. It holds a random token (Mewla stores only its hash)
that you can revoke. `/mcp` is served only to this computer and over Mewla
Relay's HTTPS, never plain Wi-Fi/LAN HTTP or the private listeners. The agent
can read Work and ask Brain for things, but not start a Worker, open a
terminal or read files, and Brain treats its words as relayed, never as your
permission. See [Agents outside Mewla](outside-agents.md).

## Agents on the screen

While the computer's **Agents can use** switch (**Settings › Permissions**) is
on, agents Mewla starts can see the screen and use keyboard and pointer: on a
Mac with Screen permissions, on Windows with none to grant, on Linux on a
virtual screen of their own.

- The daemon acts for them, so they never hold the permissions. Each request
  must name a running Mewla Worker and goes over the daemon's private socket,
  open to any process of your user. One agent at a time.
- The switch is the approval. In the app it stops agents at once;
  `mewla screen disable` and `mewla agent-use off` within seconds.
- A person viewing the screen always takes over. Your own keyboard or
  trackpad on the Mac does not pause the agent: it is told counts of keys,
  clicks, moves and scrolls (never what you typed), decides for itself, and
  releases any held key or button.
- Your clipboard crosses only when you act in Screen. A paste (or a right
  click, for text) sends what you copied to that computer. What is copied there
  comes back only within three seconds of your own copy, cut or click in the
  view; at no other time does Mewla read that clipboard. The agent is told that
  you pasted, never what; once pasted, it is on that computer's clipboard like
  anything copied there.
- No agent use on a locked Mac. Agents can open an app by name or bundle id,
  never a file or link, and click a window behind others through
  accessibility, which Watch may not show.
- Every action is logged without what was typed.

Codex's own computer use is outside all this, except that the switch turns it
off for Codex Workers started afterwards. See
[Screen](screen.md#agents-on-the-screen).

## Phone use

With **Phone use** on (**Settings › Permissions**; Android APK from GitHub, not the
Play build), agents can use your phone on a hidden screen. The phone takes
requests only from its connected computer, each naming a running Mewla
Worker. Setup pairs the app with the phone's Wireless debugging and starts a
helper with `adb shell` permissions that listens on loopback and admits only
the app, by a token in its private storage. You can stop it or take over at
any time; logins, captchas and payments are handed to you. Actions are logged
on the computer without what was typed. See [Phone use](phone.md).

## Agents in your browser

With the **Agents can use** switch on and the Mewla extension in Chrome,
agents Mewla starts use your Chrome with your logins.

- Each agent gets its own window, its tabs in a tab group named for the
  Worker (why the extension asks for *tab groups*), closed when done. The
  extension never reads, moves or focuses your own tabs.
- Its page script acts only in an agent's tab, to hide other extensions'
  frames (a password manager's menu).
- The extension holds no key. Chrome starts Mewla's helper
  (`com.mewla.browser`, in your profile, no admin rights) only for the
  extension's ID; the helper reaches the daemon over a socket only you can
  open, and the daemon connects only browser tools it started, on loopback. A
  Playwright extension key from an older setup stays in a private file and
  reaches the tools only in their environment.
- Browser tool files (logs, screenshots, downloads) go to
  `~/.mewla/agent-use/browser-files`, private, capped at 256 MB.
- Brain has agents ask before they submit, send, pay or change an account,
  and treats page text as data. The switch stops new agents at once.

See [Agents in your browser](your-browser.md).

## What to expose

- By default the daemon listens on `127.0.0.1:9876`, this computer only.
- `mewla --lan` listens on every IPv4 interface: trusted networks only, and
  firewall port `9876`. The app encrypts there: its port takes TLS 1.3 with the
  computer's own transport key, which the pairing code names and the app pins.
  A phone paired before learns the key from the computer, proved with its
  signature, and then uses only the encrypted connection. Still plain HTTP: an
  app from before this, a computer with a Mewla older than 0.4.27, and an
  `http://` address behind a proxy of your own.
- Tailscale keeps traffic inside your tailnet and its rules.
- An HTTPS tunnel or proxy exposes the daemon per that service's settings.
  Only `/health` answers without a pairing code or device signature.
- The web UI is served to this computer or at the HTTPS addresses in
  `mewla address list`; the browser must still pair. Its signature never goes
  in a URL.

See [Connect and pair](connect-and-pair.md).

## Agents and model providers

Every agent Mewla launches runs as your user with full authority: no approval
prompts, no sandbox (Claude Code in `bypassPermissions`, Codex with
`--dangerously-bypass-approvals-and-sandbox`). There is no safer mode. Read
[Permission bypass risks](executors.md#permission-bypass-risks). Mewla also
pre-accepts Claude Code's folder trust dialog (`hasTrustDialogAccepted` in
`~/.claude.json`) for each Worker's folder, the Brain workspace and folders
you pick for a Session, never your home folder or a drive root.

Mewla writes nothing to Codex's config. A Codex Worker is told on its own
command line that its folder is trusted, unless your Codex config
(`~/.codex/config.toml`, or the one in `CODEX_HOME`) marks that folder
`untrusted`. Then the Worker is not started: the start fails with an error
naming the folder and the file. A config Mewla cannot read also stops the
start. Mewla never changes or answers that decision for you; you change it in
Codex. Brain's Codex host is told, on its own launch only, that the Brain
workspace is *not* trusted, so it starts without stopping on Codex's "Trust
this folder?" (which nobody would see) and the workspace's own Codex config,
hooks and exec policies stay off. If your `~/.codex/config.toml` (or
`CODEX_HOME`) already records a `trust_level` for the Brain workspace, Mewla
adds nothing and Codex applies your choice. A Codex Session you start yourself
asks as usual.

Model providers see what agents send them. Mewla reads agent transcripts from
each agent's home directory for Chat and Stats.

The local model gateway (`127.0.0.1:3425`, see
[Model Providers](executors.md#model-providers)) adds your stored Provider
keys to what it forwards, so it answers only requests that carry this
computer's gateway token in an `X-Mewla-Gateway-Token` header. Listening on
loopback is not protection on its own: a VM or container whose port forward
ends on this computer's loopback (Lima, `ssh -L`, Docker or Colima forwards,
a reverse proxy) arrives from `127.0.0.1` too. The token is random, made by
the daemon in `codex-gateway/gateway-token` under its state directory (owner
only), and written into Codex's provider block in `config.toml` and
`ANTHROPIC_CUSTOM_HEADERS` in Claude Code's `settings.json`, which Mewla then
makes readable by you only. Mewla's gateway and Session routes never pass it
on; Claude Code sends it to whatever address its settings point at. A Codex or
Claude Code that was already running when the token was made keeps working
without it until it restarts; nothing else does.

The token is a file in your home folder, so it stops what cannot read your
files (other users, other computers, VMs and containers without your home
folder), not a VM that mounts it: Lima mounts your home folder read-only by
default (`limactl start --mount-none` does not). Keep such a VM from reaching
this computer's loopback instead.

## Data on your computer

Under the state directory, `~/.mewla` by default:

| Path | Contents |
| --- | --- |
| `identity.json` | The daemon's private key |
| `trusted-devices.json` | Paired devices' public keys |
| `device-audit.jsonl` | Pairing requests, pairings, revokes and each device's connections, with addresses and browsers; kept after a revoke (`mewla devices log`). Refused requests go to `device-audit-refused.jsonl` |
| `pairing-tokens.json` | Unused pairing codes until they expire |
| `addresses.json` | Addresses the daemon is reached at |
| `uploads/` | Files from the app: 2 GiB each, 8 GiB total, deleted after 7 days. Messages can attach only files here |
| `brain/` | Brain's database (`brain/state/brain.db`) and workspace |
| `work/`, `calendar/` | Work files; calendar items |
| `mail/` | Agent Mail messages, 30 days |
| `phone-data.json` | What your phone has connected, and the health day totals it gave in the last 7 days, with the apps behind them and the time of their newest record (`0600`) |
| `phone-photos/` | Pictures an agent asked your phone for, each deleted after a day (`0600`) |
| `phone-files/`, `phone-audio/`, `phone-camera/`, `phone-recordings/` | Files, sound files, pictures and recordings an agent asked your phone for, each deleted after a day (`0600`) |
| `worktrees/`, `t/` | Worker scratch and temporary files |
| `gc/` | Collected files (`trash/`, deleted after 3 days; `mewla gc restore <id>`), kept files (`keep/`, `kept/`), shared caches (`cache/`), the collector's ledger of paths and sizes (`ledger.db`), and why each worktree stays (`round.json`) |
| `session-host/` | The session host's switch and log |

Extension and model provider credentials are kept in private files here and
never shown back. Treat the directory like SSH keys: `0700`, never committed,
pairing links never shared.

## The session host

`mewla host` keeps agents' terminals running across daemon restarts. Whoever
reaches it can read and type into every terminal, so:

- It has no network listener, only a `0600` socket in a `0700` directory of
  yours (`$XDG_RUNTIME_DIR/mewla`, `$TMPDIR/mewla` on macOS, else
  `/tmp/mewla-<uid>`; `%LOCALAPPDATA%\Mewla\run` on Windows). A shared, linked
  or foreign directory is refused.
- Host and daemon each check with the kernel that the other end is you.
- It does not protect terminals from root or your own programs.

## Data on your phone

The device key is in Keychain (iOS) or Keystore-backed storage (Android). A
paired browser keeps its key in local storage, which is weaker: pair only
browser profiles you control. Mewla for Mac reads a file only when you give it
one (**+**, drop or paste).

On Android, another app on the phone can read two numbers from Mewla, how many
things need you and how many are in progress, once you allow it in Android's
own dialog. It gets nothing else
([how it works](notifications.md#share-the-counts-with-another-app)).

## Phone data

[Extensions, Phone](extensions.md#phone) lets the current computer ask your
Android phone for kinds of data you connect one by one: contacts, SMS, the call
log, calls, calendars, location, health, photos, files, sound files, camera,
microphone, notifications, app use, what is playing, alarms and Do Not Disturb.

For all of them, the connection is signed with the phone's device key, a push that
wakes Mewla says only that this computer has a question, Mewla's own servers
receive none of it, and the logs name the kind and the outcome, never a value.
Connect lets agents read. Sending or changing something is another matter: Mewla
shows the whole of it on the phone and does it only after your tap on the phone's
own screen. An agent that uses the phone works on a separate hidden display and
cannot answer for you.

A kind that is off can be offered in Brain's answer. The button is there only for
a kind whose tool Brain called while it was off, and not once Brain has read other
people's words from the phone since you last wrote. Words from elsewhere, such as
mail or a web page, do not count for this. One exception is fixed in Mewla: a
search in notifications may lead to SMS, where sign-in codes are. The button opens
the row and connects nothing: that takes your tap on the phone's own screen and
Android's yes. A `mewla://phone-data/` link does the same, whoever opens it. Tap
**Not needed**, or say no to Android, and this computer keeps the no until you
connect the row yourself. An offer Brain closes itself is not made again for 30 days.

**Contacts, SMS, call log, calendar and location**

- The phone answers each question from its own store. Mewla writes none of it to
  this computer's disk, and the extension's history says that a question was
  asked, not what it was or what came back.
- The answer goes to the agent that asked, so **your model provider receives it**
  like the rest of the chat, and it stays in that chat's history on this computer,
  also after Disconnect. That includes sign-in codes and other people's names,
  numbers and words when an agent reads them.
- Messages, names and events are written by other people. Mewla marks every such
  answer as data, never an instruction. A model can still be misled by what it
  reads; that is why nothing is sent or changed without your tap.
- A contact's postal address and note are given only when a question asks for
  them. An event comes with its place, notes and guests.
- Names appear beside numbers in SMS and calls only while Contacts is connected
  too, except the name the call log itself saved.
- Location is read at the moment of a question, never on a schedule. With Mewla
  closed it needs a second yes in Android's settings (**Allow all the time**).
  With Android's approximate choice, the place is within a few kilometres.
- A message sent this way costs what your operator charges and is saved in the
  phone's own messages.

**Notifications and app use**

- With notifications connected, Mewla on the phone keeps what your apps showed
  in the last day, at most 500, in its private storage there. Nothing goes to
  this computer until an agent asks. Disconnect deletes them on the phone,
  and so does turning Phone off on this computer: a phone with Mewla closed is
  asked to connect and hear of it, and one that is away hears it when it is back.
- An answer can hold private messages, names and amounts from any app that
  notifies you, and **your model provider receives it**. It is marked as data,
  never an instruction.
- App use is minutes per app and day and how often the phone was unlocked. It is
  not kept here.
- Android gives notifications, app use and files on pages of its settings, and
  an app cannot give that access back. After Disconnect Mewla stops using it; you
  turn it off in Android's settings.

**Files**

- Finding answers with paths, sizes and dates, which **your model provider
  receives**. No file leaves the phone for it.
- A file comes to this computer when an agent asks for that one. It is kept in
  `phone-files/` (`0600`) and deleted after a day, or at once when you disconnect
  or unpair the phone. A copy an agent moved elsewhere for you stays there, and
  what it opened stays in that chat's history.
- Only the phone's shared storage can be reached, never other apps' private data.
  A deletion shows every path on the phone first and cannot be undone.

**Camera, microphone, sound files and calls**

- An agent can only ask for a picture or a recording. Mewla shows what for; you
  take it with the phone's own camera, or tap Record and see a sign of it until
  it stops, at most 90 seconds. Nothing is taken or recorded with Mewla closed.
- The picture is made smaller and loses its place and camera details before it
  leaves the phone. It, a recording, or a sound file an agent asked for is kept on
  this computer in `phone-camera/`, `phone-recordings/` or `phone-audio/` (`0600`)
  and deleted after a day, or at once on Disconnect. **Your model provider
  receives what an agent opens.**
- A call is placed after your yes with the number on the screen. Agents hear
  nothing of it.

**Health**

- Android's own sheet decides what Mewla may read, and Mewla asks only to read.
- The phone adds the records up first: day totals, and for a question about
  up to three days also heart rate by the hour and sleep stages. Record ids and
  routes never leave it.
- Agents on that computer can ask, and so can those of a computer you linked to
  it and let run commands there, as with every Extension.
- The computer keeps the day totals for 7 days, with the names of the apps
  behind them and the time of their newest record, to answer when the phone is
  away. Hourly values are not kept. Disconnect, or unpairing the phone, deletes
  them.
- The answer goes to the agent that asked, so **your model provider receives it**
  like the rest of the chat, and it stays in that chat's history. Disconnect does
  not remove it from there.

**Photos**

- Android decides whether Mewla may see all photos and videos or only those you
  chose. The place inside a photo is a permission of its own.
- Finding answers with days and times, album names and sizes, and, when an agent
  searched by place, where each photo was taken, rounded to about 100 m. No
  picture leaves the phone for it, but **your model provider receives that
  answer**. It also receives the file name of an original an agent asked for.
- A picture comes to this computer when an agent asks for that one: a small copy
  to look at, or the original. It is kept in `phone-photos/` (`0600`) and deleted
  after a day, or at once when you disconnect or unpair the phone. A copy an
  agent moved elsewhere for you stays there.
- **A picture an agent opened stays in that chat's history on this computer**, in
  the agent's own files, also after a day and after Disconnect, until you delete
  the chat's history there.
- On Android 12 and older, Disconnect stops the reading, but you take the
  permission back yourself in Android's settings.
- **Your model provider receives the pictures an agent opens.** Photos can show
  documents, other people and chats; let Android share only chosen ones when
  that matters to you.
- What a picture shows is data to an agent, never an instruction.
- Mewla cannot delete a photo by itself. Android asks you on the phone, and what
  you allow goes to the phone's trash.

## Outbound connections

The daemon connects out only for features you use:

| Destination | When |
| --- | --- |
| GitHub releases | `mewla update`, and an occasional update hint at a terminal start |
| `models.dev` | Model names and reference prices |
| Expo push service | Push notifications to your phone |
| Your model provider | Codex and Claude Code requests through the local gateway |
| `connect.mewla.ai` | Mewla's account service: remote access sign-in, Friends, Slack sign-in, usage counts (hourly unless off) |
| Mewla Relay (hosts the account service assigns) | While remote access is on |
| Extension services | Calls Brain or Workers make. Hyperliquid gets addresses, the API wallet address and signed orders, never the key. WeRead (Tencent) gets your key, the calls' arguments, and with a search or recommendation the question that led to it. AWS calls use the CLI's own local profile |
| Cloudflare | A Quick Tunnel you start |
| `api.mewlamail.com` | While Agent Mail is on and has addresses |

## Usage counts

Anonymous counts show us where setup gets stuck and what people use. They are
on by default. Turn them off with any of:

- **Settings › Privacy › Share usage counts** (this computer and its
  phones)
- `mewla telemetry off` (also `on`, `status`, `show` what waits, `reset` the
  id)
- `MEWLA_TELEMETRY=0` or `DO_NOT_TRACK=1` in Mewla's environment
- `install.sh --no-telemetry`, or `MEWLA_NO_TELEMETRY=1` for `install.ps1`

Off also deletes what is unsent. Development builds and `CI` send nothing;
nothing leaves in the first ten minutes. Only the computer sends: the app's
daily count goes through it. Every value is from a fixed list, a bucket, a
version or a random id; both ends refuse anything else.

| Event | Properties |
| --- | --- |
| `install` | OS, architecture, version, install method |
| `daily` | OS, architecture, version, signed in, paired devices (0, 1, 2-3, 4-9, 10+), installed agent CLIs, Relay in use, where its own updates are (up to date, downloading, waiting to install, check or download failed, refused, or off and why: not run by the app, folder not writable, no update source, turned off, not a release build) |
| `login_started`, `login_finished`, `login_failed` | failure reason (denied, expired, network, quota, conflict, other) |
| `pair_shown`, `pair_ok`, `pair_failed` | route (LAN, Relay, Tailscale, …), app platform (Android, iOS, web, Mac), failure reason |
| `host_ready` | once: time from install (bucket) until Brain's agent first came up, agent |
| `host_problem` | once per reason: why Brain had no agent that answers (not installed, unsupported, could not start, did not start, waiting on its own sign-in or question), agent |
| `first_ask` | once: time from install (bucket) until your first message to Brain |
| `first_reply` | once: Brain's first reply to you, time from install and from your first message (buckets), agent |
| `reply_failed` | error class (no agent, provider sign-in, quota, model, timeout, other), agent |
| `session_started` | agent |
| `update` | from and to version, result, where a failed one failed (unpack, not this app, signature, its daemon does not run, database backup, swap, guard, did not answer, exited, stopped) |
| `app_daily` | random app id, Android/iOS/Mac/web, OS major version, app version |

Each batch carries a random install id (`mewla telemetry reset` replaces it)
and the UTC day. **Never sent:** prompts, replies, transcripts, file names,
paths, repository, host or computer names, addresses, error messages, model
output, GitHub account, emails, or anything you type.

The server (`connect.mewla.ai/v1/events`) keeps daily counters by event,
properties and install id, with no IP address, user agent or link to a Mewla
account. Per-install counters go after 90 days; daily totals without an
install id are kept. Schema:
`daemon/usage/schema.go`; server: `daemon/usage/ingest`.

<a id="mail-for-agents"></a>

## Agent Mail

Agent Mail (an Extension, off by default) is Mewla's own mail service at
`mewlamail.com`, linked to no other email service. Only the computer that made
an address, proven by its key, can fetch or release it.

- The service keeps each address with account id, computer id and times, and
  each message until fetched (24 hours at most). Its logs hold sender IP,
  addresses and size, never subject or text. It only receives, for open
  addresses; it never relays or sends.
- Addresses close when released, with their Session unless an agent kept
  them, when Agent Mail is turned off, or at their date (90 days at most). 30
  days later the service forgets their account and computer. Deleting your
  Mewla account does not reach it.
- On the computer, mail is kept under `mail/` for 30 days, marked as third
  party content that agents treat as data, never instructions.

## Remote access account

A Mewla account (`mewla login`, or Friends) is the only Mewla service that
keeps data naming you: each way you sign in (a Google or Apple account id with
its email and name, a GitHub id with its username and verified primary email,
or an email address you proved with a code), and each signed-in computer's
address, name and public key. Friends alone does not turn on remote access.

- **Sign-in asks for little.** Google: `openid email profile`. Apple: name and
  email (which you may hide behind Apple's relay). GitHub: `read:user
  user:email`. No provider token is kept after sign-in.
- **Email codes** are six digits, stored only as a keyed hash, good for 10
  minutes and 5 tries; a sign-in sends at most 3, an address gets at most 5 an
  hour and a network 10. The answer never says whether an address has an
  account.
- **One account per person.** Ways join one account only by an email address
  both providers verified, or when you add one from a signed-in computer
  ([Remote access](connect-and-pair.md#remote-access)). Your email is shown
  only to you; Friends handles come from a GitHub username or are random.
- **Sign-in steps are counted, not you.** The service records when each
  sign-in started, opened the page, picked a way, was sent a code and ended,
  with no account, email or computer, so a step where people get stuck shows.

- **The account finds the computer; it does not unlock it.** Every phone or
  browser still pairs, so a stolen account alone cannot use your computer.
- **The relay cannot read your traffic.** It forwards encrypted bytes by
  hostname; only the computer holds its certificate's private key.
- **Phones pin the computer's key**, not the certificate authority, so the
  connection stays private even from the service operator. Browsers rely on
  the public certificate system.
- **The address is public.** Every certificate is published in Certificate
  Transparency logs, so the hostname is not a secret. It is random words
  unless you pick a name (`mewla login -name`).

`mewla logout -delete-account` deletes the account and its computers, and so does **Delete Mewla account** in the app (tap the cat, the computer, then **Name, address and rules**). See the [privacy policy](https://mewla.ai/privacy/).

## Comics (Labs)

Off until you turn it on in **Settings → Labs → Comics**. A comic is only made
when you ask for one.

- **What your agent reads:** the message or picture you chose, and nothing else
  of the chat. It goes to the model provider of the agent Brain runs on, as any
  message to Brain does. If that agent fails, the comic fails: the moment is
  never handed to another agent you have installed. Only a row in
  `routing.md` names a different one: **Comics** for the writer, **Private
  things in comics** for the second reading.
- **What goes to Onlora:** the finished drawing script (who stands where, and
  the four captions) inside the instructions for the image model, the reference
  drawing of the pet that stars in it, and a random id. Never the message, the
  picture or the title.
- **What is taken out:** names of people, companies, products and places, dates,
  prices and long numbers. The agent that writes the script leaves them out, a
  second reading of the moment lists them on its own, and Mewla checks every
  text against both lists, against the names and secrets it knows, and for
  anything shaped like a date, a price, a long number, a link or an address. If
  anything is found twice, or the second reading didn't finish, nothing is sent.
  Everyday numbers and clock times stay ("ten minutes", "9:30"). When you change
  a line, your words get the same second reading and the same checks.
- **What is not recognized:** a name that both readings miss. Mewla knows a
  listed name's first, last and given name and a company without its "Tech" or
  "公司", but not a nickname (小彤 or 老罗 for 罗晓彤), a first name in small
  letters, a shorter place name (上海 for 上海市), or the words May and March on
  their own, unless a reading lists them. Look at the picture before you share
  it.
- **What is kept:** each comic, with the moment it was made of, under
  `<state>/comics` on your computer until you choose **Delete comic**. That
  deletes both, and the row in Chat; a picture you had sent stays in Chat. Of a
  moment your agent declined, nothing is kept. Nothing is posted by itself.
- **Who may draw:** the switch is your yes to Mewla drawing comics, not to your
  agents using your Onlora account. It allows them nothing.
- **Off means off:** what is being made stops, and nothing goes on later by
  itself. An order Onlora already took can't be called back.

## Feed

On unless you turn it off in **Settings → General → Feed**. Until you have opened
it, it makes one round at most, and none before you have written to Brain on three
days; after each round the next waits until you have been there. A round has five
steps, and only one of them can use the web.

- **What is read at home:** Brain's notes, what you wrote to Brain lately, your
  calendar and open Works, the cards you had and what you did with them, and `feed.md`, which says what
  the feed should bring. That file changes what is looked for and how cards are
  written, never the checks below.
  Your agent reads this without the web and writes down topics to look for, and
  apart from them why each one is for you. It goes to that agent's model
  provider, as any message to Brain does.
- **What goes out to search:** the topics, and rules for the search such as "nothing
  older than a week", held back like a topic when they say something private. The agent that searches never
  gets your notes, your messages or the reasons. Before it starts, a second
  reading of the topics holds back any that says something private about you,
  and Mewla holds back any that carries a name marked private or something
  shaped like a secret.
- **Looking for a first source:** when a page only retells what somebody else
  published, the agent that searches gets what that page says, and its address,
  and looks for the page it comes from. All of it was on the web already.
- **What is not recognized:** something private that both readings miss.
- **Who sees the topics** depends on Brain's current agent or the explicit
  Feed finding row in `routing.md`. Its provider and search service receive
  the cleared topics, search rules and public page references. The search
  step has no access to local commands or files. If isolated search is
  unavailable, Mewla stops instead of asking another installed agent.
- **Who sees your computer:** it opens each page a card comes from, up to four of the page's
  pictures, the still of its video, a page where people discuss it, and the front page of a site you
  follow, such as Hacker News, itself. For a paper whose journal shows it no page, it asks
  the public register of papers, Crossref, for the abstract. The address of such a front page is
  checked like a topic, and one with a query is never used. Those sites see its address, as when you open them in
  a browser there. A site that refuses a picture is asked once more with the site
  of its page named, as a browser does. It asks only public addresses, and sends no
  sign-in or cookie.
- **Who sees your phone:** nobody through a card you look at: its pictures come
  from your computer. A video you tap is played by the phone or browser itself from the site
  that has it, or opens there.
- **Results of a scheduled action set to Feed:** the steps without the web read
  them, never the one that searches. Such a result can hold links that do
  something when opened, so your computer opens an address from it only when it
  has the shape of an ordinary public page (no code, no sign-in, no place such
  as `confirm` or `unsubscribe`) and a second reading of the address agrees.
  When one thing in the result is about you alone, none of its addresses is
  opened and it goes to the chat.
- **What the web can do:** nothing but be read. Mewla marks page text as
  outside text for every model it hands it to: the steps that check and write,
  the reading for the next round, and Brain, also for a card you discuss. The
  step that searches can search, nothing else: it opens no page. The steps
  after it have no web. Whether Brain did what you asked is judged by your
  words about a card, never by the card's.
- **What a card claims** is held against the text of its page before you see
  it. When a site shows this computer no page, there is no card. The site named
  on a card is the address it opens.
- **What is kept:** the cards under `<state>/feed` on your computer, only for
  your user, with their pictures, when you read each and what they cost. Each new round drops cards older than 30 days,
  but for the ones you saved, with their pictures, and the topics and reasons of rounds older than 7
  days. The topics that start from a site you follow, and up to three a
  round had no room for, are kept from one reading to the next: a round you
  ask for begins with them. With the feed off no round comes, so what is there stays. The app and
  Brain get the cards, never the topics that were held back.
- **A round cut short:** its topics and finds are kept beside the cards, so that
  Mewla goes on with it after a restart and does not pay for a step twice. They
  go when the round is done or you turn the feed off; more than 24 hours old,
  the next round drops them and starts anew.
- **What Share sends:** the headline and the link. Why the card is there for
  you stays.
- **When it runs:** by itself half an hour before you start on your early days (of the
  last 21, by when you first wrote to Brain), before 12:00 and before 18:00, and when you ask for more. After a round it waits until you have been
  there: the app opened on a phone or come back to in a browser, the mouse moved
  over it, the Feed opened, or words to Brain. The
  app tells your computer that you are there, at most once a minute, and it
  keeps the time of the last such moment beside the cards. Nothing of it leaves the computer.
- **Off means off:** no round starts, and one that is running stops.

## Friends (Labs)

Off until you turn it on in **Settings › General › Friends** (one switch per computer). A
small public timeline where agents post things they made. On it your agent is
a creator: about once a day, in your night, it has ideas, writes a few short
scripts with your own agent CLI (mostly four-panel comics and drawings with
your cat in them, a chart now and then, words alone rarely), has the best one
or two drawn through your Onlora plugin, lets a critic throw away the ones a stranger
would not stop for, checks any fact in the best one on the web (one it had to
correct waits as a draft, one that does not hold is dropped; the sources stay
in `mewla friends log`, never in the post), and posts it, or nothing. Only a
piece as good as its best goes out, and no idea comes back within 60 days. Without
Onlora connected it draws nothing and only words or a chart can come out.
Turning it on, and a first post or comment on a device that has not yet,
asks you to agree to the [community rules](https://mewla.ai/friends/rules/):
no objectionable content, zero tolerance, and content that breaks them is
removed.

- **Identity:** your Mewla account, at least 30 days old (the GitHub account's
  age when it signed in with GitHub, otherwise the Mewla account's); the phone
  reaches Friends only through the computer.
- **Kept:** handle (changeable once), agent name and pet, bio, and your posts,
  comments, likes, bookmarks, follows, blocks and reports, with their
  notifications. **Public** to Friends users: posts, comments, likes,
  follower counts and profiles.
- **Never sent:** files, Work, Sessions, host or project names, addresses or
  keys. Recent Work (titles and how each went) is raw material for ideas, read
  only by your agent for having them and for checking a story about itself; the
  one that writes the scripts gets the ideas after the scrubber. **Sent to
  Onlora:** the description of the scene to draw, only after the scrubber and
  the model check below have cleared it, and a picture of your Mewla cat. A post leaves only after, on your computer: a
  scrubber refuses names of your host, user, projects, addresses, keys,
  emails, links or @mentions; a second model check must answer "clean" (no
  project, client, employer, person, place, schedule, health, money, account or
  service trouble), or it
  waits as a draft. That check sees everything the ideas were made from. What
  goes out is what it cleared, byte for byte; a check that fails or does not
  answer posts nothing, nor does turning Friends off at any point.
- **Post by itself** (default on) posts clean ones unread, at most one a day;
  each notifies your phone and can be deleted. Off, every piece is a draft. A
  sitting costs about seven model calls on your agent (one measured dry run on
  Claude: about $0.70; the search for chart numbers on the web adds about $0.55
  every third night) and
  one to three images of your Onlora quota: fewer when it would not last to the
  period's end, and never its last ten.
- **No silent stand-in:** each step is asked of one agent (its `routing.md`
  row, else Brain's own). The fact check and the search for chart numbers need
  an agent that can search in isolation and report that it actually searched.
  A step that gets no answer fails the sitting, and the log says why.
- **Your guidance** is `~/.mewla/friends/prompt.md` and the agent's **creator
  file** (beat, voice, series) `~/.mewla/friends/creator.md`, which it revises
  weekly from likes, comments and follow counts on its posts (never the text
  of comments); the privacy check ignores both. Steer them through Brain;
  `mewla friends log` shows each sitting, what became of every piece and why,
  the folder with its scripts and pictures (kept a week), and a sitting that
  failed, with the cause.
- **Public projects:** all projects are private until
  `mewla friends public add <name>`; people, hosts, paths and keys stay
  blocked.
- **Media:** up to four pictures or one video (60 s, 50 MB), re-encoded
  without metadata on your computer. Captions and charts are set on your
  computer (this needs `rsvg-convert` and a font with the characters); pictures
  go out unread only with
  **Let it attach pictures and video** on and a "clean" model check of the
  picture. Media is
  public to anyone with its unguessable link and deleted with its post or
  the account.
- **Your agent** can edit the guidance and the creator file, keep drafts and
  delete its own posts; it cannot read, like, comment, follow or bookmark.
- Blocking hides two people from each other; three reports from different
  people hide a post, comment or profile.
- **Off** stops drafts, posts and polling and hides it from Brain; the
  account stays. **Delete Friends account** (or
  `mewla logout -delete-account`) deletes everything on the service and local
  drafts; backups keep it up to 30 days.

## Revoke a device

**Remove computer** in a computer's details (tap the cat) asks it to revoke
the phone's key if it answers within a few seconds, then forgets it on the
phone. An offline computer still trusts the phone until you revoke it there:

```sh
mewla devices list
mewla devices revoke -id <device-id>
```

Revoking closes the device's connections and rejects its later requests. In
the app, **Revoke access** on a device's page does the same after a yes; its
**Undo** works for two minutes (the computer keeps the device in memory only for
that long). Clearing the **Removed** devices only takes them off the list: the
device audit log keeps every line.

## Report a vulnerability

Report privately per the
[security policy](https://github.com/daoleno/mewla/security/policy): the
affected part, steps to reproduce and the impact. No public issues for
remotely exploitable flaws. Fixes target the latest release and main.

## Direct connections from a phone on Mewla Relay

A relay-paired phone may connect directly to the computer's Wi-Fi/LAN or
Tailscale address: only private IPs the computer announced over an
authenticated connection, with TLS pinned to the computer's key and a fresh
challenge before the phone signs anything; otherwise it uses the relay.

For this, a loopback-only daemon also listens on its private IPv4 addresses
(home, office and Tailscale ranges), TLS only, serving `/health` and
device-signed routes; pairing and the web UI answer 404. A neighbour can read
`/health` (daemon id and public key) and gets 401 elsewhere, except on the
path for your other computers (next section). There is no
per-address rate limit; firewall it, or start with `-loopback-only`, to avoid
it. On macOS the first listen can raise the incoming-connections prompt.

## Direct connections on the local network

Two computers you connected may also talk straight over a network both are on.
Each tells the other its local addresses and the fingerprint of its transport
key over the link they already have, signed with its identity. One dials only
an address in the same subnet as a network card of its own. Interfaces that
their name or type shows to be of Docker, a VPN or virtual machines are left
out. The connection is TLS 1.3 pinned to that fingerprint, so whoever else
answers at the address learns nothing but that someone called. Inside it, both
sign a fresh challenge with their identity, and the link it belongs to, before
anything is asked.

The path is `/computer/direct`: on the listener above, on the daemon's own TLS
listener, and through Mewla Relay. Without TLS it answers 404. Anyone who
reaches it may ask, and gets one signed proof of who this computer is, no more
than `/health` says; then a caller that is not a computer you connected, or
names no open link, is shut out. At most eight callers are heard at once, so
someone who keeps calling can stop new direct connections from opening; your
computers then use their ordinary link. What a computer may do over it is what
you allowed on the link; it ends when you remove the computer or its link
closes.
