# Calendar

Calendar holds reminders, deadlines, events and scheduled agent jobs for the current computer.

## Open it

Open the tray (the state control next to **Brain**): **Today** shows the next
three items. Tap **Calendar** for the whole page (on a keyboard, `G` then `C`).

- **Today** lists the day in time order, each run marked done, failed or
  running; then **Tomorrow**, **Later** and **Earlier**.
- **Month** shows the grid; pick a day to list it.
- Agents add the items: ask Brain ("remind me tomorrow at 9"), or an agent
  schedules one with `mewla calendar create`. Brain creates items only when you
  ask for one, or set yourself a time ([In passing](#in-passing)). The
  app has no **+**.

Open an item for its schedule and its runs; tap a run for its result or why it
failed. **Edit** changes the item; **Run now** (or **Retry now**) runs a Mewla
action on demand.

## Item kinds

| Kind | Has | When it is due |
| --- | --- | --- |
| **Event** | A start and an end | Shows as running, then completes |
| **Reminder** | A notify time | Your phone alerts and the item waits for you |
| **Deadline** | A due time | The item waits for you |
| **Mewla action** | A due time and an instruction | An agent runs the instruction as Work and reports to Brain |

An item that waits for you shows **Needs you** and has a row in the tray.

You enter a local date, time and timezone. Items repeat daily, weekly or on
weekdays and keep their local time across daylight-saving changes. A time that
does not exist that day is rejected; a time that occurs twice asks which one.

## Mewla actions

A Mewla action is a small job for an agent: "At 09:30 on weekdays, summarise
yesterday's merged pull requests." When it is due, Mewla:

1. creates a visible Work and starts an agent in its own Session;
2. waits for the Work to finish or fail;
3. posts the result to the Brain thread where you created the action, and
   sends one push that opens that thread.

The notification shows the action title and the first sentence of the result
or failure reason, in its original language. Mewla masks recognizable credentials,
pairing links and web addresses with query strings. The preview stops after
the first line or 110 characters, whichever comes first. The preview can appear on your lock
screen. Results sent to the Feed stay there without a push.

Each occurrence runs at most once, even across restarts. If the daemon was down
when an action was due, it runs on startup only if it is at most 15 minutes
late; older ones are marked failed.

Each run uses the agent you picked for the action. If you left that open,
Calendar reads the `Scheduled action` row in Brain’s `routing.md` at run time.
Without either choice it uses Brain’s current executor, model and effort.

During a quota, server or network outage, Calendar can use Brain’s current
selection for this occurrence if it uses another available provider. That
also applies when the first agent was refused before doing any work. Calendar
waits for the original Session to close before starting its replacement.
Sign-in, permission and policy errors never authorize a switch.

If the agent may already have acted, Calendar keeps the run **held** for that
Session to continue when its provider answers. If that Session disappears,
the run fails to avoid repeating the work. A held run expires 12 hours after
its scheduled time or at the next occurrence, whichever comes first.
**Run now** replaces a held run with a fresh one.

A run never stays running for good. It ends, and says why in the Brain thread, when:

- the agent’s Session is gone and the work cannot safely start again;
- its agent stopped on a model provider error it cannot get past (2 minutes
  after, with the provider's own words), or ended its turn without writing the
  result and nothing runs in its Session (15 minutes after);
- Brain closed the Work it keeps for the occurrence;
- it is still going 12 hours after its time, or at the next occurrence.

Its Session is stopped when it ends for the last two reasons, and a recurring
action is scheduled again at the next occurrence still to come. **Cancel** on a
running action stops its agent, fails the run as cancelled and cancels the item.

Mewla actions run unattended; see
[Permission bypass risks](executors.md#permission-bypass-risks).

## Alerts

Events, reminders and deadlines alert your phone with no setup: an event 10
minutes before it starts, a deadline 30 minutes before it is due, a reminder at
its time. Change the lead by asking Brain ("remind me half an hour before") or
with `-lead <minutes>`. An alert more than 15 minutes late is dropped.

The phone schedules upcoming alerts itself, so they fire even when the daemon
or network is down. Alarms belong to the current computer: switching computers
takes the old one's off until you switch back.

- **Android**: an alarm-style notification with sound; on a locked screen it
  takes over the screen with Done and Snooze.
- **iOS**: a Time Sensitive notification, which breaks through Focus.

When an alert fires with the app open, or you open the app from it, a card
covers the screen until you act:

- **Done** finishes a reminder or deadline (a repeating one moves on) and
  silences an event.
- **Snooze 5 min** or **Snooze 15 min** alerts again later.
- **Open in Calendar** goes to the item.

Acting on the card anywhere dismisses it on every phone and the web.

**Settings › Strong calendar alerts** (tap the cat, then **Settings**) is on by
default. Off, alerts are ordinary notifications. On Android, **Allow full-screen
alerts** opens the system setting when it is missing.

### In passing

Set yourself something nobody else waits for ("I want to be asleep by 12", "I
must call my mother today") and Brain keeps it as a quiet reminder: marked **In
chat**, it never rings. When you write to Brain near that time, about something
else, its answer ends with a sentence about it, once. It follows the clock where
your phone is. Don't write, and nothing happens. Say that it is done and it is
not mentioned; of a daily one only today's.

An appointment, a departure, a deadline or anything somebody else waits for is
an event or a deadline and rings as above, always; only a reminder can be quiet.
If you write to Brain in the last ten minutes before one rings, the answer
mentions it too.

The computer watches the clock, not a model, and a message with nothing near
brings nothing with it. Brain says at most one thing a message and four in
twelve hours. On the command line: `mewla calendar create -kind reminder -quiet
…`, with `-lead` for how many minutes before (45). Works with Claude Code and
Codex as Brain.

Watch's "Morning brief" is a Calendar reminder too; see
[Watch](watch.md#reaching-you).

## Triggers

A Trigger watches something and wakes Brain when it changes. Ask in chat:
"tell me when the nightly build on main goes red", "review each new pull
request on these repositories". Brain sets it up and says what it watches, how
often and what happens when it fires.

A Trigger runs a check command on an interval (10 minutes by default, 1 minute
to 24 hours):

- It prints nothing: nothing happens, no model runs.
- It prints something new: the Trigger fires at that check, however often that
  is, and Brain handles it. The same output again is silent; changes while
  Brain is busy join the next firing.
- It goes back to something it printed in the last 30 minutes: that does not
  wake Brain by itself, so a check that flips between outputs stays quiet. It
  is kept and goes with whatever Brain hears next, or on its own when the 30
  minutes end, so Brain hears late but always.

For a check that only reports messages from people, use `mewla trigger create
-messages` with a short interval such as `-every 2m`. Include a stable message
ID in each result so two people sending the same words count separately.
Use `mewla trigger messages -id <trigger-id>` to mark an existing inbox, or
add `-enabled=false` to switch it back. This preserves the check and its
history. The setting applies to future firings.

Brain receives these messages ahead of routine results, even during a long
turn. The agent controls when it reads incoming input. A second change on
the same watch travels in a follow-up once the first delivery is confirmed.
The check interval still determines when Mewla first notices a message.

Triggers survive restarts and reboots; missed checks are not replayed.

- **Failing**: 3 failed checks in a row over at least 30 minutes tell Brain
  once, then once a day.
- **Badly written**: a check that prints something different on every run, 20
  runs in a row over at least an hour (a time or a counter in its output), is
  reported to Brain once. Its news keeps coming.
- **Not handled**: a firing Brain has not picked up after 3 hours shows as not
  handled.
- **Its Work** stays open while the Trigger exists; `mewla trigger delete` ends
  it.

Checks run on this computer as you, in the folder Brain chose, with your
shell's PATH. On Windows they run in PowerShell 7 when installed, otherwise
Windows PowerShell. A check gets no input, is stopped after its timeout (1
minute, or half the interval if shorter) and keeps at most 64 KiB of output.
Each Trigger keeps its last 50 firings.

In the app, Calendar's Today starts with a **Triggers** row. Open a Trigger
for what it noticed, **How it checks**, **Check now**, **Pause**/**Resume** and
**Delete**.

## From the computer

```sh
mewla calendar list --json
mewla calendar create -title "Review plan" -kind reminder \
  -date 2026-07-15 -time 09:30 -timezone Europe/Berlin
mewla calendar create -title "Summarise merged PRs" -kind scheduled_action \
  -date 2026-07-15 -time 09:30 -timezone Europe/Berlin -recurrence weekdays \
  -summary "Yesterday's merged PRs in brief" \
  -instruction "Summarise yesterday's merged pull requests" \
  -source-thread <brain-thread-id>
mewla calendar get|run|done -id <item-id>
mewla calendar snooze -id <item-id> -minutes 15
mewla calendar cancel -id <item-id> -revision <revision>
mewla calendar update -item-json '<item>' -revision <revision>

mewla trigger list
mewla trigger create -title "Open PRs" -every 10m -check './poll.sh' \
  -cwd /path/to/folder -instruction "Review each new pull request" \
  -source-thread <brain-thread-id>
mewla trigger get|check|pause|resume|delete -id <trigger-id>
```

- A Mewla action (`scheduled_action`) needs `-source-thread`, the Brain thread
  that gets its result. With [the Feed](sessions.md#feed) on,
  `-results feed` puts what is only to be read there as cards instead, and a
  repeating action waits until you have looked at the last; `-results chat` puts
  it back. `-summary` is the line Calendar shows; `-instruction`
  is the agent's full prompt.
- `-executor`, `-model` and `-reasoning` pick the action's agent, as for
  [Worker routing](brain-and-work.md#worker-routing). With none, it runs on the
  `Scheduled action` row of Brain's `routing.md`, else on Brain's current
  executor, model and effort. Calendar reads these defaults at each launch.
- Events use `-end-date` and `-end-time`.
- `update` takes the complete item from `calendar get` as `-item-json` plus
  its current `-revision`, so two edits cannot overwrite each other.
  `-executor`, `-model`, `-reasoning`, `-results` or `-lead` typed beside it replace that
  field.
- A Trigger's `-work <work-id>` sends firings to an existing Work.

## Limits

Calendar does not sync with Apple or Google calendars and has no attendees,
shared calendars or automatic scheduling.
