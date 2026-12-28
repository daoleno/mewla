# Get started

Install Mewla on your computer, pair your phone and hand Brain its first goal.
Other install paths are in [Install and update](install-daemon.md).

## What you need

- A computer: an Apple Silicon Mac, Linux (`amd64` or `arm64`), WSL2, or
  Windows 10 (1809 or later) or 11 on x64 (beta).
- One agent CLI you are signed in to, such as Claude Code or Codex. On a Mac
  and on Linux, Mewla offers to install one.
- An iPhone or an arm64 Android phone.

## 1. Install Mewla

**Mac:** [download Mewla-macos-arm64.dmg](https://github.com/daoleno/mewla/releases/latest/download/Mewla-macos-arm64.dmg),
drag **Mewla** to **Applications** and open it. Then choose **Pair a phone…**
from the cat in the menu bar and go to step 3. More in [Mewla for Mac](mac-app.md).

**macOS, Linux or WSL2,** in a terminal:

```sh
curl -fsSL https://mewla.ai/install.sh | sh
```

**Windows x64 (beta),** in PowerShell, as yourself:

```powershell
irm https://mewla.ai/install.ps1 | iex
```

On Windows, install and sign in to an agent first
([how](install-daemon.md#windows)).

Mewla sends anonymous usage counts, never your content
([turn them off](security-and-privacy.md#usage-counts)).

## 2. Start it

```sh
mewla
```

The first run:

1. Without a signed-in agent CLI, it offers to install Claude Code or Codex.
   With several, it asks which one Brain uses (`mewla brain use <agent>`
   changes it later).
2. It asks how your phone should reach this computer. Pick **1** and sign in
   with Google, Apple, GitHub or email. The computer gets an HTTPS address
   that works from any network
   ([other choices](connect-and-pair.md#choose-an-address)).
3. On Linux and macOS it asks whether to start Mewla with the computer.
   Press Enter. (The Windows installer already did this.)

Then it shows a QR code for your phone.

## 3. Pair your phone

1. Install the app: iPhone from the
   [App Store](https://apps.apple.com/app/mewla/id6846463285) (not in your
   country's store? [TestFlight](https://testflight.apple.com/join/mG4MkEp3)),
   Android through the
   [Google Play beta](https://mewla.ai/get/android/) (join with the Google
   account your phone uses, then install from Google Play). No Play, or want
   agents to use your phone ([Phone use](phone.md))? Use the
   [APK](https://mewla.ai/get/android/#apk)
   ([details](install-daemon.md#android)); only the APK has Phone use.
2. Open it and tap **Scan the code**.
3. Scan the QR code and tap **Pair and grant access**.
4. When it says **Brain is home.**, tap **Open Brain**.

The code works once and expires after 15 minutes; `mewla pair` prints a new
one. `mewla web` opens Mewla in this computer's browser, already paired.

## 4. Start a Session

Tap the Work button at the top, before **⋯** (in a wider window, the state control
next to **Brain**), then **+**. Pick a repository and an agent, and ask it
something small.

The **Chat / Terminal** switch in its header changes the view; at your desk,
`mewla attach` shows it in your terminal. More in [Sessions](sessions.md).

## 5. Give Brain a goal

Brain is the home screen. Give it something with a few parts, such as "Fix
the failing test in sync/, then update the changelog". Brain splits it into
Work, each a card in its conversation, and starts Workers.

When a Work needs your decision, the card asks, the tray lists it under
**Needs you**, and your phone gets a notification; answer in any of them. More
in [Brain and Work](brain-and-work.md).

> [!WARNING]
> Workers run without asking for approval. Before you leave Brain working on a
> computer with secrets, read
> [Permission bypass risks](executors.md#permission-bypass-risks).

## Find your way

- **The cat** (top left): this computer, **Needs fixing**, your other
  **Computers**, **Screen**, **Extensions**, **Permissions** and **Settings**.
- **The Work button** (before **⋯**; in a wider window, the state control next to **Brain**): the tray of what **Needs you**,
  is **In progress**, **Waiting** or **Done**, with **+**, **Calendar** and
  **All Sessions**.
- **⋯** (top right): Brain's menu, with **Model** and **New chat**.

On a wide screen the tray stays open on the left, and Ctrl K (⌘ K on a Mac)
searches.

## Next

- Reach the computer another way, or pair a browser: [Connect and pair](connect-and-pair.md)
- Choose models and keys, or lock agents down: [Agents and models](executors.md)
- Decide what pings you: [Notifications](notifications.md)
