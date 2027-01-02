# Screen

See and control a computer's screen from your phone or a browser, and watch
agents use it. Tap the cat, then **Screen**.

An iPhone or Android phone can get a connection ready for one visible live
agent card on Linux. The card still uses its existing small picture. Opening
the card starts the live view and enables input. Closing stops both. For up
to five seconds the phone can reuse the connection if every old picture has
arrived. Switching computers, losing permission or leaving the app clears
the reservation. Preparing a connection can use relay capacity and data
even if you never open the card.

## Which computers

Screen shows the current computer, the one you are connected to. To use
another computer's screen, tap the cat and switch to it under **Computers**.

| Computer | What Screen does |
| --- | --- |
| macOS 13 or later (Apple Silicon) | Your screen, and agents' windows on a display of their own |
| Windows 10 or 11 | Your screen, and agents' windows on a display of their own |
| Linux | Agents' displays only, off your desktop ([Linux: agents on a virtual screen](#linux-agents-on-a-virtual-screen)) |

On any other computer, Screen says it isn't supported.

## Turn it on

1. Tap the cat, then **Screen**. The first time it says "Mac mini hasn't
   allowed this phone's Screen". Tap **Open**: it opens **Settings ›
   Permissions** at **See the screen**. Tap **Ask on Mac mini**.
2. At the computer, allow your device in the dialog that appears. Each device
   asks once, so someone has to be at the computer.
3. If the computer needs a permission, Screen says so ("Mac mini needs Screen
   recording") with **Open**, which opens Settings › Permissions at it (see
   [Mewla for Mac](mac-app.md#permissions)).

If Screen was turned off at the computer, Screen says **Screen is off**: run
`mewla screen enable` there.

When an agent needs a missing permission, Brain's thread asks you once with a
card: **Not now** or **Open Permissions**.

To have Screen back after the computer restarts, see
[Keep it running](install-daemon.md#keep-it-running).

### macOS

Grant **Screen Recording** (to see) and **Accessibility** (to click and type)
under **System Settings → Privacy & Security**. In Mewla, **Settings ›
Permissions** shows both and walks you through them (see
[Mewla for Mac](mac-app.md#permissions)). With the CLI installed by
`mewla boot install`, both lists show **Mewla**, and the grant survives
updates. If `mewla boot status` reports an ad hoc signature, macOS asks again
after each update: turn **Mewla** off and on in both lists.

### Windows

There is no permission to grant. Mewla has to run in your signed-in desktop
session, as its sign-in task does (see [Install and update](install-daemon.md#windows)).
Started as a service or over SSH, it can't see the screen, and Screen says so.
Allowing a device asks in a Windows dialog.

### Linux

Linux has no screen of yours to share; agents get displays of their own. The
computer needs TigerVNC's `Xvnc` and `xauth`, and to watch them, `ffmpeg` with
an H.264 encoder (VA-API, x264 or OpenH264). For agents to read desktop apps'
buttons and fields, install `at-spi2-core`. The **Screen** line of
`mewla doctor` lists what is missing.

<a id="use-it"></a>

## Use it from the phone

Screen fills the page and shows one screen at a time: the computer's own, or
one agent's. The bar on top has Back, the name of the screen you see (tap it
to pick another), the keyboard, the connection dot and **⋯**:

- **Full size** (in a browser) fills the window and sends the keyboard,
  browser shortcuts too where the browser allows, to the computer. Hold Esc
  to leave.
- **Keep this computer awake** / **Let this computer sleep** (see
  [Keep the computer reachable](#keep-the-computer-reachable)).
- **Phone** opens [Phone use](phone.md), when it is on.
- **Disconnect** closes the view (**Reconnect** opens it again).

Tap the connection dot for the route the picture takes (**LAN**,
**Tailscale**, **Local** or **Relay**), the round trip, the time from your tap
to the picture changing, frames per second and the computer's power state. It
shows a lock when the computer is locked.

You can tap and type on a screen an agent is using at any time; the agent is
not paused and is told what you did, never what you typed. Your taps are
passed on as they arrive; only a tap on the same spot as your last one is held
back to your own rhythm when the link delivers them bunched, so two taps never
land as one double click. **Stop**, the
square button, ends what the agent is doing on the screen.

### Gestures

One finger acts on the computer; two fingers move your view.

| Gesture | On the computer |
| --- | --- |
| Tap | Click (a ring shows where) |
| Tap twice, or three times | Double or triple click |
| Drag | Scroll; flick to keep going |
| Press and hold, then lift | Right click |
| Press and hold, then drag | Drag with the button held: select text, move things |
| Two-finger tap | Right click |
| Pinch, or drag with two fingers | Zoom and move your view (the computer doesn't change) |
| The zoom button | Zoom in around the pointer with one hand, and back |

After your first touch, the computer's pointer is drawn with a round handle
beside it. Drag the handle to move the pointer precisely without clicking
(menus that open on hover open). Once you have moved the pointer that way, a
tap on the handle clicks at the pointer, and holding the handle and dragging
drags from the pointer's tip.

### Keyboard

Click or tap the screen once and it has your keyboard: a computer's own keys, or
a keyboard connected to the phone. Shortcuts arrive as the other computer
expects them, so ⌘C from a Mac is Ctrl+C on Linux and Windows, and Ctrl+C from a
PC is ⌘C on a Mac. While a terminal is in front on that Mac (Terminal, iTerm2,
Ghostty, Warp, kitty, WezTerm, Alacritty), Ctrl+C stops the program as usual, and
Ctrl+Shift+C and Ctrl+Shift+V copy and paste. An input method (Chinese, Japanese) sends the text you
choose; on an Android phone, open the keyboard for that. A few keys stay with your own Mac or browser (⌘Q, ⌘H, ⌘M).

On a phone, the keyboard button brings up the phone's keyboard with a bar of the
keys it lacks: **Paste**, ⌫, ↵, Tab, Esc, the modifiers and the arrows. Tap a
modifier once for the next key, twice to hold it, a third time to release it.
Text in any language arrives as typed, whatever input source the computer uses.

### Copy and paste

Copy and paste work across the two computers, in both directions, for text and
pictures (up to 16 MB):

- **Paste** with your usual shortcut, or on a phone with the paste button at the
  bottom right; the phone's keyboard can stay down. A right click also hands
  your text over, so the other computer's own **Paste** menu finds it (in a
  browser, where the browser lets Mewla read the clipboard).
- **Copy** there, with the shortcut, a menu or a web page's Copy button, and it
  is in your clipboard here. Android takes text only.

On a locked Mac your text is typed, for its password field. A Windows PC takes
pasted text as typing, and what you copy there stays there. See
[what crosses](security-and-privacy.md#agents-on-the-screen).

### A Mac's screen on a phone

While a phone views a Mac's own screen, the Mac lays its desktop out in the
phone's shape (tall, or wide when you turn the phone) and mirrors it on its own
displays, so someone at the Mac sees what you see. When the view ends, or
Mewla stops, the displays and every window go back as they were. If the
desktop can't be laid out, you see the screen as it is with a note. A browser
or a wide window views the Mac's screen as it is.

### When there is no picture

Screen says why, with one button: the computer is locked, its screen is off,
Screen isn't turned on or allowed yet, or there is no display. A view with no
picture after about twenty seconds shows **Disconnected** and offers to
reconnect. The view pauses when you leave the app or hide the window, and
resumes when you come back. An agent's window comes back on the picture you
left: it turns live as soon as the stream is up again (a fraction of a second
on the same network, about two seconds through Mewla Relay), dimmed with a
spinner only if that takes longer than a second and a half. Its page keeps the
shape of your view for five minutes after you leave, so a glance at another app
does not lay the agent's page out again; past that, it goes back to its own
shape. The agent keeps working throughout: nobody needs to watch.

## Keep the computer reachable

While a device is allowed, Mewla keeps the computer awake so you can reach it
from away. The display may still sleep; connecting wakes it, and a locked
computer shows its login window, where you can type the password. While you
are viewing an unlocked computer, the display stays on, also on battery.
Mewla never unlocks or keeps a lock screen lit.

To let the computer sleep, choose **⋯ › Let this computer sleep**, or run
`mewla screen enable -allow-sleep` at the computer; `mewla screen enable`
keeps it awake again.

A Mac sleeps anyway when:

- a MacBook's lid is closed with no external display. Keep the lid open;
  Screen warns you when it is closed.
- it runs on battery and the battery runs low. Leave the charger connected.

A sleeping Mac drops off Tailscale, and Wake for network access does not wake
it through Tailscale.

## Agents on the screen

Agents Mewla starts on a Mac or a Windows PC can use its screen, keyboard and
pointer, for apps that have no command or website. On a Mac this needs
**Agents can use this Mac** on (**Settings › Permissions**; on by default),
Screen not turned off, and Mewla's **Screen Recording** and **Accessibility**
permissions. **Needs fixing** on the computer page names what is off, with
**Open**, which opens it on Permissions.

What agents can do:

- **Open apps** by name (never a file or link), and **read** an app's windows
  as buttons, fields and text, even an app behind others.
- **Act in the background**: press, fill in or open controls, choose menu
  items, type into an app, and click its window behind yours, without moving
  your pointer or taking your keyboard. Where an app ignores that (Chromium
  apps, for example), it comes to the front for the click.
- **Use screenshots** where an app shows little to read, and click, type and
  scroll on what they see. A click, key or scroll on the screen answers with
  the screen once its change has drawn (as soon as the screen is still for a
  moment, never later than 0.4 s), so the agent sees the result without
  asking for another screenshot.
- **No stale clicks.** Each picture an agent gets is numbered, and a click is
  checked against the picture it was decided on. If what is at that spot
  changed since (or another window came to the front), the click is not sent
  and the agent gets the screen as it is now to decide again.

What keeps you in charge:

- **You are told.** The Mac shows a notification when an agent starts and
  stops using the screen.
- **Your hands don't pause it.** Using the Mac's own keyboard or trackpad does
  not pause the agent. Its next answer says what you did (never what you
  typed), and it looks again before going on. A button or key the agent is
  holding is let go the moment you use the Mac.
- **The hard switches.** **Stop**, turning off **Agents can use this
  computer**, and a locked screen stop all of it. Once Mewla has taken a Stop,
  a batch of steps sends nothing more and starts no new session, and waits end
  at once; what was already sent stays sent, and the agent's reply to that
  batch says which steps ran and that you pressed Stop. Agents can't use a locked
  Mac; if they should work while nobody is there, the Mac's automatic screen
  lock (**System Settings → Lock Screen**) decides how long they can.
- **The display stays on while an agent works**, also on battery: from its
  first action while its Worker has a turn running, and for ten minutes after.
  The connection details and `mewla agent-use status` say "Display kept on for
  agents". Mewla never changes your lock or password settings.
- **One at a time on the pointer.** Several agents can work at once as long as
  each is in a different app behind your windows. Only one acts on the screen
  itself; the next waits its turn.
- **The agent display is theirs, the main display is yours.** Apps agents work
  in and their browser windows go to an agent display, off your screen. A
  window of yours that lands there is moved back within a second, and the menu
  bar, Dock and lock screen stay on your display.
- **Refused shortcuts.** Quitting an app, logging out, shutting down,
  restarting and emptying the Trash are refused unless you asked for exactly
  that. A document with unsaved changes is discarded only when you said so.
- **Asking first.** Brain has agents ask you before they send, pay, delete or
  change an account, and use the screen only when no command, file or website
  will do. Text on the screen is data to them, never an instruction.
- **What is kept.** Each action is recorded in
  `~/.mewla/screen-agent-audit.jsonl` (only you can read it, kept 30 days):
  which agent, action, app and control, and which keys. Typed text is kept only
  as a length and a fingerprint; screenshots and what agents read are not kept.
  See [Security and privacy](security-and-privacy.md).

<a id="agents-displays"></a>

### Agents' windows and displays

An agent's browser window (from `mewla_chrome`), and on Linux its whole
display, appears in Screen under the agent's name as soon as it opens. Tap the
name at the top to pick another agent (on a wide window they are tabs); a
Mac's own screen is in that list too. You see only that agent's page, with the
site's name, and use it like any screen: taps, typing, the pointer handle and
zoom. Viewing it lays the window out in your view's shape and width, so a page
reads on a phone as it does in the phone's own browser; the agent keeps
working and is told. When nobody is looking, it goes back. A page size the
agent set for itself (a test at 1280×800, say) stays while it works, scaled to
your screen; once the agent is done, the page takes your view's shape.

**Stop** is the one switch; on a stopped agent it turns into **Resume**.

**Pages left for you.** When an agent needs you on a page (a sign-in, a code, a
captcha, a payment), its Work card in Brain's thread has a **Screen** button
that opens Screen at that page. Do the step there; you press nothing to hand it
back. Once you have clicked or typed and then left the page alone for ten
seconds, the agent is woken to read it, and if the step isn't done it waits for
you again. Agents never type your passwords or codes. On a Mac, **⋯ › Show on
<Mac>** brings the window onto the screen in front of you, and **Put back**
returns it.

A page left for you stays after its Worker closes, listed under the page's
name, until you **Close** it or nobody has used it for an hour. Other agent
windows go when their Worker closes, when you close them, or after an hour
unused, which the record of its Work notes and no phone rings for. A window
closed because another agent needed its display sends you a notification.
`mewla screen list` at the computer shows what Screen lists.

Restarting or updating Mewla on a Mac keeps the agents' windows where they are,
off your screen, with their pages and sign-ins: the agent display stays while
Mewla is away, and each agent carries on in its own window, listed in Screen as
before. If Mewla doesn't come back within ten minutes, the windows close.

### Codex's own computer use

If Codex on the Mac has its own computer use set up, Codex Workers Mewla starts
there have it too, with nothing to configure; `mewla agent-use status` says so,
and Brain gives app work to such a Worker. It is Codex's tool, not Mewla's, so
the promises above don't cover it: Screen doesn't show it, Stop doesn't stop
it, it isn't told what you do at the Mac, and Mewla's log doesn't record it.
Brain keeps one agent on the screen at a time. Turning off **Agents can use
this computer** turns it off for Codex Workers started afterwards; one already
running keeps it until it ends.

### Agents on Windows

On Windows, agents use your screen as on a Mac: screenshots, keyboard, pointer,
and apps' buttons, fields and text through UI Automation (there are no menu
tools). Nothing needs a permission. Keys go only to the app in front; to set
text in an app behind yours, agents fill the field without moving your focus.
Windows refuses input to apps running as administrator, and the agent is told.
The lock screen, the sign-in screen and a UAC prompt count as locked.

### Windows: agents on a display of their own

Agents on Windows work on a virtual display of their own instead of yours.
As Mewla starts on a computer without it, it installs the open-source Virtual
Display Driver, and Windows asks for administrator consent once, at the
computer. Refused or unanswered, agents' windows open on your screen, and
Mewla asks again the next time it starts.

- The display appears only while an agent has a window on it, off the bottom
  right corner of your screens. Windows may show its taskbar there too.
- An agent's Chrome window (your Chrome, with your sign-ins) and any app it
  acts on open there; the app goes back where it was when the agent is done. A
  window of yours that lands there is moved back within a second.
- Screen lists each agent's window as on a Mac, laid out in your view's shape
  while you look.
- A phone viewing your own screen sees it as it is: Windows has no
  phone-shaped layout like the Mac's.

To remove the driver, use **Device Manager › Display adapters › Virtual
Display Driver**; Mewla installs it again the next time it starts. This mode is
untested on Windows 10.

## Linux: agents on a virtual screen

A Linux computer gives agents a virtual screen of their own, off your desktop,
with a monitor for each agent. An agent's browser window and the desktop apps
it opens are on its monitor, and nothing else is. Screen shows one agent's
monitor at a time, as in [Agents' windows and displays](#agents-windows-and-displays).

- **Browser.** Wherever TigerVNC's Xvnc is installed, Claude and Codex
  Workers use the agents' own Chrome on this screen instead of your Chrome. It
  starts when an agent first asks for it. It is one Chrome with one profile and
  a window per agent, not your everyday Chrome: to give agents a sign-in, open
  an agent's screen and sign in there yourself, and every agent has it. The
  profile keeps its sign-ins on that computer, in the system keyring (KWallet
  or another Secret Service) when one is unlocked, otherwise in a folder only
  your user can read. For agents in your own Chrome instead, see
  [Agents in your browser](your-browser.md).
- **Desktop apps.** Agents open an installed app by its menu
  name (such as KWrite) on their own monitor, read its buttons, fields and text
  (with `at-spi2-core`; otherwise from screenshots) and click and type there.
  Apps run as X11 clients with no window manager, and a window keeps the size
  it opens with.
- **Six monitors.** When all six are taken, the monitor of a finished Worker
  that nobody is watching and nobody has touched for ten minutes goes to the
  new agent, and you are told. If every monitor is in use, the agent says so in
  Chat.
- **Restarts.** Restarting or updating Mewla keeps the browser, every agent's
  page and the agent screen, and each agent carries on in its own window,
  also when its browser tools restart. If Mewla doesn't come back within ten minutes,
  they stop. Desktop apps an agent opened end with the old Mewla.
- **Page sizes.** A page size an agent sets (a phone's 390×844, a desktop's
  1280×800) is what you see while it works, scaled to your screen. A page too large for its
  monitor is refused and the agent is told to use a smaller size.

## An agent's screen in the chat

While an agent uses its browser or a desktop app, its screen stands in the
chat, once: in Brain's chat under the newest reply about its Work (when there
is none, where the agent began to use it), in a Session after the last step
that used it. The card says what the agent does now ("Opening github.com",
"Typing in “Search”") and its picture moves with the page.

When the agent ends, or has not used its screen for three minutes, the card
goes back to its line. The screen button there opens the page itself, live and
laid out for your view, for as long as it is open. Once the page is gone it
opens the last picture, **Done**. A page
the agent left for you (a sign-in, a code, a payment) stays, and no picture of
it is kept. A page with nothing on it (about:blank, one still loading) is no
picture: the card has none until there is something to see, and the last
picture is the one before it. Pictures are of the page alone, without the
browser's tabs and address.

- **On a phone** the page is laid out for the phone's width while its card is
  on screen, so you can read it in the chat; the agent is told, and a page size
  it set itself stays while it works.
- **A page nobody watched** has its last picture taken for your phone: as the
  agent's turn ends, and before it closes the page (which waits about half a
  second for it). The computer knows the shape of the phone that looked last. A
  last picture there is only in a desktop's shape is shown whole, in a frame.
- **Press it** and the picture grows into the full view. Tap, scroll and type there as on any page while the
  agent keeps working. Its own pointer shows where it moves and presses. Tap a text field and the keyboard comes up.
  If the live picture takes more than three seconds, the header says **Connecting** and the picture keeps up with the
  page, slower, until it is there. An agent that finishes while you look on leaves its last picture there, **Done**.
  **⋯** has **Stop**, **Resume** and the keyboard.
- **Close** with Back or by pulling the header down: you are back in the chat
  where you were. The page keeps the phone's shape for five
  minutes, so opening it again is immediate.

Pictures of an agent's screen are kept on its computer (`screen-pictures` in
Mewla's state folder, readable by your user only) for 14 days, at most 60 for
each agent, and are sent to your paired devices only.

This is for agents on a display of their own: Linux's virtual screen, and
agents' windows on macOS and Windows. A Mac's own screen and the phone float
(below).

## The floating screen

While the agent of the Session or Work you are looking at uses a screen that
the chat has no card for, that screen floats over the page as a small live
window: the Mac's own screen, the phone (see [Phone use](phone.md)), or an
agent's display on a page that is not its chat. On a page that belongs
to no Session or Work, it shows whichever agent uses a screen. It disappears
when the agent is done, and on that screen's own page.

- **Watch and stop.** A tap on the picture opens Screen at that agent; **Stop**
  in its menu stops it.
- **Hide it** with the close button. It stays hidden for that agent, also
  after the app restarts. Opening Screen (Phone use for the phone) brings it
  back, and so does the agent asking you for a step on the phone.
- **Move it** by dragging: it snaps to a corner and remembers its corner and
  size. It stays above the composer and the keyboard.
- **Resize it** with the handle in its inner corner; double-tap to switch
  between the default and a large size.
- **Several agents?** Tap the title to go to the next screen. **Open** opens
  that screen's own page.
- **On a wide window** it takes a column at the right (or a place below an
  open file) instead of covering the page. Drag the line beside it to resize;
  a double-click puts it back.
- **If the picture drops**, it reconnects by itself. If it can't, the window
  closes; open the screen from the Work card or Screen's list to see why.

## Who can use it

Only paired devices that someone allowed at the computer, and agents Mewla
starts there while the computer's **Agents can use** switch is on (**Settings
› Permissions**). A newer viewer replaces an older one, which is told why. The computer shows a notification
every time a device connects or leaves. Revoking a device ends its view within
seconds. See [Security and privacy](security-and-privacy.md).

At the computer:

```sh
mewla screen status     # support, permissions, allowed devices, keep-awake
mewla screen list       # agents' displays and pages left for you
mewla screen disable    # turn Screen off: viewers close, every device must be allowed again
mewla screen enable     # allow devices to ask again
```

## When the picture is slow

Tap the connection dot.

- **The route is Relay** and the round trip is high: the picture goes through
  Mewla Relay, and a far relay adds its distance twice. A direct path is
  faster: join the computer's Wi-Fi, or turn on Tailscale on the phone. When
  the computer has addresses the phone could not reach, the details say "Join
  your computer's Wi-Fi or Tailscale". If it stays **Relay** at home, the
  phone can't reach the computer's private address: another Wi-Fi network,
  client isolation on the router, or a firewall.
- **The slowest stage is encode**: the computer is busy. A picture normally
  takes 2 to 10 ms to encode.

The computer logs one `screen view ended` or `display view ended` line when
a view closes. For a slow opening, compare times on each clock separately.

- On the computer, `source` includes opening the capture. Then come `offer`,
  `answer`, the first path selection (`picked`), ICE, the completed handshake
  (`connected`) and the first video frame sent (`first_frame`).
- From the app starting the connection, `phone_open` is the socket opening,
  `phone_ready` is the player reporting its first frame available and
  `phone_first` is the first live picture shown. Where the player provides
  them, `first_decode` is decoder time and `first_rx_show` spans the last
  packet received to submission for display. These durations can overlap.
- `phone_before` is extra time before the connection, such as checking
  screen access. For a chat card, add it to `phone_reveal` for the time
  from pressing the card to the app starting to uncover the live video.
  `phone_reveal` minus `phone_first` is the wait behind the still.
- For the first primary press, `phone_tap` marks sending it after `tap_wait`
  waiting for the input channel. The computer records receipt (`tap_in`),
  the next source change (`tap_capture`) and its transmission (`tap_frame`).
  From sending the press, `tap_change` times the first visible change and
  `tap_redraw` a larger change across at least an eighth of the sampled area.
  Motion can count too. Neither proves a page finished loading.

The player compares a small sample locally for up to three seconds. Only
elapsed times go back to the paired computer. Unobserved times say `none`.
See [Troubleshooting](troubleshooting.md).
