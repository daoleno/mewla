# Codex remote control on Linux or a headless server

OpenAI's [remote connections](https://learn.chatgpt.com/docs/remote-connections)
guide says remote access "supports hosts running the ChatGPT desktop app on
macOS and Windows", and that you "can't set it up from the Codex CLI or IDE
extension". A Linux machine joins only as an SSH host behind such a desktop.
The CLI reference also lists an experimental `codex remote-control`, but
neither page says which systems it supports
([openai/codex#35928](https://github.com/openai/codex/issues/35928)).

Mewla runs the Codex CLI itself, in a real terminal on your Linux machine, with
no desktop app and no screen. Your phone starts and drives it, and gets a push
when Codex needs you.

## What you need

- A Linux machine, `amd64` or `arm64` (a server, a home box, a VM or WSL2)
  that you reach over SSH or sit at.
- Codex installed there, or let Mewla install it.
- An iPhone or an arm64 Android phone.

## 1. Install Mewla over SSH

In your SSH session:

```sh
curl -fsSL https://mewla.ai/install.sh | sh -s -- --remote
```

After installing it runs `mewla setup remote`:

1. **Sign in:** it prints an address and a code. Open the address on your
   phone and sign in with Google, Apple, GitHub or email. The machine gets an
   HTTPS address that works from any network without opening a port.
2. **Run in the background:** it installs a systemd user service that
   restarts after any failure. Without a service manager (a container), it
   starts Mewla detached and says it will not survive a restart.
3. **Pair:** it shows a QR code and a link to paste into the app, and waits
   up to 15 minutes. Install the app (iPhone from the
   [App Store](https://apps.apple.com/app/mewla/id6846463285) (not in your
   country's store? [TestFlight](https://testflight.apple.com/join/mG4MkEp3)),
   Android on the Google Play beta), scan the code and tap **Pair and grant
   access**.

To keep Mewla running after a reboot before anyone logs in:

```sh
loginctl enable-linger
```

Rather not sign in to a Mewla account? Use Tailscale or your own HTTPS tunnel
instead: `mewla setup remote -address https://…`, or see
[Connect and pair](connect-and-pair.md).

## 2. Get Codex ready

```sh
mewla deps -agent codex
```

It installs Codex with its official install command if it is missing and makes
it the agent Brain uses. Sign in to Codex on that machine as Codex's own docs
describe; Mewla never signs in for you. `mewla doctor` says whether the
machine is ready.

Instead of a ChatGPT sign-in, Codex can run on a key: in the app, **Settings ›
Model Providers** can point it at an OpenAI, DeepSeek, OpenRouter, Kimi, GLM
or MiniMax key, a gateway of your own or a local model
([Model Providers](executors.md#model-providers)).

## 3. Start Codex from the phone

Tap the state control next to **Brain**, then **+**. Pick a repository on that
machine, tap **Codex**, say what it should do in **Task** and tap **Start**.

- **Chat** shows its messages, tool calls and plans; **Terminal** is the live
  terminal, with a key bar for Esc, Tab, Ctrl and the arrows.
- Your phone gets a push when it **needs input**, **failed** or **finished**.
- Back in your SSH session, `mewla attach` opens the same Session.
- Sessions keep running when the daemon restarts or updates.

Or give [Brain](brain-and-work.md) a goal: it starts Codex (or Claude Code)
Workers on the machine, reviews what they bring back and asks you only when a
decision is yours.

> [!WARNING]
> Mewla starts Codex with `--dangerously-bypass-approvals-and-sandbox`: it runs
> commands without asking and outside Codex's sandbox. There is no safe mode.
> On a server with secrets or production access, read
> [Permission bypass risks](executors.md#permission-bypass-risks) first.

## Related

- [Install and update](install-daemon.md#set-up-a-computer-over-ssh): every
  `setup remote` flag, updates and uninstall.
- [Claude Code with an API key or gateway](claude-code-api-key-remote.md)
- [Your other computers](computers.md): let Brain on your laptop run Workers on
  this machine.
