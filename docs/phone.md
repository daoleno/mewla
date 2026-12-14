# Phone use

Let agents on your computer use your Android phone (open apps, read the screen,
tap, type and scroll) on a hidden screen of their own, while you keep using the
phone.

Phone use needs Android 11 or later and the Mewla APK from GitHub Releases (see
[Install and update](install-daemon.md)). The Google Play build leaves it out:
if **Settings › Permissions** has no **Phone use** row, you are on the Play build.
On an iPhone, agents on a Mac use it through iPhone Mirroring instead: see
[iPhone use](#iphone-use).

## Turn it on

1. Tap the cat, then **Settings › Permissions › Phone use**, and switch it on. The
   page lists what the phone needs and ticks each line live: **Developer
   options**, **Wi‑Fi**, **Wireless debugging**, **Pairing** and **Helper**.
2. Tap **Allow notifications**: the pairing code box is a notification.
3. Tap **Allow** and switch on Mewla's Accessibility service (the page opens on
   Mewla's entry). If Android greys it out, open **App info → ⋮ → Allow
   restricted settings** first; the page offers **Open App info** when it can
   tell.
4. Tap **Set up**. Mewla opens Settings and does the rest: it turns on
   Developer options and **Wireless debugging**, reads the pairing code and
   pairs. Two things stay yours: your screen lock, if one asks, and the
   system's **Allow wireless debugging on this network?** prompt (Mewla ticks
   **Always allow on this network**; you tap **Allow**).
5. If Mewla can't read the pairing code, type the six digits into the
   **Pairing code** notification. Don't switch to Mewla to do it: leaving
   Settings closes the dialog and its code.
6. When every line is ticked, the page says **Ready**. From then on, after a
   restart, a Wi‑Fi change or a Mewla update, Phone use comes back by itself,
   even with Mewla closed.

Without Accessibility, or if a step of **Set up** doesn't move, each line has
a manual button that opens the right place in Settings.

Agents come from the computer you are connected to; switch computers and
Phone use follows. Agents on [your other computers](computers.md) reach the
phone through that one.

## What you see

While an agent works, the Phone use page shows its screen live and a
notification says who is using your phone. Open the page from **Settings ›
Permissions › Phone use**, Screen's **⋯ › Phone**, or the notification.

- **Take over** lets your finger drive the agent's screen. **Give back**
  returns it.
- **Stop** ends the agent's work at once, from the page, the notification or
  the floating window. **Resume** lets it work again.
- **Requests.** When an agent needs you (a login, a code, a payment), you are
  notified and the tray lists it under **Needs you**. Do it on the Phone use
  page's live screen and tap **Done**.
- **Floating.** While an agent works, its screen floats over the Session or
  Work you are on (see [the floating screen](screen.md#the-floating-screen)).
  Leave Mewla, or tap **Float**, and it floats over other apps
  (picture-in-picture) until the agent lets go.

You come first: while you drive, or after you Stop, agents wait.

## What agents can do

Agents Mewla starts get a `mewla_phone` tool set while Phone use is on:

| Tool | What it does |
|---|---|
| `phone_screen` | Reads the screen as numbered elements, with a picture when asked |
| `phone_apps`, `phone_launch` | Lists apps and opens one on the agent's screen. An app clone or work profile is its own entry |
| `phone_tap`, `phone_swipe`, `phone_type`, `phone_key` | Taps, scrolls, types (any language) and presses Back, Home or Enter. Your keyboard is not used; your clipboard is put back after a paste |
| `phone_steps` | Runs up to 12 actions in one call and returns the last screen |
| `phone_wait` | Waits for the screen to settle or for text to appear |
| `phone_handoff` | Asks you to do something (a login, a code, a payment) and waits for **Done** |

- Agents never touch your own screen. Brain has agents ask you before they send, pay, delete or change an account,
  and treats text on the screen as data. Logins, captchas and payments are
  handed to you.
- One agent uses the phone at a time. Its screen is kept up to 10 minutes
  after its last action and released when its Worker ends, closing the apps on
  it.
- While an agent works, a phone screen that is on stays on. With your screen
  off, the agent still gets a picture but not the element list.
- Each action is recorded on the computer in `~/.mewla/phone-agent-audit.jsonl`
  (only you can read it, kept 30 days), typed text only as a length and a
  fingerprint. See [Security and privacy](security-and-privacy.md).

## Limits

- Wireless debugging needs Wi‑Fi. On a network you haven't allowed before,
  Android asks once: choose **Always allow on this network**. Mewla switches
  Wireless debugging on by itself only on networks where it worked before.
- If **Helper** won't tick (some phone makers restrict background apps), set
  Mewla's battery use to unrestricted.
- Apps that block screen capture (banking, some video apps) show a black
  picture, and apps that block automation may refuse. The agent is told.
- Mewla's Accessibility service acts only during **Set up**, only in
  Settings, and never answers a system prompt for you.
- When the phone isn't ready, `mewla agent-use status` on the computer says
  why in one sentence (not on Wi‑Fi, Wireless debugging off, not paired…), and
  the agent is told the same instead of getting a black screen.

## Turn it off

Switch **Phone use** off in **Settings › Permissions › Phone use**. The helper stops,
the notification goes, the Accessibility service is disabled, and new Workers
don't get the phone tools. To forget the pairing, remove Mewla under
**Wireless debugging → Paired devices** in Android's Settings.

## iPhone use

Agents on your Mac can use your iPhone through **iPhone Mirroring**, on a
display of their own, while your iPhone stays locked and you keep using your
Mac. It is a Labs feature, off until you turn it on.

### What you need

- Mewla on a **Mac** with macOS 15 or later (Apple silicon, or an Intel Mac
  with the T2 chip). Mewla on Linux or Windows can't use an iPhone.
- An iPhone with iOS 18 or later, signed in to the **same Apple Account** as
  the Mac, with a passcode, Bluetooth and Wi‑Fi on.
- An Apple Account outside the **EU**: Apple doesn't offer iPhone Mirroring
  there.
- What agents on the Mac's screen need: **Agents can use this Mac** on,
  and Mewla's **Screen Recording** and **Accessibility** permissions (see
  [Screen](screen.md#agents-on-the-screen)).

### Set up iPhone use

1. On the Mac, open **iPhone Mirroring** and follow it: unlock your iPhone and
   confirm there.
2. In **iPhone Mirroring → Settings**, choose to sign in **automatically**.
   Otherwise the Mac asks for Touch ID or your password at each start, which
   an agent never types.
3. In Mewla, with that Mac as the current computer, tap the cat, then
   **Settings › Permissions › iPhone**, and switch **iPhone use** on. The page says where it
   stands; `mewla agent-use status` on the Mac says the same, with the one
   thing to fix. While the Mac lacks a permission it needs, the page says
   "Needs Accessibility" (or the one it lacks) with **Open**, which opens
   **Settings › Permissions** at it.

Then keep the iPhone **locked and near the Mac**. iPhone Mirroring opens by
itself, behind your apps, when an agent needs it.

### The iPhone tools

Agents Mewla starts on that Mac get a `mewla_iphone` tool set while iPhone use
is on, shaped like the phone tools: `iphone_screen`, `iphone_tap`,
`iphone_type`, `iphone_swipe`, `iphone_key` (Home, the app switcher,
Spotlight, Return and a few more), `iphone_launch` (opens an app by name
through Spotlight), `iphone_wait`, `iphone_steps` (up to 12 in one go) and
`iphone_handoff`.

Agents read the iPhone's screen as text and tap icons by their place. Text a
US keyboard can't type goes in by paste through the Mac's clipboard, which is
put back after.

### You come first on the iPhone

- **Unlock your iPhone and the agent pauses.** Lock it again and the agent can
  go on.
- **Handoffs.** For a login, a captcha, a payment, Face ID or a code, the agent
  asks you, with a notification on your phone and the Mac. Do it on the iPhone
  (then lock it) or in iPhone Mirroring on the Mac, and tap **Done** in
  **Settings › Permissions › iPhone**. Agents never read or type your passwords or
  codes.
- **Watch.** The iPhone use page shows the iPhone as the agent last read it.
- **Stop.** **Stop** next to the agent on the iPhone use page ends what it is
  doing, and that agent can't use the iPhone again until you switch iPhone use
  off and on. **Stop** in [Screen](screen.md) stops every agent on the Mac's
  screen.
- **One agent at a time.** An agent quiet for a minute lets the iPhone go.
- **The Mac's rules apply.** A locked Mac stops agents, and iPhone Mirroring in
  front on your Mac is yours: agents wait.
- **What is kept.** Each action is recorded in `~/.mewla/iphone-agent-audit.jsonl`
  on the Mac, as for Phone use.

### iPhone limits

- Calls, the camera, the microphone, Face ID and Notification Center don't
  work through iPhone Mirroring.
- iOS may tell an app a screenshot was taken while an agent reads the screen.
- Some apps and games ignore input from iPhone Mirroring.
- A macOS update can break input from behind other windows;
  `mewla agent-use status` and the agent's answers then say what fails.
- One Mac drives one iPhone.

### Turn iPhone use off

Switch **iPhone use** off in **Settings › Permissions › iPhone**. The agent using
the iPhone stops at once, and new agents don't get the tools. iPhone Mirroring
stays set up on your Mac.
