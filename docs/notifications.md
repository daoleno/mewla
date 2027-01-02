# Notifications

What Mewla pings you about, and what stays on your phone while agents work.

## Turn them on

Allow notifications when the app asks: it asks once, the first time something
needs you while the app is open. To be asked sooner, tap **Enable** on the
banner in Calendar. If you declined, the banner's **Settings** opens the system
setting. If pushes never arrive, see
[Troubleshooting](troubleshooting.md#no-push-notifications).

## Push notifications

For individual agents, these are the alerts you can receive.

| State | Title | Priority |
| --- | --- | --- |
| Needs you | `<name> needs your OK` (or `has a question`, `needs you to sign in`) | High |
| Failed | `<name> failed` | High |
| Finished | `<name> finished` | Default |

The body of a **Needs you** push is one plain sentence, such as "Asks
permission to run a command: Prepare the release notes." It uses the agent's own
description of the call, or says what kind of thing it wants and on which
computer. It never carries the command; open the request to read it.

### A Worker's prompt goes to Brain first

Workers run without permission prompts, and Mewla answers the few Claude still
shows itself ([which and how](executors.md)). What is left, a question, a plan or
a prompt from a Worker in a mode that asks or under an `ask` rule of yours, is Brain's to answer within what the
Work's brief allows. Your phone stays quiet, including the live notification and
widgets. You get the push:

- at once, when Brain hands it to you (with Brain's reason), when Brain is not
  running, or when it is a sign-in;
- after 3 minutes without an answer.

Answered before then, nothing is sent. Answered after, the notification is taken
back (on iOS not while the app is force-quit). A Session you started yourself
has no Brain in front of it: its request is yours at once.

"Finished" means the Session ended, not that the task succeeded; open it to
check. Nothing is sent while an agent runs or for connection changes.

- No push for the Session you are looking at in the app, and no **Finished**
  while the app is open in front of you.
- One push per question: the same prompt redrawn or coming back after a daemon
  restart does not ping again.
- A newer push for a Session replaces the older one instead of stacking.
- Each Session push is a single attempt. A missed one is not retried; the state is
  still there when you open the app.

[Calendar](calendar.md) adds reminders and one push per finished Mewla action.

### When a model provider stops answering

If an agent family such as Claude keeps getting refused, your computer can alert
you even while Brain cannot answer. A sign-in or account problem, or a limit
with a retry time, gets one alert after three minutes. For other problems such
as timeouts, Mewla waits for another refusal at least 30 minutes into the outage.
If the provider answers in time, the phone stays quiet.

The alert says when work paused and when the provider expects to take requests
again, if known. Tap to open **Providers** on that computer. Switching providers
lets one waiting request try immediately. One minute after answers resume,
you get a recovery alert if the first alert went out. Your computer remembers
the alert across restarts and retries a failed send after five minutes.

### What a notification opens

| About | Opens |
| --- | --- |
| A question or an approval | Its **Needs you** row, open and ready to answer |
| A Session | That Session |
| Sessions that need you | Home, with the tray open |
| A Work | Work detail |
| A provider outage or recovery | **Providers** on the sending computer |
| A Calendar item | The item in Calendar |
| An earlier Brain thread | That thread, read-only, with **Current chat** to return |
| Another paired computer | Switches to that computer first |

Answering a question from the notification also closes its card in the app and
its **Needs you** row in the tray.

[Watch](watch.md) records every push, every push held back, and what you did
with it. What a push carries and who relays it is in
[Security and privacy](security-and-privacy.md).

## Live notification and widgets

While Workers run or a question waits, the phone shows it without opening the
app:

- **Android**: one ongoing notification. On Android 16 QPR1 and later, with
  **Live updates** allowed for Mewla, it becomes a status-bar chip and a pinned
  card. Home-screen widgets start at 2×2 and 4×2 and resize: narrow shows the
  one thing that matters now, wide shows as many rows as fit.
- **iOS**: a Live Activity in the Dynamic Island and on the Lock Screen.
  Home-screen widgets come in small, medium (three rows) and large (five rows)
  and need iOS 17.

They show:

- **The summary**, such as "1 needs you · 6 running": the counts of **Needs
  you** and **In progress** on the [Work page](brain-and-work.md#follow-the-work).
- **Needs you** first. Brain's question shows with up to three choices; tapping
  one opens the app and sends that answer once, if the question is still open.
- **Running** shows up to five active things. Standalone Sessions stay in All Sessions. A row shows "No progress since
  21:30" only when its Worker has been quiet for 20 minutes past what it
  announced.

With nothing running or waiting, they go away. One you dismiss stays away
until a new Worker starts or a new question arrives. They show the current
computer only.

### Share the counts with another app

On Android, another app on the phone can show how many things need you and how
many are in progress: a watch companion, a launcher, an automation app. It
reads these two numbers and when they were last true, nothing else: no titles,
questions or messages.

The app asks once, in Android's own dialog. Take it back in Android's settings,
under that app's permissions. No app reads anything until you allow it.

For the app's author (`ai.mewla` is Mewla's package):

- Declare and request `ai.mewla.permission.READ_COUNTS`, a runtime permission,
  and list `ai.mewla` under `<queries>`.
- Query `content://ai.mewla.counts/current`: one row of `needs_you`,
  `in_progress` and `as_of` (Unix milliseconds), or none while Mewla knows
  nothing. They are the current computer's.
- To be woken, declare an exported receiver for
  `ai.mewla.action.COUNTS_CHANGED`. The broadcast carries no numbers: query. A
  content observer or a content-triggered job works too.
- `as_of` moves at least every 15 minutes while something needs you or runs and
  both the computer and the phone are online: once an app on the phone may read
  the counts, the computer repeats an unchanged state, from the next time Mewla
  connects. An older `as_of` means the numbers may no longer hold.

iOS has no such way between apps, so it is not offered there.

### Limits

- **iOS**: a Live Activity can start only while the app is open, so a run's
  first card appears once you open Mewla. With the app closed, updates come by
  silent push, which iOS throttles and stops after you force-quit the app.
- **Widgets on Mewla Relay** show only what the app and pushes gave them, and
  say "Open Mewla" once that is more than 12 hours old. A revoked phone's widget
  keeps its last state until then. On a direct address the widget reads the
  daemon itself and stops at the next refresh after you revoke the phone.
- If the app could not get a push token, the notification and widgets keep
  what the open app last saw.
