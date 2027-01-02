# Mewla for Mac

Install the Mac app, pair your phone, and manage permissions and updates. It
needs Apple Silicon and macOS 14 or later.

## Install

1. [Download Mewla-macos-arm64.dmg](https://github.com/daoleno/mewla/releases/latest/download/Mewla-macos-arm64.dmg).
2. Open it and drag **Mewla** onto **Applications**.
3. Open Mewla. When macOS asks about an app from the Internet, choose **Open**.

Mewla starts its daemon, adds it to your login items and shows Brain. If the
Mac has no agent CLI, Brain offers to install Claude Code or Codex. Installed
Mewla with `install.sh` before? See [below](#if-mewla-was-installed-with-installsh).

## Pair a phone

Choose **Pair a phone…** from the cat in the menu bar and scan the code with
the Mewla app ([get it](get-started.md#3-pair-your-phone)). The code expires
after 15 minutes.

**Anywhere** is the code a phone on any network can use. On a Mac that is not
signed in, it shows **Sign in to reach this Mac anywhere** first: enter the code
on the sign-in page, and the Mac turns on remote access through Mewla Relay and
shows the code.

**This Wi‑Fi** is for a phone on the same network only. The first time, it
offers **Allow trusted LAN**. Choose it only on a network you trust: the Mac
listens on its network (the app encrypts there) until **Settings → Connections → Turn off LAN**,
across restarts. **Settings → Connections** names the address behind each;
**Anywhere** is **Off** while none reaches a phone outside this Wi‑Fi, and **This
Wi‑Fi** is **Off** while LAN access is. Other ways: [Connect and pair](connect-and-pair.md).

## The window's sides

The button after the traffic lights hides the left pane, and the button at the
top right hides what stands right of the chat (a file you opened beside it, an
agent's screen). Press it again, or **⌃⌘S** and **⇧⌘\\** (**View → Hide Left
Pane**, **Hide Right Pane**), to bring them back as they were: the same file,
the same width. Mewla remembers your choice. In a browser on a computer the
same buttons and **Ctrl+\\**, **Ctrl+Shift+\\** do the same.

## Text and window size

**⌘+** and **⌘−** (**View → Zoom In**, **Zoom Out**) make everything in Mewla's
windows larger or smaller: the lists, the chat, the terminal, Quick Chat.
**⌘0** (**Actual Size**) goes back. Mewla remembers the size on this Mac. The
terminal's text alone has **View → Bigger Terminal Text** and **Smaller Terminal
Text**. In a browser, use the browser's own zoom.

## Quick chat

**⌥Space**, or a click on the cat, opens Brain in a small panel under the menu
bar. If another app holds ⌥Space, Mewla uses **⇧⌘Space**. Record another key in
**Settings → General → Quick chat**.

### Screen in Quick Chat

Turn it on in **Settings → General → Screen in Quick Chat**; it is off until
you do. It needs
Accessibility and Screen Recording: while one is missing, General says
"Needs Accessibility" (or what else is missing) with **Open**, and turning it
on opens **Settings → Permissions** at that permission.

- **What Brain sees:** each time quick chat opens, Mewla reads the window under
  it once (title, address, selected text and text), shown as a chip. It goes
  with your next message only; **×** leaves it out, and an unsent reading is
  deleted. Password fields are never read, nothing is read while you type a
  password anywhere, and no other window is read unless you ask.
- **What Brain does:** for short requests such as "reply to this", Brain works
  through the app's buttons and fields, not your pointer. It leaves drafts
  unsent and asks before sending, paying or deleting.
- **To stop it:** while Brain works, quick chat shrinks to a card with **■**.
  That, your quick chat shortcut then Return, or **Stop Brain on your screen**
  in the cat's menu stops it until your next message.

## What runs

- The daemon is a login item (**Settings → General → Start at login**).
  Quitting the app leaves it, your Sessions and Workers running.
- **This Mac** is always one of the app's computers, with no pairing step. If
  its daemon is not running, This Mac says so and why. **Settings** at the
  foot of the left pane opens this page, as the cat does, whichever computer
  is in use; its own **Settings** row opens Settings. There is one Settings
  on the Mac, in the main window: ⌘, and **Settings…** in the Mewla menu and
  the cat's menu open it too, over this page. Next to the groups every Mewla
  has, it carries the Mac's own rows: **Start at login**, **Quick chat** and
  **Screen in Quick Chat** in General, **Watch** in Agents, **Connections**
  (where phones reach this Mac, and **Turn off LAN**) and the version with
  its update in About. The page has two groups, each with a **+ Pair** button beside its
  title:
  - **Phones and apps**: one row per phone, browser or other Mewla app, with
    when it was last active ("12 min ago"). A device paired again (the app
    reinstalled, this Mac's app moved to a new id) is one row: its older
    pairing folds into it when it stopped about when the new one was paired.
    Click a row for the device's page: what it is, its version, when and from
    where it was paired and when it was last seen, **Rename**, and **Revoke
    access** (with **Undo**). Devices not active this week are under
    **Earlier**, never removed; devices a Session removed are under
    **Removed**, with **Clear**.
  - **Computers**: each row opens that computer's page (**Use** is there),
    with the mark of what it runs: Apple for a Mac, its distribution's for
    Linux (Tux when Mewla doesn't know it), Windows' for Windows. One that
    paired in and waits says **Waiting for your yes**, with **Open**, which
    opens **Permissions** at that computer's switch.
  The **Permissions** row at the bottom says "1 waiting" while one waits.
- The `mewla` [command](cli.md) is linked into `~/.local/bin/mewla`.
- The daemon's keys are in your login Keychain under `ai.mewla` (`com.daoleno.mewla` before Mewla for Mac moved to
  Mewla's own Apple team).

When your Mac takes the update that moves the app to Mewla's own team (the app is `ai.mewla` from then on), macOS asks
for the privacy permissions once more (Screen Recording, Accessibility and the others: macOS ties them to the app's
id and team), and **Login Items** lists the new Mewla (the old row may stay a while). Your pairings, Brain, Work and
Sessions stay as they were. The old app's entry under **Settings → Devices** can be removed.
- Logs: `~/.mewla/logs/daemon-stderr.log` and `~/.mewla/logs/host-stderr.log`.

## If Mewla was installed with `install.sh`

Keep the CLI installation, put the app in **Applications**, open it, then open
Mewla on a paired phone. The app takes over the existing identity once a paired
device reconnects (within two minutes), and links `mewla` to its own copy. If
that fails, it restores the previous service; if you quit during the switch,
open the app again.

## Updates

Mewla updates itself, app and daemon together, within about an hour of a
release, at a moment that cuts nothing (no permission question waiting, no
message being typed, no Screen view open, no agent using the screen). Sessions,
Workers and paired devices carry on, and Brain's Chat shows **Updated to X ·
What's new**. The window restarts into the new version when you are not using
it.

The window looks for a release when it opens, when you come back to it or the
Mac wakes (at most every quarter hour), and every hour on its own; the
**Update** button shows as soon as the window or the daemon has seen one,
whichever computer is selected.

To install at once: **Update now** in Brain's Chat, **Update** at the top
right of the window, or **Restart to update to X** in the cat's menu. The
button then reads **Updating** with the download's progress, and the window
restarts as the new version the moment it runs; if the update fails, the
button is **Update** again and **Settings → About** says why.
**Settings → About** has the version and its update in one row: **Up to date**
(click the row to look again), the download, **Restart** with the version it
goes to, or **Retry** with the reason. Right-click the row to copy the version
and build for support. With the daemon
stopped, the update goes in when you quit Mewla. Run from the disk image,
**Update to X** opens the release page instead.

If the new daemon does not answer within three minutes, Mewla puts the
previous app back, says so on the computer page, and skips that version.

## Permissions

Agents that see or drive the screen need **Screen & System Audio Recording**
and **Accessibility** ([Screen](screen.md)). Both belong to Mewla itself, so
there is one Mewla in each list.

**Settings → Permissions** holds every permission of the computer in use:
the **Agents can use this Mac** switch; **What agents use** (Screen
recording, Accessibility, Chrome and, where offered, iPhone); **Who runs
Workers here**; **This Mac**; and **Other computers**, which opens another
paired computer's Permissions. Screen recording and Accessibility each show
**Allowed**, **Allow** or **Restart Mewla**. On a phone the same page is in
Settings, and in the **Permissions** row on the computer page.

Elsewhere a line says what is off, with **Open**, which opens Permissions at
that permission: **Needs fixing** on the computer page ("Screen recording,
Accessibility and Chrome off"), Brain's card in the chat (**Not now** or
**Open Permissions**), Screen, and Screen in Quick Chat. Once it is done, the app goes back
to where you were.

**Allow** on this Mac's Permissions does this:

- If Mewla is not in the list yet, macOS asks you itself. Choose **Open
  System Settings** in its prompt, then turn Mewla on.
- If Mewla is in the list but switched off, System Settings opens on the
  list. Turn Mewla on there.
- A small panel sits beside System Settings, clear of the list. You can move
  it, and it stays where you put it. **Open the list in System Settings** on
  the panel brings back the right list if System Settings shows another page.

Screen & System Audio Recording has two lists. Mewla belongs in the top one,
not in System Audio Recording Only.

If you can't see Mewla in the list, choose **Can't find Mewla?** on the panel.
It opens by itself when macOS did not add Mewla. Drag Mewla's icon from the
panel into the list. Without dragging, choose **Copy Mewla's location**, just
below. **Open the list in System Settings** and **Hide help** come last. The
panel then shows the next step: click **+** under the list, press ⇧⌘G, paste,
press Return, then Open. If the copy didn't work, it says so: copy again or
drag.

If Mewla is switched on in the list but still not allowed (an entry left by
an earlier Mewla), **Can't find Mewla?** also offers **Reset Mewla's entry…**.
It first asks whether to go ahead and says what it removes: Mewla's own entry
in that one list. If macOS lists Mewla again, turn it on; if it doesn't, add
it from the panel (drag, or Copy and **+**). **Cancel**, Return and Escape
leave everything as it was. Mewla never resets an entry unless you click
**Reset**.

For another computer, **Allow** on its Permissions asks Mewla there to open
the list of the permission you pressed it for, never the next one, and what
the row then says is only about that permission.

**"Mewla was prevented from modifying apps on your Mac."** macOS may say this
once when an agent starts Google Chrome from its terminal: Chrome copies its
own app as it starts, and macOS names the app the agent runs in. Nothing is
wrong and nothing needs allowing: Chrome works, and Mewla's updates don't
need it. An agent avoids it by starting Chrome with
`--disable-features=MacAppCodeSignClone`.

Under the row, Mewla says what is left to do until the permission really
works, in the panel's words: the list to turn Mewla on in, or, when Mewla is
not in the list or the panel's **Can't find Mewla?** is open, to add Mewla
from the panel. **Allowed in macOS. It counts once Mewla restarts** means
macOS has granted it, however you gave it, and Mewla must restart to use it.
After an update replaced Mewla, the row says only that Mewla must restart to
read it. Mewla does that itself when it is idle, or choose **Restart Mewla**
on the row (Sessions keep running). The button waits until
Mewla has started again, then the row says what happened. A moment when the
computer doesn't answer isn't taken for the restart: the button waits on for
the new Mewla. If the permission still
doesn't count, it says so and offers the next step instead of another
restart: **Open System Settings** opens that permission's list (on another
computer, on that computer; the app stays where it is), where you turn Mewla off and on again
(or quit Mewla and open it again); the row then offers **Restart Mewla** once
more. If it still doesn't count, the row asks you to quit Mewla and open it
again, or to remove Mewla from the list and add it again, and offers **Check
again**, never another restart. It also offers **Check again** if Mewla
didn't restart, the computer hasn't answered, or Mewla hasn't read the
permission yet, and **Try again** if the restart failed. A computer with an
older Mewla doesn't say whether it restarted, so its row offers the same steps
without saying that it did. If you leave the page or switch computers while it waits,
nothing from it shows up on the page you're on. Screen connects, and the row
says allowed, only once the permission works. Close the panel to
stop the guide: nothing from it carries on after that. Updates keep the
grants.

## Remove it

Choose **Stop Mewla on this Mac…** from the cat's menu, then move Mewla from
Applications to the Trash. Stopping gives Codex and Claude Code back the
settings they had before Mewla. Your Sessions, Work and settings stay in
`~/.mewla`; delete it to remove them and unpair every device.
