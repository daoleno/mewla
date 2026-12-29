# Install and update

Reference for every install path that [Get started](get-started.md) does not
take, plus updates, starting at login, the apps and uninstalling.

## Supported platforms

| Host | Download | Status |
| --- | --- | --- |
| Apple Silicon Mac, the app | `Mewla-macos-arm64.dmg` ([Mewla for Mac](mac-app.md)) | Supported |
| Apple Silicon Mac, the CLI | `mewla-darwin-arm64.tar.gz` | Supported |
| Linux `amd64` / `arm64`, and WSL2 | `mewla-linux-amd64.tar.gz` / `mewla-linux-arm64.tar.gz` | Supported |
| Windows 10 (1809 or later) and 11, x64 | `mewla-windows-amd64.zip` | Beta |
| Intel Mac, Windows on ARM | None | Not supported |

You also need one agent CLI on `PATH`, signed in: `claude`, `codex`, `grok`,
`pi`, `agy` (Antigravity) or `opencode` (OpenCode 2). `mewla doctor` checks.

## Installer options

`install.sh` (macOS, Linux, WSL2) installs the newest stable release into a
user-owned directory on your `PATH` (or `~/.local/bin`) without `sudo`, after
checking it against `SHA256SUMS`. If `mewla` is already installed, it runs
`mewla update` instead, unless you pass a version or directory. When GitHub
stalls (under 100 KB/s for 20 s), it takes the archive from a mirror listed in
[mewla.ai/get/mirrors.txt](https://mewla.ai/get/mirrors.txt) (none today), still
checked against GitHub's `SHA256SUMS`, or keeps downloading from GitHub with a
progress bar.

| Flag | Variable | Effect |
| --- | --- | --- |
| `--version <tag>` | `MEWLA_VERSION=v0.5.42` | Install this release tag, beta included |
| `--install-dir DIR` | `MEWLA_INSTALL_DIR` | Install into this user-owned directory |
| `--no-path-update` | `MEWLA_NO_PATH_UPDATE=1` | Do not edit your shell profile |
| `--no-telemetry` | `MEWLA_NO_TELEMETRY=1` | Turn [usage counts](security-and-privacy.md#usage-counts) off before Mewla first starts |
| `--remote` | `MEWLA_SETUP_REMOTE=1` | Then run [`mewla setup remote`](#set-up-a-computer-over-ssh) |
| `--dry-run` | `MEWLA_DRY_RUN=1` | Print the plan; change nothing |

```sh
curl -fsSL https://mewla.ai/install.sh | sh -s -- --install-dir "$HOME/bin"
```

Its last line is the command that starts Mewla: `mewla`, or its full path
until a new terminal picks up your `PATH`.

## Windows

In PowerShell (Windows PowerShell or PowerShell 7), as yourself, not as
Administrator:

```powershell
irm https://mewla.ai/install.ps1 | iex
```

It installs `mewla.exe` into `%LOCALAPPDATA%\Programs\Mewla`, adds that folder
to your user `PATH`, and runs [`mewla boot install`](#keep-it-running), so
Mewla starts now and at each login. Nothing needs administrator rights.
Running it again installs over the existing copy; if the new copy fails, the
old one is put back.

Options are environment variables set first, such as
`$env:MEWLA_NO_START = '1'; irm https://mewla.ai/install.ps1 | iex`:

| Variable | Effect |
| --- | --- |
| `MEWLA_VERSION=vX.Y.Z` | Install this release (`-beta.N` too) |
| `MEWLA_INSTALL_DIR=<path>` | Install into this folder (not a system folder) |
| `MEWLA_NO_PATH_UPDATE=1` | Do not change your user `PATH` |
| `MEWLA_NO_START=1` | Do not start Mewla or register it at login |
| `MEWLA_NO_TELEMETRY=1` | Turn usage counts off |
| `MEWLA_DRY_RUN=1` | Print the plan; change nothing |
| `MEWLA_INSTALL_FROM=<folder>` | Use the zip and `SHA256SUMS` from this folder |

Install an agent with its own installer, then run it once in a new PowerShell
window to sign in:

- Claude Code: `irm https://claude.ai/install.ps1 | iex`. Mewla finds
  `claude.exe` in `%USERPROFILE%\.local\bin` even though that folder is not on
  your `PATH`.
- Codex: `powershell -ExecutionPolicy ByPass -c "irm https://chatgpt.com/codex/install.ps1 | iex"`

An agent's first-run questions (sign-in, trusting a folder) show as a card in
the Session's Chat. Each new Session gets your current environment, including
`PATH` changes made after Mewla started. Shell Sessions run PowerShell 7
(`pwsh`) when installed. Agents installed with npm work; another `.cmd` or
`.bat` launcher cannot take an argument containing `%` or `"`.

Windows is in beta.
[Tell us how it went](https://github.com/daoleno/mewla/issues/new?title=Windows%3A%20&body=Windows%20version%3A%0A%0Amewla%20version%3A%0A%0Amewla%20doctor%3A%0A%0AWhat%20happened%3A%0A),
with your Windows version and the output of `mewla version` and `mewla doctor`.

## Manual download

Download your archive and `SHA256SUMS` from
[GitHub Releases](https://github.com/daoleno/mewla/releases), then:

```sh
# Linux (mewla-linux-arm64.tar.gz on ARM)
grep 'mewla-linux-amd64.tar.gz$' SHA256SUMS | sha256sum -c -
tar -xzf mewla-linux-amd64.tar.gz

# macOS
grep 'mewla-darwin-arm64.tar.gz$' SHA256SUMS | shasum -a 256 -c -
tar -xzf mewla-darwin-arm64.tar.gz

mkdir -p ~/.local/bin
install -m 755 mewla ~/.local/bin/mewla
~/.local/bin/mewla doctor
```

If macOS blocks the binary, confirm it came from an official release, then run
`xattr -d com.apple.quarantine ~/.local/bin/mewla`.

On Windows, compare this with the zip's line in `SHA256SUMS`, then unpack
`mewla.exe` into a folder on your `PATH`:

```powershell
(Get-FileHash mewla-windows-amd64.zip -Algorithm SHA256).Hash.ToLower()
```

## Set up a computer over SSH

For a Linux box or Mac you reach only through a terminal:

```sh
curl -fsSL https://mewla.ai/install.sh | sh -s -- --remote
```

After installing it runs `mewla setup remote` (also runnable on its own):

1. **Sign in:** it prints an address and a code; open the address on your
   phone, enter the code and sign in. No port is opened.
2. **Run in the background:** it installs the [service](#keep-it-running).
   Without a service manager (a container), it starts Mewla detached and says
   it will not survive a restart.
3. **Pair:** it shows a QR code and a link to paste into the app, and waits up
   to 15 minutes for the phone.

If no agent CLI is signed in there yet, it ends by naming `mewla deps`. Running
it again skips finished steps.

| Flag | Effect |
| --- | --- |
| `-lan` | Skip sign-in; pair over the local network (the app encrypts; trusted networks only) |
| `-address https://…` | Pair through an address you set up yourself |
| `-name <word>` | Word for this computer's address |
| `-no-wait` | Print the code and return |

## Check the host

```sh
mewla doctor          # platform, state directory, port, agent CLIs
mewla doctor --json
```

It exits nonzero, and says why, when the host is not ready. `mewla setup`
writes an [executor configuration](executors.md#executorstoml).

## Update

```sh
mewla update --check  # is there a newer release?
mewla update          # verify and install it
```

`mewla update` installs the newest stable release (pin a beta with
`MEWLA_VERSION`) after checking its signed manifest and checksum, then restarts
the running Mewla onto it. Sessions and agents keep running. A Mewla you
started in a terminal restarts in that terminal. An interrupted download
continues where it stopped.

If the running Mewla is older than the installed binary, the next `mewla`
command restarts it; `mewla restart` does so any time.

### Automatic updates

Release builds on Linux, Windows and the macOS CLI check every hour and install
a new stable release by themselves. [Mewla for Mac](mac-app.md#updates) updates
as a whole app. Betas and builds from source do not update themselves, and
`MEWLA_NO_AUTOUPDATE=1` turns it off. Mewla also keeps
[Codex up to date](executors.md#kept-up-to-date).

An update waits for a moment that cuts nothing: no permission question
waiting, no message being typed to Brain, no Screen view open, no agent using
the screen, and no model reply in progress (that one at most an hour). While it
waits, Brain's Chat says why, with **Update now**. When an update exists, the
cat carries a small dot and the computer page shows **Update**. **Needs
fixing → Update required** means the app and the computer no longer fit
together.

If the new version does not answer its health check, the old one is restored
and that version is not tried again. The previous binary stays as `mewla.prev`.

After an update, Brain's Chat shows **Updated to X · What's new**.

When a release needs a new session host, Mewla restarts it the first time that
ends nothing. Until then Brain's Chat shows **Restart terminals to finish
updating**; **Restart** does it now.

## Keep it running

```sh
mewla boot install          # start at login: systemd user service, LaunchAgent or logon task
mewla boot install -lan     # the same, listening on the local network
mewla boot install -dry-run # print it without installing
mewla boot status
mewla boot uninstall
```

The first `mewla` offers this; the Windows installer does it itself. It
refuses to run as root or on a state directory another Mewla uses. Restarting
the service never stops your Sessions.

- **Linux:** a systemd user service that restarts 5 seconds after any failure.
  To start before you log in, run `loginctl enable-linger`. Mewla keeps its
  unit up to date; put your own settings in a drop-in
  (`systemctl --user edit mewla`). Without systemd user services (many
  containers and WSL setups), Mewla keeps running in the terminal.
- **macOS:** a LaunchAgent that starts at login, in the session that owns the
  screen. After a reboot, log in once. Log: `~/.mewla/logs/launchd.log`. It runs
  a copy in `~/Applications/Mewla.app`, signed with an identity created on
  this Mac, so Screen Recording and Accessibility stay granted across updates.
- **Windows:** a Task Scheduler task for your user, "Mewla (your user name)",
  with no window and no administrator rights. If another user's Mewla holds
  port 9876, yours takes the next free port and `mewla boot install` prints it.
  Log: `logs\daemon.log` in the state directory.

## Defaults

| Setting | Value |
| --- | --- |
| Listen address | `127.0.0.1:9876` (`mewla --lan`: `0.0.0.0:9876`) |
| State directory | `~/.mewla` (Windows: `%USERPROFILE%\.mewla`) |
| Executor configuration | `~/.mewla/executors.toml` (optional) |
| Brain workspace | `~/.mewla/brain` |

For another state directory, pass the same `-state-dir` to every command.

## Install the app

An older Mewla app shows **Mewla moved to a new app** with **Get it**: install
the new app, pair it once, then remove the old one.

### Android

Install from the [Google Play beta](https://mewla.ai/get/android/). Updates
come through Play: when one exists, the cat carries a dot and **Settings**
shows **Update available**; **Update** downloads it, then **Restart to update**
installs it.

Without Play, download `mewla-android-arm64-v<version>.apk` and `SHA256SUMS`
from [GitHub Releases](https://github.com/daoleno/mewla/releases) and verify:

```sh
sha256sum -c SHA256SUMS --ignore-missing
```

It runs on 64-bit ARM phones only. Android asks you to allow installs from your
browser or file manager. The signing certificate's SHA-256 fingerprint:

```text
C2:FC:5B:09:B3:86:92:EE:70:59:71:1F:E7:ED:B8:79:
4C:E3:65:FE:1C:7A:06:AB:95:4E:5D:D1:BD:CD:A4:FD
```

The APK checks for a new release at launch and when you return to it. When one
exists, the cat carries a dot and **Settings** shows **Update**: Mewla
downloads the APK, checks it against the signed release manifest, and opens
Android's installer for you to confirm. The first time, allow Mewla to install
apps (**Allow app installs → Continue**).

The Play build leaves out [Phone use](phone.md) and some kinds of
[phone data](extensions.md#phone). To get them, install the APK of the same or a
newer version over the Play build: both carry the same signature, so your pairing
and drafts stay. Then turn off Play's own updates for Mewla, or Play may put its
version back when it has a newer one: in Google Play, open Mewla's page, then
**⋮ › Enable auto update** off.

### iOS

Install [Mewla from the App Store](https://apps.apple.com/app/mewla/id6846463285).

For the newest build, or where your country's store does not have it, open the
[TestFlight link](https://testflight.apple.com/join/mG4MkEp3) on your iPhone,
install TestFlight if asked, then tap **Accept** and **Install**
**Mewla**. When a newer build is in TestFlight, **Settings** shows
**Update available**, and **Update** opens TestFlight.

#### Build the iOS app from source

On an Apple Silicon Mac with full Xcode, an iOS Simulator runtime or a signed
device target (a physical iPhone needs an Apple development team) and
xcodegen:

```sh
git clone https://github.com/daoleno/mewla.git && cd mewla
./scripts/build-libghostty-ios.sh     # the pinned terminal library
./scripts/verify-libghostty-ios.sh
client/scripts/fetch-nsh.sh --ios     # NSH and its iOS framework
client/scripts/ios-project.sh         # generates client/ios/Mewla.xcodeproj
open client/ios/Mewla.xcodeproj
```

Build and run the Mewla scheme.

### Web UI

The daemon serves the app to a browser too; see
[In a browser](connect-and-pair.md#in-a-browser).

## Build the daemon from source

With the Go version in `daemon/go.mod` and Bun, from the repository root:

```sh
bun install
bun run web:build      # optional: without it the daemon serves a placeholder web UI
bun run daemon:build   # writes bin/mewla
./bin/mewla doctor
```

## Uninstall

macOS and Linux:

1. `mewla boot uninstall`, if you installed the service, and stop `mewla`. This
   gives Codex and Claude Code back their own settings and, on macOS, removes
   `~/Applications/Mewla.app`. To also remove the macOS signing identity, run
   `security delete-keychain ~/Library/Keychains/mewla-signing.keychain-db` and
   `rm -r ~/Library/Application\ Support/Mewla/signing`, then remove **Mewla**
   from **Screen & System Audio Recording** and **Accessibility** in **System
   Settings → Privacy & Security**.
2. Delete the binary (`command -v mewla` shows where).
3. Optionally delete `~/.mewla`: identity, paired devices, Work and Brain data.
   Deleting it unpairs every device.

Windows:

1. `mewla boot uninstall`: stops Mewla, removes the task and gives Codex and
   Claude Code back their own settings. Sessions keep running until you sign
   out, and `mewla.exe` cannot be deleted until then.
2. After signing out, delete `%LOCALAPPDATA%\Programs\Mewla` and remove it from
   your user `PATH`.
3. Optionally delete `%USERPROFILE%\.mewla`.

The Mac app: see [Mewla for Mac](mac-app.md#remove-it).
