# Mewla for Mac

Mewla for Mac is the app and the daemon in one download: a window for Brain and
your Sessions, a cat in the menu bar, and the daemon that runs the agents, which
keeps going when you close the window. It is signed with a Developer ID and
notarized by Apple.

It needs a Mac with Apple Silicon and macOS 14 or later. There is no build for
Intel Macs.

## Install

**Already use the CLI?** Use version 0.4.24 or later. Keep the CLI installed and open Mewla on a previously paired phone during the switch.

1. [Download Mewla for Mac](https://github.com/daoleno/mewla/releases/latest/download/Mewla-macos-arm64.dmg)
   (the `.dmg` of the newest release).
2. Open the disk image and drag **Mewla** onto **Applications**.
3. Open Mewla. macOS asks once because the app came from the Internet; choose
   **Open**.

The first run starts the daemon, registers it as a login item so Mewla starts when
you log in, and shows Brain. You need one agent CLI; if the Mac has none, Brain says so and
offers to install Claude Code or Codex.

To use Mewla from your phone, choose **Pair a phone…** from the cat in the menu
bar and scan the code. On a fresh installation, choose **Allow trusted LAN** if
both devices are on a network you trust. Cancel keeps Mewla local. This allows
plain HTTP on the Mac's network interfaces until you choose **Settings →
Connections → Turn off LAN**, including after you close the dialog or restart.
The QR expires after 15 minutes. Devices that have paired keep their keys.
An existing phone route works without changing LAN access. See [Connect and pair](connect-and-pair.md).

## Quick chat

**⌥Space**, or a click on the cat, opens Brain in a small panel under the menu
bar. If another app already holds ⌥Space, Mewla takes **⇧⌘Space** instead and
**Settings → General → Quick chat** names the key it passed over. Whichever app
registers a key first keeps it. You can record another key there; a key you
record stays yours and never falls back.

### Screen in Quick Chat (Labs)

Turn it on in **Settings → Labs → Screen in Quick Chat** (off by default).
Mewla asks for **Accessibility** and **Screen Recording** if it lacks them.

- **What Brain sees.** Each time quick chat comes up, Mewla reads the window
  you opened it over, once, through accessibility: its title, address,
  selected text and text. A chip above the box names it, such as
  **Safari · Rotating access keys**. It goes with your next message only, as a
  file Brain reads, so "summarise this" or "what does this error mean" needs
  no copying. **×** sends without it, and a reading you drop, or don't send
  before quick chat closes, is deleted (if Mewla quits first, when it next
  starts). Password fields are never read,
  nothing is read while you type a password anywhere (secure input), and no
  other window is read unless you ask. A picture of that window alone is
  added only when its text says almost nothing.
- **What Brain does.** Brain can act on your screen for short requests, such
  as "reply to this" or "fill this in", in the app you see. It works through
  the app's buttons and fields, so your pointer stays yours. Using your
  keyboard or mouse doesn't stop it. Brain leaves drafts unsent and asks
  before sending, paying or deleting. Longer jobs still go to a Worker.
- **While it works.** Quick chat shrinks to a card at the top right: what you
  asked, a bar of the steps so far, and **■**. What Brain is working on has a
  blue outline with a **Brain** tag; clicks go straight through it. The menu
  bar cat has a blue dot. The card, the outline and the dot go as soon as
  Brain's turn ends.
- **Stopping it.** Any of these stops Brain until your next message to it:
  the card's **■**; your quick chat shortcut, which opens quick chat on
  **Stop** (press Return); or **Stop Brain on your screen** at the top of the
  cat's menu.

## What runs

- The daemon is a login item (shown in **System
  Settings → General → Login Items & Extensions**). Quitting the app leaves it
  running, and so your Sessions and Workers. **Stop Mewla on this Mac…** in the
  cat's menu stops it and removes the login item.
- **This Mac** is always one of the app's computers. The app reaches it at its own
  loopback address, with no pairing step, and it cannot be removed. When its
  Mewla is not running, This Mac says so wherever it shows, and why when macOS
  will not start it (for example, Mewla turned off in Login Items, or "macOS is
  not letting Mewla start"). A login item that macOS refuses to start, an older
  one or a new one, is registered again when the app opens; for an app in
  **Applications** that macOS still refuses, the app switches to a login item
  that names its daemon by path.
- The `mewla` command ([CLI](cli.md)) is the app's own, linked into
  `~/.local/bin/mewla`.
- The daemon's device key and other secrets are kept in your login Keychain
  under `com.daoleno.mewla`.

## If Mewla was installed with `install.sh`

Open the new app from **Applications**. It starts its daemon with the existing
identity and waits up to two minutes for a previously paired device to reconnect.
Open Mewla on that phone. When it reconnects, the app replaces the old login
item and links the CLI to its bundled helper. If the new daemon fails its
health check or no paired device reconnects in time, the app restores the
previous service. If you quit during the switch, reopen the app to recover the
previous service.

The 0.4.23 app could disconnect a Mac with an existing CLI installation.
If you already opened it and lost your connection, keep your Mewla state
directory and your phone's pairing when installing the new version.

## Updates

Mewla updates itself, the app and its daemon together, within about an hour of
a release, whether or not its window is open. The daemon looks every hour,
downloads the new app and checks it as the app's own updater does (the release's
signed manifest and the archive's SHA-256), and also that the new app is signed
as the installed one is, so its permissions stay Mewla's. It puts the new app in
place at a moment when that cuts nothing: no permission question waiting, no
message being typed into Brain, no Screen view open, no agent using the screen;
a model reply is let finish. The daemon then stops and macOS starts it again
from the new app, so the phone and Brain are back within seconds. Sessions and
Workers keep running, the paired devices, Triggers and the login item stay as
they were, and Brain's Chat shows **Updated to X · What's new**. The window
starts again as the new version the next time you are not using Mewla.

A slow connection does not hold the update back: the download has no time limit,
stops only when no byte arrives for 20 seconds, keeps what it has and asks the
server for the rest when it tries again (after 1, 2, 5, 10, 20 and 40 minutes,
then every hour), so a 60 MB app on a 30 KB/s link arrives in about half an hour
across however many tries it takes.

Whatever replaced the app (the daemon, **Update** in the window, a new copy
dragged into Applications), a window still running the old copy does the same:
it starts again as the installed app the next time you are not using it, or at
once with its **Update**, where it was, and still closed if you had closed it.
If the app was not open, nothing opens. There is only ever one Mewla: starting
it again while it runs leaves the running one, and
`Mewla.app/Contents/MacOS/mewla <command>` runs the command line
(`Contents/Helpers/mewla`), not a second app.

The previous app stays beside the new one until the new daemon answers. If it
does not within three minutes, Mewla puts the previous app back by itself,
the computer page says **Mewla X did not start; still on Y**, and that version
is not tried again.

While an update waits, Brain's Chat says what for, with **Update now**. The
**Update** button at the top right of the window's title bar (in the header
when the window is narrow, in full screen at the top of the left pane) and the
cat's menu's **Restart to update to X** install it at once. **Settings →
General** shows the version and where the update stands, and checks again when
you ask. An install that cannot replace itself (the app run from the disk
image) shows **Update to X**, which opens the release page. With the daemon
stopped, the app updates itself: the update is put in place when you quit
Mewla, or at once with **Update**. Mewla for Mac 0.4.39 and earlier update only
that way, so reaching 0.4.40 takes one quit or click; after that it is
automatic. A daemon from Mewla 0.4.32 or
earlier can stall at that restart; the new app stops it after 15 seconds so
macOS starts the new one. What the daemon writes outside its log (a crash, a
stall's details) is kept in `~/.mewla/logs/daemon-stderr.log`, and what the
app's background host writes in `~/.mewla/logs/host-stderr.log`.

If the daemon is still running under the replaced app, macOS checks its
permissions against that old copy, so they read as **Restart Mewla** until it
restarts. Mewla notices this and restarts its daemon from the installed app at
the next quiet moment, once.

## Permissions

Agents that look at or drive your screen need **Screen & System Audio
Recording** and **Accessibility** ([Screen](screen.md)). Both belong to Mewla
itself: the daemon runs as the app's child, so there is one Mewla in each list,
with its icon.

**Settings → Privacy & access** shows each one as macOS holds it now: Allowed,
**Allow**, or **Restart Mewla** when macOS applies a grant only to a new
process. **Allow** opens the permission's list in System Settings with a small
panel beside it holding Mewla's icon: drag it into the list, or turn Mewla on if
it is already there. The same panel brings Mewla back after you removed it with
−. A Mewla in the list that grants nothing (left by a differently signed Mewla)
is cleared first, so the Mewla you drag in is the one that counts. For
Accessibility, macOS reports such a row as switched off even when the list
shows it on, so a switched-off Accessibility row is also cleared and asked for
again. Once you give
the permission, the panel closes, Mewla comes back to the front
and applies it by itself, restarting its daemon where macOS needs that (Sessions
keep running).

When a Worker needs one you have not given, Brain's thread shows a card with the
reason and **Open System Settings**, which opens the same panel on this Mac.
macOS keeps these grants for the app's signature, so an update does not ask
again. A Worker that needs your Chrome gets the same kind of card
([Agents in your browser](your-browser.md)).

## Remove it

Choose **Stop Mewla on this Mac…** from the cat's menu, then move Mewla from
Applications to the Trash. Stopping gives Codex and Claude Code back the
settings they had before Mewla's gateway; opening Mewla again points them at it
again. Your Sessions, Work and settings are in `~/.mewla`.
