# Troubleshooting

Find your symptom and follow its fix. Start with the host check on the
computer that runs Mewla:

```sh
mewla doctor
```

It checks the platform, state directory, listen port, agent CLIs and network,
and says what to fix. If a check says it did not answer in time, run it again
before acting on it.

## What the app tells you

The state control next to **Brain** shows the computer's state; tap it for the
tray, which says why and offers the fix.

| State control | Fix |
| --- | --- |
| **Connecting…** | Wait. Messages you send go when it connects |
| **Offline since 06:47** | **Try again** in the tray, or **Details**. If it stays offline, see [The phone cannot connect](#the-phone-cannot-connect) |
| **Pair again** | The computer no longer trusts this phone. Run `mewla pair` on it and scan the new code |
| **Starting…** | Wait |
| **Can't start** | **Open terminal** to answer the agent's own screen (sign-in, question), **Use …** for the installed agent it names, or **Switch executor**. See [It paired, but no Sessions appear or agents fail to start](#it-paired-but-no-sessions-appear-or-agents-fail-to-start) |

The computer page (tap the cat) lists what **Needs fixing**, each with its
button: **Relay unreachable** › **Try again**, **Device not paired** ›
**Pair**, **Claude is not installed** › **Switch**, what agents may use and
is off ("Screen recording, Accessibility and Chrome off") › **Open**, which
opens **Settings › Permissions** at it, **Update required** › **Update**.

## The daemon will not start

- **`mewla: command not found`**: open a new terminal, or run the
  `export PATH=...` line the installer printed.
- **Address already in use**: another process holds `127.0.0.1:9876`. Stop it,
  or start with `-addr host:port`.
- **State directory locked**: another `mewla` uses it, perhaps the login
  service (`mewla boot status`). One daemon per state directory.
- **Permission errors on `~/.mewla`**: the directory must belong to your user.
  Do not run `mewla` as root.

## The phone cannot connect

1. On the phone, open `/health` at the address you pair with, such as
   `https://mewla.example.com/health`. If it does not load, fix the network
   first.
2. On the same Wi-Fi: start with `mewla --lan`, check the computer's firewall
   and whether the network isolates clients. `mewla address list` shows the
   address the phone should reach.
3. Behind a tunnel or proxy: forward the whole origin with WebSocket upgrades,
   not only `/ws`. Path prefixes are not supported.
4. Make a fresh code with `mewla pair` (or `mewla pair <address>`); codes
   expire after 15 minutes and work once. Scan it from **Pair** beside
   **Computers** on the computer page.
5. With a custom `-state-dir`, pass the same one to `mewla` and `mewla pair`.

**"… isn't online" on Mewla Relay** (often shown with an SSL or TLS
error, which is not a certificate problem): the computer is off, asleep or not
running `mewla`. Wake or start it, then run `mewla doctor` there; its remote
access line says whether it reached the relay and why not. If it is connected
and the phone still fails, try another network on the phone.

**Refused with `401`**: the daemon log has
`auth refused a request ... reason=<why>`. For `clock-skew`, the phone's clock
is more than 5 minutes off the computer's: fix the clock. For
`unknown-device`, the device was revoked or never paired: pair again.

## It paired, but no Sessions appear or agents fail to start

- Install at least one agent CLI on the computer, as the user that runs
  `mewla`. `mewla deps` installs one on Linux and macOS. Brain starts by
  itself once one is there.
- Run `mewla doctor`: it warns when an agent is on your terminal's `PATH` but
  not on the running Mewla's, or the reverse. Mewla looks on `PATH`, in
  `~/.local/bin` and native-installer folders, and (Linux, macOS) in the
  `PATH` your login shell sets for nvm, fnm, volta, bun, npm, mise or asdf.
- If the tray says Brain's session "is open but not ready", the agent is
  showing a sign-in or first-run question. Answer it with **Open terminal**.
- An agent starts through your login shell (`zsh -i -l`, say), so a question
  your shell's startup files ask comes first. Mewla turns Oh My Zsh's update
  check off for agent launches (`DISABLE_AUTO_UPDATE=true`, unless you set
  it). It answers zsh's new-user wizard and Oh My Zsh's update question with
  the key that changes nothing. Any other question stops the launch, and the
  error quotes the line your shell showed: make that startup file quiet when
  nobody is at the terminal.
- If you have `~/.mewla/executors.toml`, check its commands for typos, then
  restart `mewla`.

## Chat is empty

Chat comes from the agent's own history files, so a new Session shows little
until the agent writes. Plain shells have Terminal only. For **Chat isn't
available** or **Couldn't load the chat**, use **Open terminal**, or **Try
again**.

## The terminal is unavailable

Official builds include it. If you built the app yourself, build the terminal
library first: `bun run native:build` (Android) or `bun run native:build:ios`
(iOS).

## A Worker shows "unknown"

Mewla has no reliable evidence about its current turn; the agent may still be
working. Open the Session to see.

## The app froze or closed

On Android, an app that stops responding for 10 seconds reopens itself and
reconnects (it stops after a few reopens in a row). On the next start a sheet
shows what happened; **Copy** the report and include it when you
[open an issue](https://github.com/daoleno/mewla/issues).

## The phone's screen stops updating

Restart the daemon with `MEWLA_LOG_LEVEL=debug`, reproduce, then:

```sh
grep -E 'client diagnostic|client connection lost' ~/.mewla/logs/daemon.log | tail -n 30
```

`cause=` on a lost connection says which end hung up: `peer-closed` (the
phone, its OS or a tunnel closed it), `client-silent` (no answer to pings for
60 seconds, such as a frozen background app) or `daemon-closed(...)` (the
daemon ended it, with why). Device ids are in `mewla devices list`. Attach
these lines to an issue.

## No push notifications

- Allow notifications for Mewla in the phone's settings.
- You are not notified about the Session you are looking at.
- A missed push does not come back; open the app for the current state.
- The daemon logs failed pushes (`a device did not get the notification`);
  with `MEWLA_LOG_LEVEL=debug` it logs skipped ones too.
- A fork's own build needs its own Expo project and Firebase app; see
  [Notifications](notifications.md).

## An extension says "Not yet available"

Its sign-in needs Mewla's registration with that provider, which has not
shipped yet. See [Extensions](extensions.md).

## An extension fails with "private network endpoints are not supported"

Mewla connects services only at public addresses, and your network resolved the
service's name to a private one (a local DNS override, a VPN or a split-horizon
resolver). Let the name resolve publicly on this computer. Proxy apps in fake-IP
mode (Surge, Clash, sing-box) are fine: their `198.18.0.0/15` answers are
allowed for names.

## Slack stopped working

Update Mewla on the computer (**Update now** in Brain's Chat, **Update** on
the computer page, or `mewla update`), then **Reconnect** Slack in Extensions
if it still asks. Do not change Slack's app settings.

## A newer Mewla does not install

Brain's Chat says what the update waits for (a permission question, a message
to Brain, a Screen view or an agent on the screen; a model reply at most an
hour). **Update now** installs it at once. A version that failed to start is
not retried: the computer page says **Mewla X did not start; still on Y** until
a newer version than X installs. If
nothing says why, the log has one line from startup, `update: updates …` or
`update: off:` with the reason.

## Codex or Claude fail outside Mewla while the daemon is stopped

Mewla points both CLIs at its local gateway, which runs only with the daemon.
Start `mewla`, or remove the gateway settings as in
[Model Providers](executors.md#model-providers).

## A program gets 403 `gateway_token_invalid` from the gateway

The gateway answers only requests with this computer's gateway token. Codex and
Claude Code get it from the configs Mewla writes: restart one that started
before the token was made or rotated. For a program you pointed at
`127.0.0.1:3425` yourself, send the header `mewla providers gateway-token`
prints. The daemon log names each refused process
(`gateway refused a request without its token`).

## macOS blocks the binary

Confirm it came from an official Mewla release, then run
`xattr -d com.apple.quarantine "$(command -v mewla)"`.

## Reading the daemon's terminal output

Each line is time, level (`INFO`, `WARN`, `ERROR`, `DEBUG`), component
(`brain`, `server`, `screen`, …), message and `key=value` pairs such as
`session=`, `work=`, `computer=` and `err=` (the cause):

```text
17:24:43 WARN  brain      reconciliation failed  work=w-91c2  err="the program in this Session has ended"
```

Lines repeated within 30 seconds print once, then as `… ×N`. Tokens, keys and
pairing links never appear.

- More detail: `MEWLA_LOG_LEVEL=debug mewla` (`warn` or `error` for less).
- JSON lines: `MEWLA_LOG_FORMAT=json` (automatic when output is not a
  terminal). `NO_COLOR=1` turns colors off.
- The same lines go to `~/.mewla/logs/daemon.log` (under `--state-dir` if
  set), rotated at 10 MB into `daemon.log.1`. Startup details and pairing
  links go only to the terminal.

```sh
tail -n 50 ~/.mewla/logs/daemon.log
```
