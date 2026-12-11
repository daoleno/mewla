# Troubleshooting

Start with the host check on the computer that runs Mewla:

```sh
mewla doctor
```

It checks the platform, the state directory, the listen port, your agent CLIs
and the network, and says what to fix. A check that gets no answer within a
few seconds (a program's first start after boot, a busy Mewla) says it did not
answer in time; run `mewla doctor` again rather than acting on it.

## What the app tells you

The state control next to **Brain** says how the computer is, and the tray
(tap it) says why and offers the fix:

| State control | What it means | What to do |
| --- | --- | --- |
| **Connecting…** | The app is reaching the computer. Messages you send wait and go when it connects | Wait |
| **Offline since 06:47** | The app can't reach the computer, and last heard from it at that time. The tray names the problem, such as **Relay unreachable**, or **It may be asleep** | **Try again** in the tray, or **Details** for the computer page. If it stays offline, see [The phone cannot connect](#the-phone-cannot-connect) |
| **Pair again** | This computer no longer trusts the phone | Tap it for the pairing sheet; run `mewla pair` on the computer and scan the new code |
| **Starting…** | Brain is starting | Wait |
| **Can't start** | Brain can't start; the tray says why | **Open terminal** answers the agent's own screen (a sign-in, a question); **Use …** moves Brain to the installed agent it names; **Switch executor** picks another. See [It paired, but no Sessions appear or agents fail to start](#it-paired-but-no-sessions-appear-or-agents-fail-to-start) |

On a pushed page, a dot on Back means the computer is connecting, offline or
must be paired again.

The computer page (tap the cat) lists what **Needs fixing**, each with its fix:
**Relay unreachable** › **Try again**, **Device not paired** › **Pair**,
**Claude is not installed** › **Switch**, **Chrome extension missing** ›
**Fix**, **Update required** › **Update**. A dot on the cat means this
computer must be paired again or needs a required update, or another computer
has requests waiting for you.

## Reading the daemon's terminal output

After the startup summary (version, listen address, data directory, pairing
addresses), the daemon prints one line for each thing worth knowing: it started
or stopped, a Session or Work began or ended, remote access connected or
dropped, and every problem with its cause. On a terminal a line looks like this:

```text
17:24:43 WARN  brain      reconciliation failed  work=w-91c2  err="the program in this Session has ended: rw-1a2b… (and 14 more like it)"
```

The columns are the time, the level (`INFO`, `WARN`, `ERROR`; `DEBUG` only when
asked for), the part of the daemon (`brain`, `server`, `watcher`, `screen`, …),
a plain message, and `key=value` pairs. The keys are few and the same
everywhere: `session=`, `work=`, `computer=` and `err=` (the real cause), plus
a few specific ones such as `device=` or `addr=`, so you can paste a line into
an issue or hand it to an agent. A line that repeats within half a minute is
printed once and then as `… ×N`. Tokens, keys and pairing links never appear
in it.

When the output is not a terminal (a pipe, a service's journal), or when you
set `MEWLA_LOG_FORMAT=json`, each line is one JSON object with `time`, `level`,
`component`, `msg` and the same keys. `NO_COLOR=1` turns the colors off.

To also see the routine detail (clients connecting, stats refreshes, per-tick
probes, skipped pushes), set the level to debug:

```sh
MEWLA_LOG_LEVEL=debug mewla
```

(`MEWLA_LOG_VERBOSE=1` still means the same. `warn` or `error` make it
quieter.)

Every line the daemon logs is also appended to `~/.mewla/logs/daemon.log`
(under `--state-dir` when you set one), as plain text with the date and no
color (JSON when `MEWLA_LOG_FORMAT=json`), so it is still there after the
terminal is closed or the daemon restarts as a login service. The file rotates
at 10 MB into `daemon.log.1`, keeping at most two files. Startup details and
pairing links go only to the terminal, never to the file.

```sh
tail -n 50 ~/.mewla/logs/daemon.log
```

### When the phone's screen stops updating

The app reports a few moments only it can see as one line each in the daemon
log: `client diagnostic device=<id> event=<name> ...`. `link_drop` is an info
line, one per reconnect: why the last connection ended, how long the phone was
without one (`down`), the attempts in between and, when the app was away,
`since_back` (from the app back in front to connected). The other routine ones
(`link_move`, `chat_slow`, `ws_closed`) are debug lines, so start the daemon
with `MEWLA_LOG_LEVEL=debug` before reproducing a stuck screen; the others are
warnings. `stream_gap` means a live
conversation skipped a revision and resubscribed, `snapshot_wait` means no
snapshot came back within 8 seconds of subscribing, `send_unsettled` means a
send was not confirmed, and `pending_unreconciled` means a confirmed send
still had no row 45 seconds later. A connection that dropped without a clean
close is logged as `client connection lost ... device=<id> cause=<who>` (a debug
line when the phone closed it, a warning for the other causes), and so is any
connection that was sent more than 1 MiB, even when it ended cleanly.
On Mewla Relay, `resolve=` is the measured dial through the relay and
`socket=` the WebSocket's own handshake. Since the app hands the measured dial
to the socket, `socket` is about one round trip; an app whose `socket` is as
long as its `resolve` still dials twice and needs the new build. `last=This_phone_could_not_reach_Mewla_Relay`
means no dial got through (no network, or Android holding the app's network
while it was in the background); only `last=The_computer_is_not_on_Mewla_Relay`
means the relay answered without the computer behind it.
A phone that waits long after a daemon restart (`why=restarting`) has two
lines to read: `runtime stopped took=... owners=...` says which part of the old
daemon held the stop, and `listening after=... stages=...` with `Brain store
opened stages=...` says where the new one spent its start.
The cause says which end hung up:

- `peer-closed`: the phone, or something between it and the daemon (a tunnel,
  the phone's operating system closing the app's sockets), closed the
  connection without a goodbye. When the daemon had a write queued and the
  write failed first (broken pipe, connection reset), the line also carries
  `writeErr=` with that error: the phone was already gone.
- `client-silent`: the phone did not answer the daemon's pings for 60 seconds,
  as when the app is frozen in the background.
- `daemon-closed(...)`: the daemon ended it, and the brackets say why (a ping
  that could not be sent, or a client that fell too far behind).

The rest of the line shows the link: bytes sent, bytes still queued, the last
send's size, age and duration, and how many pings the phone answered
(`pongs=answered/sent`) and when. `types=` names the message types that filled
the link, heaviest first, as `type:bytes/count`; `other` is the rest, and the
byte counts are before compression (`deflate=true` says the phone offered
compression, so JSON text is smaller on the wire). A phone's own report of how its socket ended
is `event=ws_closed`; it carries the platform's error text (`error=`) and the
last frame it received (`lastFrame=type/size`). To check a stuck screen
afterwards:

```sh
grep -E 'client diagnostic|client connection lost' ~/.mewla/logs/daemon.log | tail -n 30
```

A device id is in `mewla devices list`. Each event is reported at most once
every 10 seconds per device.

When a phone or browser is turned away with `401` (or `404` on the cat's
files), the daemon says why in one line,
`auth refused a request method=<m> path=<p> purpose=<p> reason=<why> device=<id> addr=<addr>`,
at most once every 30 seconds per reason and device (the line says how many
more were held back). The reasons are `malformed-header`, `wrong-daemon`,
`clock-skew` (the phone's clock is more than 5 minutes from the computer's;
the line says by how much), `replay` (the same signed request arrived twice;
the line says how long after the first, which separates a request resent after
a lost response from a captured one), `unknown-device` (revoked or never
paired), `wrong-purpose` and `bad-signature`. The signature, nonce and
Authorization header are never logged.

## The app froze or closed

On Android, if the app stops responding for 10 seconds while it is open, it
reopens itself and reconnects; after a few reopens in a row it stays as it is
instead of looping. On the next start a sheet shows what happened, such as
**Stopped responding** or a crash, with **Copy** for the full report, and the
computer's log gets a one-line summary. Include the copied report when you
[open an issue](https://github.com/daoleno/mewla/issues).

## The daemon will not start

- **`mewla: command not found`**: the install directory is not on `PATH`. Open a
  new terminal, or run the `export PATH=...` line the installer printed.
- **Address already in use**: another process holds `127.0.0.1:9876`. Stop it,
  or choose another address with `-addr`.
- **State directory locked**: another `mewla` already uses the same state
  directory, perhaps as a service from `mewla boot install`. Check with
  `mewla boot status`. Only one daemon can own a state directory.
- **Permission errors on `~/.mewla`**: the state directory must belong to your
  user. Do not run `mewla` as root.

## The phone cannot connect

1. On the phone, open `/health` at the exact address you pair with, for example
   `https://mewla.example.com/health`. If it does not load, the problem is the
   network, not Mewla.
2. On the same Wi-Fi, check the computer's firewall and whether the network
   isolates clients from each other. Start with `mewla --lan`; `mewla address list`
   shows the Wi-Fi/LAN address the phone should reach.
3. Behind a tunnel or proxy, forward the whole origin with WebSocket upgrades,
   not only `/ws`. Path prefixes are not supported.
4. Generate a fresh code with `mewla pair` (or `mewla pair <address>` for one
   particular address); codes expire after 15 minutes and work once. Scan it
   from the computer page's **Pair a computer** (tap the cat).
5. With a custom `-state-dir`, pass the same value to `mewla` and `mewla pair`.

A computer paired through Mewla Relay that the computer page calls **<name>
isn't online** is not connected to the relay: it is off, asleep, crashed or not
running `mewla`. The relay then closes the phone's connection at once, which a
phone reports as an SSL or TLS error; the card shows that error under its
advice, but no certificate or proxy is at fault. Wake or start the computer,
then run `mewla doctor` there: its remote access line says whether it is
connected to the relay and, if not, why (also in `~/.mewla/logs/daemon.log` as
`remote access offline`). If the computer is running and connected, the
phone's network may be blocking the relay: try another network.

## It paired, but no Sessions appear or agents fail to start

- Install at least one agent CLI on the computer, as the same user that runs
  `mewla`. One is enough. Until then the state control reads **Can't start**,
  and the tray says so (`mewla deps` installs one on Linux and macOS). Brain
  starts by itself once it is done; no restart needed.
- `mewla doctor` also asks the running Mewla and warns when an agent is on your
  terminal's PATH but not on Mewla's, or the other way round (Brain uses the
  running Mewla's view, not the terminal's). `mewla doctor` looks for agents where Mewla
  does: on PATH, then `~/.local/bin` and the other native-installer folders.
  On Linux and macOS Mewla also adds the directories your login shell puts on
  `PATH` (nvm, fnm, volta, bun, an npm prefix, mise or asdf set up in
  `~/.profile`, `~/.bashrc` or `~/.zshrc`), so an agent installed that way is
  found when Mewla starts at login too.
- If the tray says Brain's session "is open but not ready", it quotes what the
  agent shows: often its own sign-in or a first-run question. Answer it in
  Brain's terminal (**Open terminal** on the notice, or ⋯ › **Open
  terminal**), and Brain continues.
- If you have `~/.mewla/executors.toml`, check its commands; a typo there makes
  launches fail. Restart `mewla` after editing it.

## Chat is empty

Chat comes from the agent's own history files. A brand-new Session shows
little until the agent writes its first messages. Plain shells and other
commands have Terminal only. When Brain's chat reads **Chat isn't available**
for its agent, or **Couldn't load the chat**, **Open terminal** shows the same
Session as a terminal; **Try again** reloads the chat.

## The terminal is unavailable

The release APK includes the native terminal. If you built the app yourself,
build the native terminal library first: `bun run native:build` for Android,
`bun run native:build:ios` for iOS.

## A Worker shows "unknown"

`unknown` means Mewla has no reliable evidence about the Worker's current turn.
It does not mean the agent stopped. Open the Session to see what it is doing;
Brain decides what to do with its Work.

## No push notifications

- Allow notifications for Mewla in the phone's settings.
- You are not notified about the Session you are looking at.
- Each push is a single attempt; a missed one does not come back. The state is
  in the app when you open it.
- The daemon logs a failed or undelivered push (`a device did not get the notification`). Run it
  with `MEWLA_LOG_LEVEL=debug` to see skipped ones too.
- Remote push on iOS is not yet available in official builds.
- A fork's own build needs its own Expo project and Firebase app; see
  [Notifications](notifications.md).

## An extension says "Not yet available"

That service's sign-in needs Mewla's own registration with the provider, which
has not shipped yet. See [Extensions](extensions.md).

## Slack stopped working

Slack runs through Mewla's own Slack app, and Mewla's account service renews
its sign-in. There is nothing to change in Slack's app settings (its token
rotation is Mewla's and stays on). Update Mewla on the computer (**Update now**
in Brain's Chat, **Update** on the computer page, or `mewla update`), then
choose **Reconnect** on Slack in Extensions if it still says so.

## A newer Mewla does not install

Brain's Chat says what an update waits for: a permission question, a message
to Brain, a Screen view or an agent using the screen holds it as long as it
lasts, a model reply at most an hour. **Update now** installs it at once. Mewla
0.4.14 and older install only once no Worker is running, and Mewla for Mac
0.4.39 and older only when the app quits: tap **Update now** in Brain's Chat or
**Update** on the computer page, or run `mewla update`, once. A version that
did not start is not tried again; the computer page says **Mewla X did not
start; still on Y**.

When nothing says it waits, the daemon's log (`~/.mewla/logs/daemon.log`) has
one line from its start: `update: updates …` or `update: off:` with the reason.

## Codex or Claude fail outside Mewla while the daemon is stopped

Mewla points both CLIs at its local gateway, which only runs with the daemon.
Start `mewla`, or remove the gateway settings as described in
[Model Providers](executors.md#model-providers).

## macOS blocks the binary

Confirm it came from an official Mewla release, then run
`xattr -d com.apple.quarantine "$(command -v mewla)"`.
