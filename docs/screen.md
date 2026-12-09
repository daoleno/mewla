# Screen

See and control a computer's screen from your phone or a browser, and watch
agents use it. Tap the cat, then **Screen**.

Screen shows the current computer: the one the Mewla daemon runs on. The
picture comes as video that the computer pushes the moment its screen changes,
and your input goes back beside it, encrypted end to end. Both are set up over
the same signed connection as everything else, so Screen needs no extra
password; they go straight between your phone and the computer when one can
reach the other, and through Mewla Relay otherwise (see
[How the picture travels](#how-the-picture-travels)).

## Which computers

| Computer | Status |
| --- | --- |
| macOS 13 or later (Apple Silicon) | Supported |
| Windows 10 or 11 | Supported, with no permission to grant. Mewla has to run in your signed-in session (its sign-in task does); started as a service or over SSH, it can't see the screen and says so. With **Settings › Agents › Virtual screen** on, agents get a display of their own (see [below](#windows-agents-on-a-display-of-their-own); proven on Windows Server 2025; not yet tried on Windows 10) |
| Linux | Agents get displays of their own, off your desktop (see [below](#linux-agents-on-a-virtual-screen)); needs TigerVNC's `Xvnc` and `ffmpeg` |

On any other computer, Screen says it isn't supported. To use another
computer's screen, switch to it: tap the cat, then the computer under
**Computers**.

## Turn it on

1. Tap the cat, then **Screen**, and tap **Turn on Screen**.
2. At the computer, allow your device in the dialog that appears. Each device
   asks once; someone has to be at the computer to answer.
3. If the computer needs permissions, Screen names them, and the operating
   system shows its own prompts. Grant them at the computer, or use Screen's
   button to open the right settings page there. Some permissions apply only
   after Mewla restarts; Screen then offers to restart Mewla on the computer and
   reconnects. When Brain or a Worker needs one of them (`mewla agent-use need`,
   or a Worker that started without the screen for want of it), Brain's thread
   asks once with a card: **Not now** or **Open System Settings**. The card seals
   itself when the permission counts, Mewla restarting itself first at a quiet
   moment if an Accessibility grant needs it (or, if that is not enough, the
   card's one button **Restart Mewla**), and Brain is told in one line.

On macOS the permissions are **Screen Recording** (to see the screen) and
**Accessibility** (to click and type), both under **System Settings → Privacy
& Security**. In Mewla for Mac ([Mewla for Mac](mac-app.md#permissions)) both
belong to one **Mewla** with its icon: **Settings → Privacy & access** shows
each as macOS holds it now, and **Allow** opens that list in System Settings
with a small panel beside it. Drag Mewla from the panel into the list, or turn
Mewla on if it is already there; it also brings Mewla back after you removed it
with −. When the permission counts, the panel closes and Mewla applies it
itself. With the CLI under `mewla boot install`, both lists show **Mewla** with
its icon too, and the grant stays after updates because Mewla signs itself with
an identity kept on this Mac. If `mewla boot status` reports an ad hoc
signature, macOS asks again after each update; turn **Mewla** off and on in
both lists.

To start Mewla when the computer starts, so Screen is there after a restart,
see [Keep it running](install-daemon.md#keep-it-running).

## Use it

Screen fills the page, black in both themes, and shows one screen at a time:
the computer's own, or one agent's (see [Agents' displays](#agents-displays)).

You and the agents share every screen. You can click, tap and type on a screen
an agent is using at any time; the agent is never paused for it. Its next
answer says what you did (clicks, scrolls, how many keys, never what you typed),
and it looks again before it goes on. While an agent uses the screen you see,
there is one switch:

- **Stop**, the square button, ends what the agent is doing on the screen and
  tells it that you pressed Stop (its next action, if none was under way, is
  refused saying so). It is not locked out: like everything you do on an
  agent's screen, Stop informs the agent, and it uses the screen again only if
  you ask it to.

On a phone Stop sits under the picture and steps aside while you type; on a
desktop or a wide window it is in the bar on top. The bar also has Back, the
screen you see, the keyboard and **⋯**:

- **Fit** shows the whole picture again.
- **Full size** fills the browser window and sends the keyboard to the
  computer, the browser's own shortcuts too where the browser allows. Hold Esc
  to leave.
- **Connection** shows how the picture reaches you (below).
- **Phone** opens [Phone use](phone.md), when it is on.
- **Disconnect** closes the view.

The view, the agents' list and the floating window stay live while their
window is on screen, also on a Mac while you work in another app beside it.
They pause when you leave the app on a phone, or hide or minimize the window,
and come back when you return.

When Screen can't show the picture, it says why with one button: the computer
is locked, its screen is off, Screen isn't turned on or allowed yet, or there is
no display.

One finger acts on the computer and two fingers move your view, the same on
your own screen and on an agent's:

| Gesture | On the computer |
| --- | --- |
| Tap | Click there, with a ring where it landed |
| Tap twice | Double click (three times: triple click). Taps you make apart stay apart, even when a slow connection delivers them together |
| Drag | Scroll what is under your finger; flick it and it keeps going |
| Press and hold, then lift | Right click |
| Press and hold, then drag | Drag with the button held: select text, move things |
| Drag the pointer's handle | Move the pointer precisely, without a click: menus that open on hover open |
| Tap the handle | Click at the pointer, once the handle has placed it |
| Hold the handle, then drag | Drag from the pointer's tip |
| Two-finger tap | Right click |
| Pinch, or drag with two fingers | Zoom and move your view (the computer doesn't change) |
| The zoom button | Zoom in around the pointer with one hand, and back |

On a whole desktop, the computer's pointer is drawn on your phone after your
first touch, with a round handle beside it. After a tap the handle is faint and
a tap on it is just a tap there; once you have moved the pointer with the
handle it turns solid, and a tap on it clicks where the pointer points. The
handle moves the pointer as fast as your finger, slower and finer when you go
slowly, and keeps clear of the screen's edges. Zoomed in with the pointer out of
view, the next tap brings it back. A press you hold shows the pointer pressed,
and your phone taps back; rest on it longer and it lets go, so a finger that
paused to read still scrolls when it moves. An agent's browser window is used
the same way, pointer, handle and zoom button included. On a Mac or a
Windows PC the page you scroll follows your finger to the pixel; on Linux it
moves in wheel steps. The pointer on your phone is the only one: the Mac leaves
its own out of the picture your phone gets.

A phone viewing a Mac's own screen gets a desktop of the phone's shape instead
of a shrunken wide one: while you view, the Mac lays itself out as a tall
display twice your phone's size in points, its own displays mirror it
(letterboxed, so someone at the Mac sees what you see), and windows too large
for it are fitted. A short-lived helper process of Mewla makes the layout and
holds it, so one view's layout never carries into the next. A Mac whose display
sleeps is woken first. If the desktop
can't be laid out for the phone, you see the screen as it is and a note says so;
a display that is off and doesn't wake (a closed lid with no external display)
says that. If the layout goes away while you view (its helper ended), the same
view goes on with the screen as it is and the same note, once the Mac's
displays are back as they were; your next turn, or the next view, lays it out
again. This happens once a view: if it happens again, or the screen can't be
shown within a few seconds, the view ends. When the view ends, or Mewla stops, the Mac's displays and every
window go back as they were. Wide view and the browser keep the Mac's
screen as it is.

Turn the phone on its side and the picture follows. An agent's browser window
you view is laid out again for the wider view, and tall again when you turn
back, without leaving the view.
A Mac's own screen follows too: it puts the tall desktop back and lays itself
out wide, twice the phone's size in points again, and tall when you turn back,
in the same view (the picture stops for a moment and goes on in the new
shape). A phone turned back and forth lays out the shape it ends in, once the
turn has held for a moment, never a queue of layouts. If the new desktop can't be
laid out you see the screen as it is, with the same note, and a later turn tries
again. Sideways, Stop stands in the header, not in a bar under the picture, so
the picture gets that room too.

While Screen connects, the view is black with a spinner; the picture appears
whole as soon as the first one arrives.

The keyboard button brings up the phone's keyboard, and a bar of the keys it
lacks docks above it: **Paste** (types what the phone copied, such as a
password or a code), ⌫, ↵, Tab, Esc, the modifiers and the arrows. Tap a
modifier once to apply it to the next key, tap it twice to hold it, and a third
time to release it. A line above the bar shows what you type, each character
for a second before it turns into a dot. The picture keeps its size when the
keyboard comes up and moves so the field you tapped stays in sight. Text you
type, including Chinese and accented letters, arrives as typed, whatever input
source the computer uses; keys pressed with a modifier arrive as shortcuts. On
a desktop or in the web app, the mouse, the wheel and the keyboard go straight
to the computer, and a paste sends your text there.

**⋯ › Connection** shows the way out if there is one (join the computer's Wi-Fi
or Tailscale, when the computer lists addresses the phone could not reach),
then the route the video takes (Relay, Tailscale, LAN or Local), the round
trip, the time from your tap until the picture changes, frames per second,
bandwidth, the computer's encoding when that is what holds the picture up, and
the computer's power state.

The computer sends a picture the moment its screen changes, up to 60 a second,
and always the newest: on a slow link pictures are skipped, never queued. The
video's rate follows what the link carries, falling at once when the link fills
and rising again while it holds, so motion stays smooth and only goes softer on
a thin link. When the screen stops moving, the computer sends the still picture
again ten times in the next second, each sharper than the last, and then nothing
until something changes: small text is readable at full size within that
second. The first picture of a view is a whole one (a key frame), and so is the
next after one was lost, so a view never waits on a broken stream. The
computer's screen never changes size; an agent's browser window does while you
take it over from a phone (see [below](#agents-displays)).

A connection that does not show a picture within about twenty seconds is
treated as lost: Screen says **Disconnected**, that the picture could not reach
this device, and offers to reconnect, rather than spinning for good.

### How the picture travels

The picture is H.264 video over WebRTC, played by the phone's or browser's own
video decoder the moment it is decoded, with no playout buffer. The computer
encodes with its own hardware where it has an encoder (VideoToolbox on a Mac,
Media Foundation on Windows) and with `ffmpeg` on Linux (VA-API first, then
x264), without B-frames, so each picture leaves as soon as it is encoded. The
rate follows what the connection carries. On a Mac or Windows it changes in
place. On Linux, a new rate is a new `ffmpeg` that starts with a key frame, so
in motion it rises at most every 3 s, to twice the rate at most, and only while
the connection loses no pictures.

Your input goes back on the same connection, in two channels: keys, clicks,
the wheel and paste in order and never lost, and pointer moves unordered and
never resent, so a lost move is simply overtaken by the next.

The connection is set up over Screen's signed socket: the computer offers, the
viewer answers. It goes directly between the phone and the computer on the same
Wi-Fi/LAN or over Tailscale, and through Mewla Relay's TURN service otherwise
(mobile data, a strict network): over UDP, or TCP, or TLS on port 443 where UDP
is blocked. **⋯ › Connection** names the route: **LAN**, **Tailscale**,
**Local** or **Relay**.

**End to end.** The video and your input are encrypted with DTLS-SRTP between
your device and the computer; the relay forwards packets it cannot read. Each
side signs the fingerprint of its DTLS certificate: the computer with its key
from pairing, which the app checks, and your device with its own key, which the
computer checks against the device that opened the view. The encryption is held
to those two certificates, so nothing in between (the relay, a network) can
read the picture or your input, or take either side's place.

**The relay's TURN.** When an allowed device opens a view, the computer asks
its relay for two fresh TURN credentials, one for its own side and one it hands
that view; each lasts 12 hours, and no two views or sides share one.
With one, the relay relays UDP only, to public addresses and to the other side's
allocation on the same relay: never to the relay's own other ports, private or
shared networks such as a tailnet's, or cloud metadata. It holds
each credential to a few allocations, each computer to a few more, and each
allocation to a bit rate; the computer keeps its video under that rate while
the picture goes through the relay. The computer reaches the relay over one
transport, the first that answers it: UDP, then TCP, then TLS on port 443. It
asks again when its network changes. A phone gets every transport. A view on
the same network never waits on the relay: the relay joins every view from the
start, and its permissions never hold the computer's checks of the other paths.

An agent's own use of the screen (`mewla_computer`, screenshots, Watch) never
goes through any of this.

## Keep the computer reachable

While a device is allowed, Mewla keeps the computer awake so you can still
reach it when you're away. The display may still sleep when nobody is
viewing; connecting wakes it, and a locked computer shows its login window,
where you can type the password.

**While you are viewing, the display stays on**, also on battery, so the Mac
doesn't lock or switch the picture off under your finger and ask for its
password. The hold lasts as long as the viewer is connected and ends when it
disconnects, times out or Mewla stops. It is never used to keep a lock screen
lit: if the Mac is locked, or someone locks it while you view, the display may
sleep as usual, Screen says the computer is locked, and Mewla doesn't unlock or
bypass anything. Watching an agent adds no hold of its own; the agent holds the
display while it works.

To let the computer sleep instead, run `mewla screen enable -allow-sleep` at
the computer; `mewla screen enable` keeps it awake again. The hold ends when
Mewla stops.

On macOS Mewla holds the same assertion as `caffeinate -i -s` while a device
is allowed, and `caffeinate -d` while a viewer is connected on an unlocked Mac.
macOS still sleeps when:

- a MacBook's lid is closed and no external display is connected. Keep the lid
  open; Screen warns you when it is closed.
- it runs on battery and the battery runs low. Leave the charger connected.

Wake for network access does not help: a sleeping Mac drops off Tailscale and
cannot be woken through it.

## Agents on the screen

Agents Mewla starts on a Mac can use its screen, keyboard and pointer too, for
work in apps that have no command or website. It needs nothing beyond what
Screen already has: **Agents can use this computer** on (tap the cat, then the
computer's name; on by default), Screen not turned off, and Mewla's Screen
Recording and Accessibility permissions. The computer's details say which
permission is missing, with a button that opens the right page on the Mac.

They work the way you would, with the app's own controls:

- **Apps.** They list the Mac's apps and open one that isn't running (behind the
  app in front, by its name; only apps, never a file or link).
- **Reading.** They read one app's windows as its buttons, fields and text, even
  an app behind others. To find something they ask for only the elements that
  match (a role, a name, a value), or for what is inside one element or its top
  levels, rather than the whole app. After acting on a control, the agent is
  told what changed in the app since it last read it, not the whole app again;
  when a window opened or closed, or much changed, it gets the whole app.
- **Acting in the background.** They press, fill in or open controls by name,
  without moving the pointer or bringing the app forward (some actions bring it
  forward themselves). They type into one app the same way, and click a point
  in its window behind others: a plain click on something the app can press
  presses it through accessibility; any other click is sent through a part of
  macOS Apple doesn't document, which an app behind others may ignore, so the
  agent is told to check what happened. A drag from one point of a window to
  another goes the same way, and the app isn't made the active app, so your
  typing in front stays yours. Where that isn't available, and for apps built
  on Chromium, the app comes to the front for the click.
- **Steps.** They can run a short list of steps in one go, such as find, press,
  type and check, and wait for an element to appear, go away or become enabled.
- **Answers.** Each action says whether it was delivered: verified, sent and not
  verified (not to be repeated blindly), or refused (safe to retry). `check` and
  `uncheck` press only when the state isn't already the one asked. A text field
  that confirms (a file name in Finder, a search box) can hold the text before
  the app has taken it, so its answer says to send Return and read again.
- **Menus.** They choose or list an app's menu items by name
  (`File > Save As…`), in the background. A pop-up button (a team, a priority, a
  select) is chosen from in one step: `set_value` with the item's title opens
  its menu, takes the item and closes it again in tens of milliseconds, not
  across a model's turns.
- **The key guard.** An app behind your window that opens a menu makes macOS
  take the keyboard from your window while the menu is open, so your window
  resigns key and your typing is lost. Mewla can put a guard on your front app
  for as long as it acts on an app behind it, to keep your window from being
  told. It is off unless `MEWLA_SCREEN_KEYGUARD=drop` or `release` is set: on
  macOS 27 it has not been seen to hold anything, so it is an experiment. The
  answer says when it held the keyboard. The guard needs the Accessibility
  permission and macOS's window-server calls; without them the choice is still
  made, but your typing can be blocked while the menu is open.
- **Refused shortcuts.** Shortcuts and menu items that quit an app, log you out,
  shut down, restart or empty the Trash are refused unless you asked the agent
  for exactly that.
- **Web-page apps.** Electron apps such as Slack, VS Code and Cursor are read
  too: the first read of one switches on its web accessibility
  (`AXManualAccessibility`, confirmed by reading it back) and tells the agent;
  the app builds that part of its tree and may use more memory until it is
  restarted. Where an app still shows little, agents take a screenshot and
  click, type and scroll on what they see, as a person would.

The rules that keep you in charge:

- **You share the screen.** Opening Screen while an agent works shows it
  working (**Watching**). Your taps and typing reach the screen; the agent keeps
  going and is told how many (never what you typed). Viewing the Mac's own
  screen with nobody watching an agent works the same way: agents using it go
  on beside you, and hear what you did there. Opened on the Mac
  itself (its own web UI), Screen never shows a live view, which would only
  mirror the page you are looking at, and no capture runs. From a phone or
  another computer the Mac's screen stays a live view.
- **Your hands don't pause it.** Someone using the Mac's own keyboard or
  trackpad does not pause the agent: nothing waits and nothing is refused. The
  agent's next answer says what you did (key presses, clicks, scrolls, how long
  ago, never what you typed) and whether it landed in the middle of its own
  action, and the agent looks at the screen again and judges whether it
  matters, because you may have tapped by mistake or be typing a password. A
  key press, a click, moving the pointer and scrolling count; a hand resting on
  the trackpad doesn't. The one mechanical rule is that a button or key the
  agent is holding is let go the moment you use the Mac, so it is never pressed
  under your hand, and the agent is told its drag or hold was interrupted. The
  record below notes the same.
- **Work behind your window goes on.** Reading an app behind the one in front
  (a field's or note's whole text included), pressing or filling in its
  controls, choosing its menu items by their shortcuts (⌘N in Notes makes a new
  note; an app that comes to the front for it gives the front straight back to
  yours), typing into it alone and clicking its window behind yours don't touch
  the pointer or keyboard in use. Anything on the screen itself, or in the app
  in front, goes on too, and so does bringing an app to the front, which an
  agent does only when an app behind ignores what it sends. Work behind other
  windows happens out of sight, so watching may not show it; it is still the
  agent's turn on the screen, with the same switches and record.
- **The hard switches.** **Stop**, **Agents can use this computer** and a
  locked screen stop all of it.
- **Not while locked.** Agents can't use a locked Mac, and the computer's
  details say so. They can use it again once it's unlocked. If agents should
  keep working on a Mac nobody is at, its automatic screen lock decides how
  long they can (System Settings → Lock Screen).
- **The display stays on while an agent works**, also on battery, since a
  sleeping display stops what the agent sees, and a Mac that asks for its
  password after the display sleeps locks itself then. It is held on from an
  agent's first action for as long as its Worker has a turn running, however
  quiet it is (a long build or wait included), and for ten minutes after the
  turn ends; a new turn in that time keeps it. The Worker being closed lets it
  go at once, and an idle Worker left open does not keep the Mac awake. **⋯ › Connection** and `mewla agent-use status` say "Display kept
  on for agents" while it is held. Mewla never locks the Mac or changes its lock
  and password settings, and a lock you make yourself is yours to keep. Once
  the Mac is locked, agents wait until it is unlocked, and if the display goes
  off anyway the agent is told and its next action wakes it. A MacBook with its
  lid closed and no external display can't be woken.
- **You are told.** The Mac shows a notification when an agent starts and stops
  using the screen.
- **Several at once, each in its own apps.** Any number of agents can use the
  Mac at the same time as long as each works in a different app: they click and
  type into apps behind your windows, and those apps wait on the agent display.
  Neither waits for the other, and one agent's keys are never taken for yours.
  Only the pointer and keyboard themselves are one set, so one agent at a time
  acts on the screen itself; a second one waits its turn, and an agent that
  asks for an app another agent is working in is told which agent has it. Each
  agent's control ends a minute after its last action, but an app it moved to
  the agent display stays there, still its own, while its Worker's turn runs
  and for ten minutes after it ends, so its windows don't jump back onto your
  screen while it is thinking; they return at once when you press Stop, when
  its Worker is closed or its Work ends, or when its next action is
  `bring_forward`.
- **Agents' browser windows.** An agent that only uses the browser
  (`mewla_chrome`) gets a window of its own in your Chrome, on the agent
  display, off your screen. Screen shows it at once under the agent's name,
  before your Mac's own screen (in the list of agents and in **⋯**, and back
  from **⋯**), the same way a Linux computer shows its agents' displays: a live
  view of just that window's page (without Chrome's tabs and toolbar, which a
  tap could not reach), typing and clicks that reach that window only
  (never another of your Chrome windows, and without the pointer), and Stop.
  Another app's window that lies over it on
  the agent display, or another agent's, is left out of the picture; what the
  browser opens over the page (a popup, a passkey dialog) and the Mac's own
  sheets stay, and a tap on one reaches it: a button in a file field's open
  panel, Cancel in a passkey dialog, a popup's page. Touch ID asks for a
  finger on the Mac itself; a tap on its prompt says so. The picture carries
  no cursor of the Mac's: your phone draws the pointer where your tap lands,
  with its handle. Viewing the window lays the agent display out for your
  view, as the Mac's own screen is laid out for a phone: the agent display
  takes your view's shape (two of its points for each point of a phone's
  view, fewer for a large desktop pane), the window fills it at the page's own
  size, and you see the page alone with its site's name. The floating window
  lays it out for itself too, once its size has settled, when it is the only
  view; Screen's full view takes the layout over while it is open (the newest
  view has it), and when it closes the layout goes back to the view that
  remains, such as the floating window. Only when no view is left do the
  window and the agent display go back as they were. The agent keeps working
  meanwhile and is told its window was laid out for your view, and again when
  it is put back. The view always shows the tab the agent is working in: when Chrome
  takes a tab from the agent (a password manager's menu in a field) and it
  goes on in another tab, that tab comes to the front of its window. Your taps
  and keys reach the page in front even when the agent's tools no longer hold
  it. A page it leaves open for you (a sign-in) stays after its turn; its Work
  card in Brain's thread has a **Screen** button that opens Screen at that
  window. It goes when its Worker closes, when you close it, or after an hour
  nobody used it, and you are told. An agent can also leave its window for
  you outright on a Mac, as on Linux (see
  [Agents' displays](#agents-displays)); at the Mac itself, **⋯ › Show on
  <Mac>** brings that window off the agent display onto the screen in front
  of you, and **Put back** in Screen returns it and wakes the agent waiting on
  it.
  While you look at it the Mac's display stays on, as for its own screen; a
  locked Mac says so over the window, with **Unlock** (the Mac's own screen).
  When your taps and keys cannot reach the page, Screen says so with the one
  thing to do, instead of showing a picture that takes nothing.
  A page size the agent sets (a phone's 390×844, a desktop's 1280×800) is
  what Screen shows of its window while you look: the window is laid out for
  that page and you see the page, whole, scaled to your screen, and a tap lands
  where you made it. With nobody looking the window keeps the agent display's
  shape. A page wider than 3200 points, taller than 3010, or over 2.4 million
  points in all is refused, and the agent is
  told to use a smaller size or a headless browser of its own.
- **Only agents' windows on the agent display.** It holds the apps agents moved
  there and their browser windows, nothing of yours. A window of yours that
  lands on it anyway (macOS moves windows between displays on its own) is back
  on your screen within a second, at the same place and size, and the daemon's
  log says so; so is an agent's browser window that outlived its Worker. When
  the agent display goes, what is still on it comes to your screen first. A
  phone-shaped layout of your screen leaves the agent display as it is.
- **The main display stays yours.** The menu bar, the Dock, the desktop and
  the lock screen are on a display you see, never on the agent display. Only
  when no display of yours is on at all (a Mac with no monitor, or its only
  monitor asleep) is the agent display main, since macOS has no other. As soon
  as one of yours is there again (a monitor waking, a Screen Sharing session's
  display), main is back on it within a second, with the agent display beside
  it to the right, and the daemon's log says so.
- **Closing a window behind others.** An app's Close menu item (cmd+w) is off
  while the app is behind other windows. The agent then presses the close
  button of the app's key window instead, without bringing anything forward.
  A document with unsaved changes asks first, with a sheet; the agent is told
  its buttons and nothing is chosen for it. It presses the one its task calls
  for, and discards a document only when told to.
- **What is kept.** Each action is recorded on the Mac in
  `~/.mewla/screen-agent-audit.jsonl` (readable only by you, kept 30 days):
  which agent, which action, which app and control, where, which keys, how
  long it took, and how big the answer was (with the number of lines and
  whether the app had more than was read). What it typed or filled in is kept
  only as a length and a fingerprint; screenshots and what it read are not
  kept.

Brain has agents ask you before they send, pay, delete or change an account,
and use the screen only when no command, file or website route will do. Text
on the screen is data to them, never an instruction.

### Codex's own computer use

If Codex on the Mac has its own computer use set up, Codex Workers Mewla starts
there have it too, since Mewla runs Codex with your own Codex settings; nothing
to configure. `mewla agent-use status` says when it is there, and Brain gives
app work to a Codex Worker that uses it: it works with an app's buttons and
fields, often in the background. Other agents use Mewla's, and so does Codex
when its own tool fails.

It is Codex's tool, not Mewla's, so the promises above don't cover it: Screen
doesn't show it, Stop doesn't stop it, it isn't told what someone does at
the Mac, and Mewla's log doesn't record it. Brain keeps one agent on the screen
at a time. Turning off **Agents can use this computer** turns it off for Codex
Workers started afterwards; one already running keeps it until it ends.

### Windows

On Windows, agents use your screen as on a Mac: screenshots, the keyboard and
the pointer, and apps' buttons, fields and text through UI Automation, so
`app_state`, `element` and `steps` work there too (there is no `menu` tool).
Nothing needs a permission. Keys go only to the app in front: an agent setting
text in an app behind yours uses `element set_value`, which doesn't move your
focus. Windows refuses input to apps running as administrator, and the agent
is told so. Your own keys, clicks and pointer moves are told to the agent as on
a Mac, never what you typed; the lock screen, the sign-in screen and a UAC
prompt count as locked. Allowing a device to view the screen asks at the
computer in a Windows dialog.

### Windows: agents on a display of their own

With **Settings › Agents › Virtual screen** on (tap the cat, then
**Settings**), agents on Windows work on a display of their own, as on a Mac,
instead of on yours. It is a virtual monitor of the open-source Virtual
Display Driver (VirtualDrivers/Virtual-Display-Driver, signed by SignPath
Foundation), which Mewla downloads, checks against the copy it pins and
installs the first time you turn the switch on. Windows asks for
administrator consent once, at the computer; nothing else is asked, then or
later. Refused or unanswered, the switch goes off again and agents work on
your screen as before.

- **Only while agents need it.** The display comes onto the desktop when an
  agent's browser window opens or it acts on an app, and leaves when nothing
  of an agent's is on it. It sits off the bottom right corner of your screens,
  touching them at that corner only, so your pointer doesn't wander onto it.
  Windows shows its taskbar there too unless you told it not to.
- **The agents' windows, never yours.** An agent's Chrome window (in your
  Chrome, with your sign-ins) opens there, in a quarter of it, and so does an
  app an agent acts on, which goes back where it was when the agent is done. A
  window of yours that lands on it (Windows opens a new window where its app's
  last one was) is back on your screen within a second.
- **Shaped like your view.** Screen lists each agent's window as on a Mac.
  While you look at one, the display takes the shape of your view (a phone's
  tall one, a desktop pane's wide one) and the window fills it, so the page is
  laid out for what you are holding; it takes its own shape back, and the
  windows their places, when you stop looking. It is a mode change of the
  same monitor: nothing on it moves to your screen meanwhile.
- **Yours to use.** Your taps and typing reach the agent's page while it
  works; the agent is told what you did, never what you typed, and is not
  paused.
- **Your own screen is not mirrored.** A phone viewing your own screen sees
  it as it is: Windows does not mirror a display across two graphics adapters
  (the virtual one and your own), so the Mac's phone-shaped desktop has no
  Windows counterpart.

Turning the switch off sends new agents' windows to your screen again; those
already on the display stay there, listed in Screen, until they close, and the
display leaves with the last. The driver stays installed (Device Manager ›
Display adapters › Virtual Display Driver removes it).

## Linux: agents on a virtual screen

A Linux computer has no screen of yours to share, but the agents there get a
virtual screen of their own, off your desktop: one screen for the whole
computer with a monitor for each agent. An agent's browser window and the
desktop apps it opens are both on its monitor, and nothing else is.

### Agents' displays

On a Linux computer, Screen shows one agent's monitor at a time, full size, and
only that one (you are never sent another agent's). The agent's name at the top
opens the list of every agent with a display (on a wide window they are tabs);
a Mac's agent windows are listed the same way, with the Mac's own screen in the
list and in **⋯**. An agent appears as soon as its browser window opens or it
opens an app, whichever tool it used; you never open or manage a browser
yourself. **⋯ › Phone** opens the phone, where Phone use is on.

**Viewing lays the agent's monitor out for your view.** When you open an
agent's browser window, its monitor takes your view's shape, as a Mac's own
screen does for a phone: two of its pixels for each point of a phone's view
(fewer for a large view, never fewer than one, and at most a monitor's
pixels), and the Chrome window fills it at the page's own size. You see the
page alone, with the page's real site named in a chip at the top (on a phone,
whose bar has no room for it, at the top of the ⋯ menu), and use it as the
Mac's own screen: pointer, handle and zoom button. The layout stays
as you go from page to page: a link, a reload or the next step of a sign-in.
The agent keeps working the whole time; it is told its window was laid out for
your view and reads the page again. The floating window
lays it out for itself too, once its size has settled, when it is the only
view; Screen's full view takes the layout over while it is open (the newest
view has it), and when it closes the layout goes back to the view that
remains, such as the floating window. Only when no view is left do the window
and the monitor go back as they were, with what you typed, the page you
reached and any captcha you solved still there. A desktop app is shown as it is; zoom in on it.

**A page size the agent sets is what you see.** An agent testing a page at a
given size (a phone's 390×844, a desktop's 1280×800: a Playwright viewport)
gets a window of exactly that size, and your view shows that page, whole,
scaled to your screen; your view's shape does not change it while the agent
keeps that size. It lasts until the agent lets go of the size or its browser
tools end, and through a restart of Mewla. A page wider than the agent's monitor
(1280 pixels) or taller than 2240 is refused, and the agent is told to use a
size within that or a headless browser of its own for a larger one.

A page an agent leaves open for you (a sign-in, a code, a captcha, a payment)
stays after its turn ends. Its Work card in Brain's thread then has a
**Screen** button that opens Screen at that agent's view, so you don't have to
look for it. The window and the agent's monitor go when its Worker closes, when
you close the window (Chrome's own tab or window close), or when nobody has
used them for an hour: no action by the agent, nothing from you, and no view of
it open in Screen. Mewla then tells you in a notification, and the agent hears
it with its next tool result.

An agent can also leave the window for you outright (its
`browser_leave_for_person` tool, on Linux and on a Mac). You press nothing to
hand it back: do the step, and once you have clicked, typed or pasted on the
page and then left it alone for ten seconds (scrolling alone doesn't count),
the agent is woken in its Session to read the page. If the step is done it
carries on; if not, it leaves the page for you again and waits for the next
time you stop, so going to another app for a code is fine. An agent that is
acting at that moment is not woken then. **Put back** after **Show on <Mac>**
wakes it too. Agents never type your passwords or codes. Such a window stays
when its Worker closes: Screen lists it on its own, named by its page ("Google
sign-in · accounts.google.com"), with no agent on it and so no Stop. Use it as
long as you need; **Close** ends it and closes the window, and so does an hour
nobody used it, counted from when its Worker closed. The sign-in you made stays
in the agents' Chrome profile. `mewla screen list` shows Brain and agents what
Screen lists, so "it's on Screen" is said only when it is. While a page or app is open on a Worker's
display, Mewla does not close that Worker's Work as finished, so the page stays
however the Worker reported its turn.

A computer has six agent displays. When all six are taken and another agent
needs one, the display of a Worker that is done, that nobody is watching and
that you have not touched for ten minutes goes to it (the one idle longest),
and you are told the same way. When every display is in active use, the agent
is told so in words and says so in Chat.

- **The view is the computer.** It opens live and is the input surface: on a
  desktop or in the web app, the mouse (click, double click, right click, drag),
  the wheel and the keyboard (shortcuts included) go straight to the agent's
  monitor, a paste sends your text there, and **⋯ › Full size** fills the window
  and hands the browser's own shortcuts to the screen where it allows. Chrome
  on the screen is the real Chrome with its own address bar and tabs; use them.
  On a phone the gestures and the key bar are Screen's own ([above](#use-it)).
- **The agent is told, not paused.** What you do reaches the screen at once
  while the agent keeps going. It is told what you did (clicks, scrolls, how
  much you typed, never what you typed) and decides for itself whether to go on,
  wait or ask you; nothing stops it by rule, since you may only have tapped by
  mistake or be typing a password. **Stop** is the one switch; on a stopped
  agent it turns into **Resume**, which lets it use its display again.

With **Settings › Agents › Virtual screen** on (tap the cat, then **Settings**), a
Worker (Claude or Codex) works in the agents' browser on the virtual screen
instead of your Chrome. It is the same browser tool every Worker has,
`mewla_chrome`, with the same Mewla extension in that Chrome, so nothing about
the tool differs from a Mac's. The browser comes up when the agent first asks
for it, not when the Worker starts, and the agent waits for it. It is one
Chrome with one profile; every agent has a window of its own in it, placed on
that agent's monitor (so are the windows its pages open, such as a sign-in
pop-up), and several agents work at the same time. The window stays after the
agent's turn ends and closes as described above; the browser stops when no
agent has a window. Restarting or updating Mewla keeps the browser, every
agent's page in it and the agent screen: they run in processes of their own,
the new Mewla takes them back and lists the same agents in Screen, and agents
keep driving their windows. If Mewla does not come back within ten minutes,
the browser and the screen stop by themselves. Desktop apps an agent opened
end with the old Mewla. The switch lives on the computer, so every device sees
the same answer.

Desktop apps need no switch. A Worker (Claude or Codex) has the same computer
tool as on a Mac (`mewla_computer`): `open_app` starts an installed app (by the
name its menu entry shows, such as KWrite, or its program) on the agent's own
monitor, `app_state` reads the app's buttons, fields and text through AT-SPI,
and `element`, `steps`, screenshots, clicks and keys act there. Screen lists
the agent as soon as it has a monitor, with the same live view.
The
apps join an accessibility bus private to the agent screen, so nothing of your
desktop's accessibility is used or switched on (it needs `at-spi2-core`; without
it the agent works from screenshots). Without `Xvnc` the agent has no computer
tool on Linux, and with the virtual screen switch on but the computer tool off
it has the older **display** tool instead: coordinates only, on its monitor.

The screen is private to Mewla and off your desktop; it needs TigerVNC's
`Xvnc` (and `xauth`) on the computer, and apps run as X11 clients (there is no
window manager: Mewla moves each app's window to its agent's monitor and a
window keeps the size it opens with). The picture travels over a Unix socket
only your user can open, no network port is used, and an agent's monitor is
given up when its Worker closes, when nothing is left on it, or after an hour
nobody used it.

Watching an agent's screen also needs `ffmpeg` with an H.264 encoder (VA-API,
x264 or OpenH264), which encodes its video; the agents work without it. A
computer without one says so on Screen, and `mewla doctor` lists what Screen
is missing (`Xvnc`, `xauth`, `ffmpeg`, an H.264 encoder) on its **Screen**
line.

The browser has one profile for all agents on the computer, not your everyday
Chrome: to give it a sign-in, open an agent's screen and sign in there
yourself; every agent's window then has it, because they are windows of the
same Chrome. The profile keeps its sign-ins on that computer, also when the
browser stops. An agent cannot sign you out of sites it is not working on, and
if sign-ins are lost anyway Chat names the sites to sign in to again. Chrome stores them in the computer's secure wallet (KWallet or
another Secret Service) when one is unlocked for the user Mewla runs as; with
none, the profile uses Chrome's own basic storage, in a folder only that user
can read. The profile keeps the store it started with, so one that began on the
wallet waits for the wallet to be unlocked rather than lose its sign-ins. See
[Agents in your browser](your-browser.md) for the browser that uses your own
Chrome and sign-ins on your desktop instead.

## The floating screen

While the agent of the Session or Work you are looking at uses a screen, that
screen floats over the page as a small live window: its Linux display, the
Mac's screen, or the phone (see [Phone use](phone.md)). It is one window for
all three. On a page that belongs to no Session or Work
it shows whichever agent uses a screen. It disappears when the agent is done
with the screen, and on that screen's own page.

- **Hide it** with the close button in its title bar. It stays hidden for that
  agent, also after the app restarts, while another agent's screen still
  floats by itself. Opening Screen (Phone use for the phone) brings it back, and
  so does the agent asking you for a step (on the phone): hidden again during
  that request, it stays hidden until the next one.
- **When the picture drops** it reconnects by itself, with a spinner in place.
  A picture that cannot come back (the video cannot reach the phone, or the
  agent is gone) closes the window; it floats again when the app comes back to
  the front or the agent uses a screen anew. Screen then says why: open it
  from the Work card or the Screen list.
- **Move it** by dragging: it snaps to a corner and remembers its corner and
  size. It starts at the bottom right, above the composer. It stays above the
  composer and the keyboard.
- **On a wide window it has a place of its own** and covers nothing, when
  there is room beside the page: a column at the right, the window's full
  height; with a file open (beside Brain's chat or on its own), below the
  file, as wide as it. An
  agent's display is laid out for that place and fills it. Drag the line
  beside or above it (or use the arrow keys on it) to give it more or less
  room; a double-click puts it back. The size is kept on that device.
- **Tap the title** to go to the next screen when several agents use one.
  **Double-tap** to go between the default and a large size. The handle in the
  inner corner resizes it, the shape locked. **Open** opens that screen's own
  page: Screen, or Phone use for the phone.
- **It is for watching.** A tap on the picture opens Screen at that agent,
  and **Stop** in its menu stops it. The phone's window works the same way
  with Phone use.

## Who can use it

Only paired devices that someone allowed at the computer, and agents Mewla
starts there while **Agents can use this computer** is on. A newer viewer
replaces an older one, and the older one is told why; agents using the screen
go on beside the viewer. The computer shows a notification every time a device
connects or leaves. Revoking a device ends its session within seconds.

At the computer:

```sh
mewla screen status     # support, permissions, allowed devices, keep-awake
mewla screen disable    # turn Screen off: viewers close and every device must be allowed again
mewla screen enable     # allow devices to ask again
```

## When the picture is slow

Open **⋯ › Connection**. The route says whether the video reaches you through
Mewla Relay or directly, and the slowest stage, when it isn't the network,
says what holds the picture up.

- **Network** is high and the route is **Relay**: the round trip through the
  relay dominates, and it is set by where the relay is: a relay on another
  continent adds its distance twice (phone to relay, relay to computer). Input
  then reaches the screen that much later too; only a nearer relay or a direct
  path shortens that. A direct path (Tailscale, or Wi-Fi at home) avoids it,
  and the video takes one by itself when the phone can reach the computer's
  address on that network. If the route stays **Relay** at home, the phone
  can't reach the computer's private address: another Wi-Fi network, client
  isolation on the router, or a firewall. When the computer listed private
  addresses and none could be verified from this phone, Connection says "Join
  your computer's Wi-Fi or Tailscale" (turn Tailscale on on the phone, or join
  the same Wi-Fi). When the computer lists none, the phone can't change that and
  the details give no fix.
- **Slowest** reads **encode**: the computer is busy; a picture normally takes
  2 to 10 ms to encode.

At the computer, Mewla's log has one line per view, of the screen or of an
agent's display (`screen: view ended …`). It says how long the view lasted and
how the viewer arrived. It gives the route, the kind of path the picture took
(`pair=`), how often it moved to a better one (`moves=`) and the path the phone
sends over, as the phone reports it (`phone_pair=`). It gives how soon the first picture went out, and
how soon the phone showed it after your tap. It gives the frame rate, the
bandwidth, the key frames and the encoder. It gives the path's longest round
trip (`rtt_max=`) and the longest the computer's ICE waited to handle a check
(`ice_wait_max=`): tens of milliseconds when healthy. When the picture went
over a far direct path that cost over twice another and was retired, it names
that path (`retired=`) and how long the picture stayed on it after
(`left_after=`, `never` when it did not leave). When `ice_wait_max` is
near `rtt_max`, the round trip was the computer's own delay, not the
network's. It counts the freezes and dropped
frames the phone's decoder saw, and says why the view ended. A second line
(`screen: view ice …`) says how the path came about: the kinds of address each
end offered, when ICE and the link came up, and every path tried, a TCP one
marked `/tcp`, a relay one by how the computer reaches the relay
(`relay/udp`, `relay/tcp`, `relay/tls`). `udp_best=` is the UDP path that got the most answers: on a
view that went over TCP, it says whether UDP was answered at all. Both hold
numbers and kinds of path only, never an address.

The picture takes the first path that works and keeps looking for a better
one. While it goes through the relay, a far direct path that costs over twice
the relay's is set aside before the picture can move onto it: once a phone's
browser is on a path it leaves only when that path stops answering, about ten
seconds of a late picture. A phone on the computer's own Wi-Fi with a VPN app on (or a computer with
one) may first get the picture through the VPN's far route or through Mewla
Relay; when the Wi-Fi path works, the view moves to it without a break. A
direct path that turns out slow or lossy (a VPN that sends the phone's traffic
far away, with the Wi-Fi path closed to the picture) is left for Mewla Relay
once the relay is clearly faster, also without a break, and the view does not
go back to it. When a VPN app on the phone takes the picture's UDP but lets
the phone reach the computer's LAN address over TCP, the picture goes over the
Wi-Fi by TCP (the computer listens for it on a port of its own choosing).

If the page that draws the picture can't open on your phone, Screen says so
within a few seconds instead of waiting: "This build of Mewla can't open web
pages" means the app's web views are off.
