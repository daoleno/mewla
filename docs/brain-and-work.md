# Brain and Work

Brain is the agent that leads the others. Tell it a goal and your limits once.
It splits the goal into **Work**, hands each piece to a **Worker**, reads what
comes back and decides the next step. You don't have to type "continue", and
it calls you only when a decision is yours.

## The words

| Term | Meaning |
| --- | --- |
| Brain | One long-running agent Session on your computer, running on the agent you chose (its **host**). |
| Work | One durable piece of the goal: an objective, a status and its history. It survives restarts. |
| Worker | An ordinary, visible Session that Brain started for a piece of Work. You can open it and take over. |
| Brain thread | Brain's conversation. It keeps its history when Brain moves to another agent. |

## Give Brain a goal

Brain's conversation is the app's home screen. Say the outcome you want and
anything Brain must not do:

> Ship atlas-notes v1.4 this week: fix the sync bug, tidy the settings copy,
> write release notes, post them to Notion.

Brain records each part as Work, starts Workers, and names the goal. Workers
run unattended, so read [Permission bypass risks](executors.md#permission-bypass-risks)
before you let Brain work on a machine with secrets.

The composer's **+** puts something from your phone into the message (see
[Attachments](sessions.md#attachments)). Typing `@` lists your installed agents.
What you type is sent as typed: a message that starts with `/` is text for the
agent, not a command Mewla runs.

**Share to Brain (Android).** Mewla is in the phone's share sheet, for one file
or several (pictures, video, audio, documents) and for text and links, and in
**Open with** for a file of any type: the entry a chat app such as WeChat offers
on a file as 「用其他应用打开」. Mewla opens on Brain's chat with the files as chips
above the composer, uploading at once, and a shared link or text added below
what you had typed. Nothing is sent until you press Send. A second share joins
the first. It goes to the computer you are using; while no computer is paired
or it cannot be reached, the share waits (a failed chip with Retry once the
computer cannot be reached). The composer holds eight files; the rest wait
for room. A share with nothing Mewla can use says so once, where attachment
errors show. iOS, Mewla for Mac and the web do not receive shares yet.

## Follow the Work

**The state control.** Next to **Brain** in the header, it says how things
stand: "All quiet", "3 running", "2 need you". A Work with three Workers counts
as one. Tap it to open the tray.

**The tray.** One flat list of everything you asked for, by what it asks of
you: **Needs you**, **New** (a result is back and you have not opened it),
**Running** (every running Work, the one that changed last on top; queued and
waiting Work sit at its end as quiet rows), **Today**, **Idle**, and **Done**,
one row that opens in place. Its title is its counts, "2 need you · 3 new ·
17 running": tap one to see only those rows, tap it again for all. While two or
more projects have open Work, chips under the title filter by project.

Each Work row reads as a model wrote it, in your language: a short name for
the thing you want and one line on where it stands ("Cause found; fixing the
router session"), with how long since it last changed. The progress judge
writes both, and the project, in the same pass that judges progress; until it
has, the row shows Brain's title. A judge that cannot answer leaves the last
text. Brain's own notes on a Work (what it waits for, its next step) are
Brain's shorthand and never show: a Work Brain parked reads, for example,
"无需你操作：等明早 11:17 日志清理跑完，再核对修复效果", in your local time, and
says "Nothing needed from you" until the judge has said what it waits for. Ids,
hashes and UTC times never reach a row. Several Workers on one Work are still one row ("3 Workers · …"). Tap a
row for Work detail; tap the Worker's logo, with its ring, to open its Session
directly.

Work detail is one column, the same on a phone and a computer, that shows only
what was written for you: how the Work is, whether it needs you, and what it
achieved. Its head is the title and one line: the state (**Done** only when
every outcome is; a Work closed with an outcome unmet reads **Closed**) and how
long it has run, since when it waits, or when it ended. Under it one sentence
counted from the outcomes the judge marked and the Work's state, in your
language ("5 项做完 2 项，Brain 在看结果。", "5 项里还有 1 项没做完。"); no model
writes it. Then Brain's question with its answers, when it asks one. Then the
outcomes: what is not done first, then what is done (folded behind "Done N" when
something is still open and more than four are done), each with what proves it
at its right: a pull request's number, a document, a picture, a page, one tap to
open. Then **Process**, which opens in place under the outcomes (tap again to
fold it; it stays as you left it on that Work for the session): one plain row
per round of a Worker, newest last, with hairlines between them. A round says
who ran it (the Worker's mark), when, what it came back with, one indented line
when Brain sent it back or it asked something, and the pull requests and files
it made as chips. The newest two rows show; **Earlier (N)** opens the rest in
place. A row opens its full text and the Worker's report in a sheet. The Worker
running now has a solid **Session** button on its row and a mark beside
**Working** in the head (several Workers open a list); an ended round keeps a
grey Session icon, and the Session's own page has a bar leading back to its
Work. The judge writes each round's line in your language in the same call
that marks the outcomes (`shown.steps`, no extra model call); a Work judged
before steps shows lines counted from its thread instead. Under ⋯, **Full log**
opens the whole thread as it was (Workers, what it produced, every report, note
and brief) one page deeper. The box at the foot tells Brain about the Work; what you
say there and Brain's answer show above it until you leave the page. Under ⋯:
**Rename** and **Move to project** set the title or project as you write it,
and the judge never changes it again (clear it to hand it back); **Merge
with…** shows the Work's row under another Work, with its Workers, until you
unmerge it. Merging changes only the list, never the Work itself. Brain does
the same from the command line: `mewla brain work show-set -id <work>
-title|-project|-merge-into <value>`.

**The goal.** When Brain has set one, it is the tray's first line, with how
much has come back: "Ship atlas-notes v1.4 this week · 2 of 5 back". A new chat
starts without one. The app stops showing it once it is no longer current: all
its Work is done, everything has been back for 30 minutes, or nothing in it has
moved for 12 hours.

**Work cards in the conversation.** Each Work has one live card: its title, up
to three Workers (logo, name, what it does, time) and "N more". When the Work
reports again, earlier cards of it shrink to one line, so the thread never
fills with copies. A card with one Worker reads as the Work's tray row: the
judge's name and line beside its Worker's logo and ring. Tap the title for Work
detail, or a Worker for its Session.
Work detail lists every Worker that joined the Work, finished ones too; in the
tray a Work with several Workers is one row reading "N Workers".

**How far a running Work has come.** A running Work has a ring round its
Worker's logo, filled as far as a model judges the Work has come, not as its
Worker reports. No number is written; a screen reader speaks it, rounded to 5.
When the Work starts, the judge turns the brief into a short weighted list of
outcomes, things that will be true when it is done, such as "fix merged and
released" or "review posted", and marks each from evidence: a commit, a
passing run, a file written, a posted review.

- **It only moves forward**, unless an outcome is reopened (Brain sent the Work
  back, or a later check failed). Then the ring goes back once, in amber.
- **It never fills to 100 %.** When every outcome is done, the Work is in its
  last stretch (the Worker reporting, Brain reading the result), and the ring
  closes in green.
- **No ring** while Brain asks you something on it, while Brain reviews what
  its Worker sent, or for a Work with no finish line. A Work Brain parked on
  something else (a review, a date, a release) keeps its ring: it asks nothing
  of you.
- **Tap the Work** to see its outcomes and which are done. Outcomes are
  written in your language; one first written in another is said again in
  yours, once. An outcome not yet done that Brain's later message replaced or
  withdrew leaves the list; a done one never does. In the same call the judge
  attaches to each outcome what proves it, from the Work's deliverables: each
  deliverable to one outcome at most, and one that proves none (an issue, a
  pull request or page of other work) only in Process.

The judge runs only on new evidence (a progress report with new words, a turn
ending, Brain's next message to the Worker, Brain parking or closing the Work or
changing what it waits on or asks you), never on a timer alone. Reports alone
move it at most every ten minutes per Work; after a turn ends or a send-back,
within seconds. A report that repeats the last one is not evidence, and the evidence it
last judged is kept on the Work, so a restart of the computer's Mewla judges
nothing again. The same call writes the row's title, line and project, in the
language you write to Brain in; a new Work is named once when it appears, and a
closed one is read once more so its row says how it ended. The judge has no daily
cap: what it costs follows from judging only new evidence, one call per Work
and the model you route, and `mewla brain context --json` shows the last 24
hours (`progress_judge`: judgments, Works, dollars). The
`Work progress` row of `routing.md` picks its model (see
[Worker routing](#worker-routing)). Each judgment is recorded on the Work as a
`progress.judged` or `progress.back` event (`mewla brain work list -id`).

**Results.** When a Work comes back, a result card arrives: the agent, the
title, when it finished, the summary and the next steps it truthfully offers,
as buttons: the pull request it opened, **Review changes** when its project
has uncommitted changes, the files it names, and the Work's worklog. A result
that names none has none. Once you open it or act on it, the
card becomes one line; tap the line to see the result again, with **Open
session**. A result that needs a decision is a request instead (below).

**Folded steps.** The searches, reads and commands Brain runs in a turn fold
into one row that says what happened ("Ran 3 commands, read 2 files"), with
the files it touched beside it. Tap it to see the real rows. Session chats
fold the same way.

**Background tasks.** When a Claude Code subagent, background command or
monitor reports back, the chat shows a task card with its status, duration,
tool uses and tokens. Tap it for the full result.

**Sending is a queue.** Press Send and the message is yours to forget: it
appears in the chat with a small clock and goes to your computer as soon as it
can, again and again if the connection drops, even if you close the app and
come back. While the computer is offline the composer says "Sends when back
online". Messages in a row arrive in the order you sent them, and a message
that did arrive is never sent twice. While the agent is busy, the message goes
to it anyway, the way you would type into the CLI mid-turn: Claude Code queues
it, Codex takes it into the running turn, and Brain reads it between steps. The
clock turns into the normal message once the agent shows it. Only a message
your computer keeps refusing (for example, its session no longer exists), or
one whose delivery it could never confirm, shows **Not sent**, with **Send
again** and **Delete**.

**Connection.** The state control and the cat carry it: "Connecting…",
"Offline", "Pair again". Nothing is pinned over the chat. Open the tray while
offline for the reason ("Relay unreachable") with **Try again** and
**Details**. The app keeps the connection fresh by itself: a link that stops
answering is replaced within about half a minute, and a connection that was
healthy reconnects at once.

## Requests

Anything that waits for you is one **request**, shown in three places:

- a card in the thread of whoever asked: Brain's questions in Brain's thread,
  an agent's prompt in its Session (and in Brain's thread too when that Session
  works for Brain);
- a **Needs you** row in the tray;
- a [notification](notifications.md) when the app is closed.

Answer in any one of them and all three close at once: the card shrinks to one
line with your answer, the tray row goes and the count drops. A plain yes/no
gets **Approve** right on the tray row; anything else takes you to the card.
Several open requests in a row stack, oldest first. A request that passed
without an answer reads **Not answered**. If you had typed an answer to a
question that closed before it arrived, the line reads **Not sent** and your
answer waits in the message box, ready to send.

A Work is a request only when Brain asks you something on it. Its tray row
opens Work detail, where the question and its answers come right under the
sentence, Brain's pick tagged, and **Ask Brain** sits at the bottom for an
answer in your own words; the outcomes follow, and what happened is in
**Process**. A Work Brain left waiting with nothing asked is a quiet
**Waiting** row, never under Needs you.

On a computer, every answer row of a question is a button under the pointer: it
lights, the pointer cursor shows, and a press darkens it. From the keyboard,
Tab reaches the rows, ↑ and ↓ move between them, 1 to 9 choose the row, and
Enter or Space presses it. The row being sent shows its ring while the others
dim; once it is taken its circle is checked.

**Dots.** Every dot comes from the computer, and every app shows the same:
- **Red** means something needs you: a row under Needs you. On the cat it means
  this computer must be paired again or updated, or another computer has
  something that needs you ("Online · 1 needs you" on its row). Follow it and you
  reach the row: switch to that computer and it is under its Needs you.
- **Ink**, on a row, means a result is back and you have not read it (**New**),
  or that the row is running.
- **Read is one state.** Opening a result, using one of its next steps, or
  seeing its card arrive in Brain's open thread reads it. Every other app you
  have open drops its mark at once.

**Who a request is for.** Needs you holds only what you can act on: a question
Brain asked you, a prompt Brain handed to you, a sign-in or approval only you
can give, and a Trigger whose check keeps failing or that paused itself. A
Worker that Brain started reports to Brain, not to you: when it stops on a
decision of its own, Brain decides, and asks you only through its Work's
question. Until then the Work reads Reviewing, and nothing for that report
reaches you: no card, no tray row, no count, no notification. A result Brain
has not decided, a reply Brain has not acted on and a Trigger firing Brain has
not handled are Brain's too; after a day Mewla wakes Brain for an undecided
result, and after two hours it hands Brain back a Work it parked with nothing
asked and nothing named to wait on. A wait Brain names (`-wait-for` a computer,
a pull request, a Worker's next commit), a Trigger's Work and a Work with a
live Worker are Brain's own and stay quiet. A wait Brain names has an end
(`-until`, else a day); once a day at most, Mewla hands Brain every Work whose
wait has run out in one list, and Brain closes each, does the step, or waits
again until a time. A finished Work closes: a later step gets its own Work, a
calendar item or a question. A prompt on a Worker's terminal that Brain cannot answer (a sign-in,
an approval outside the brief) still comes to you, and a Session you started
yourself asks you directly.

Brain asks with buttons by setting a question on the Work:

```sh
mewla brain work update -id <work-id> -status waiting \
  -question "Keep both copies, or the newest edit?" -choice "Keep both" -choice "Newest wins" \
  -recommend "Newest wins"
```

`-recommend` names the choice Brain recommends, word for word; the app tags
that answer "Brain's pick". It must be one of the choices, and a new question
starts without one. `-status waiting` without `-question` asks you nothing: the
Work shows as Waiting, and, unless `-wait-for` names what it waits on, the
command's answer tells Brain so. Such a wait is Brain's own: your reply on that
Work reaches Brain as a message about it and does not end the wait; Brain
decides whether it still holds. Only a Work that asks waits on you, and your
answer ends that wait. Brain can ask at any time, also while a Worker still
holds the Work (a Worker stopped on something only you can do): the question
goes on the card and the Worker keeps its turn.

## Work detail

Tap a Work card's title, a tray row with Brain's mark, or a Session's **⋯ ›
Open its Work**. Work detail shows the state ("Needs you", "Running", "Done"
or "Closed") and since when, one sentence counted from the outcomes, and:

| Part | Does |
| --- | --- |
| **Question** | What Brain asks, with its answers as chips, Brain's pick filled; answering here answers it everywhere |
| **Outcomes** | What the Work is for, as the judge marks it: not done first, done folded when many; beside each, the deliverables that prove it (a pull request opens in the browser, a picture in the viewer, a page or document in the preview) |
| **Process** | Opens in place: one plain row per round of a Worker (time range, what it came back with, why Brain sent it back, the pull requests and files it made as chips), the newest two with **Earlier (N)** above; a row opens the Worker's report in a sheet; the running Worker's row has a solid **Session** button |
| **⋯** | Rename, Move to project, Kind, Merge with…, **Full log** (the whole thread, one page deeper), **Snooze 1 hour**, **Stop** (after you confirm, closes its Workers and cancels the Work) |
| **Ask Brain** | At the foot of the page: opens Brain's chat with this Work attached above the box. You type there; nothing is sent until you send |

A Work started by a Calendar item links that item beside its project. A closed Work
opens the same page, with **Ask Brain** too: to have it redone or taken further,
ask Brain there. Your message reopens the Work, whoever closed it, and Brain
continues in it: the redo's rounds land in the same Work's Process.

The Work page has no message box: there is one conversation, with Brain. A
message you send with a Work attached reaches Brain as a message about that Work
(on an open Work it also answers what the Work asked). Your bubble in Brain's
chat shows what you wrote, under the Work's title, which opens the Work. To talk
to a Worker itself, open its Session from the Work's Process (the running round's
**Session** button) and type there; the Worker acts on it, and your message is
kept on the Work, where Brain reads it the next time it looks at the Work.

You never have to close
finished Work: once Brain has read a result and nothing is pending, Mewla asks a
small model whether the Work is over and closes it if so. Brain reopens a Work
closed that way as soon as it acts on it again. A result that waits a day with
no decision wakes Brain once to settle it, so nothing sits there forever; it
never becomes a Needs you row on its own.

## Who decides that Work is done

Brain, after it reviews the result, or you. A Worker saying "done", a process
exiting or a pane going quiet is evidence, not completion. When a Worker
reports, Brain reads the result and accepts the Work, sends a follow-up or
tries again. A Worker that disappears leaves its Work marked for review.

When you close Work yourself, Brain does not reopen it; your own message about it
(Ask Brain, or one to its Worker) does. From the
computer:

```sh
mewla brain work list --json                 # open Work
mewla brain work list --json -all -full      # include closed Work and objectives
mewla brain work list --json -id <work-id>   # one Work with its history
mewla brain work update -id <work-id> -status done
```

`work list -id` also shows `brain_work_transcripts`: for each Worker attempt,
the agent, its conversation id and the path of its transcript. The link stays
after the Worker and the Work are closed, so a past result can be traced back
to what the Worker did. Mewla records the path; the agent owns the file, and
Claude Code removes its own transcripts after about 30 days.

## Brain's menu

**⋯** at the right of the header:

| Row | Does |
| --- | --- |
| **Find** | Search every Brain chat, this one and earlier ones ([below](#find-in-brain)) |
| **Open terminal** | Brain's own Session, on its terminal. A prompt Brain is blocked on can be answered there. |
| **Browse workspace** | Brain's notes ([below](#brains-workspace)); a file opens in the preview |
| **Switch executor** | The agent Brain runs on ([below](#switch-brains-agent)) |
| **Model** | Brain's model, and **Effort**: **Low**, **Medium** or **High**. Brain keeps your pick: a Brain started again (its Session gone, a new chat, the executor switched back) starts on it. |
| **New chat** | After you confirm, a fresh thread. Open requests stay open in it. If Brain's agent cannot run, Brain comes up on another installed agent; with none installed, the current chat stays. |

A row that does not apply right now is dimmed. Earlier threads have no list: a
notification about one opens it read-only, with **Current chat** to return, and
**Find** reaches any of them by what was said.

## Brain's reply as it is written

A Claude Brain's reply shows only once Claude has written all of it. With live
text on, it shows while Claude writes it, typed out word by word at the pace
Claude writes, and the finished reply takes the place of the growing one
without the row moving.
It is on by default; Brain turns it off (or on again) on the computer, and the
app needs nothing:

```sh
mewla brain live-text off     # or on; status says which
```

- It works when Brain's Claude runs on a Mewla Provider ([Model Providers](executors.md#model-providers)):
  the text is read from the reply as it passes through Mewla on its way to
  Claude. A Claude signed in with its own account shows the reply once written,
  as before. Codex and Grok Brains show their replies as they come either way.
- A Pi reply shows while Pi writes it, for every Pi provider, in Brain's Chat
  and in a Pi Worker's chat: Pi's own extension (Mewla loads it into each Pi it
  starts) hands the text over as Pi streams it. It is typed out the same way
  and the finished reply takes its place. Thinking is not shown. A Pi Brain or
  Worker started before the update shows its replies once written, until Pi is
  started again.
- Only Brain's answer to your latest message shows. Claude's side calls (the
  chat's title, its suggestion of what you might say next, subagents) never do.
- Text shows about a second after it arrives. Bold, lists, headings, code
  blocks and tables take their form as they come; a list marker or a table's
  rule line shows once its line has words, and a diagram once the reply is
  finished. Nothing that shows is taken back: if you stop Brain mid-reply, the
  reply keeps all of it.
- The growing reply is never stored, searched, read back into Brain's context
  or notified; only the finished reply is. While you read earlier messages the
  list stays where you left it.
- A growing reply costs more than the finished reply alone: its growth comes
  about four times a second (about 22 KB of updates for a 3 KB reply, against
  about 6 KB for the finished reply alone).

## A reply about several Works

Ask Brain about two or more Works at once ("what's next for these two?") and
its reply comes in one part per Work. Each part opens with that Work as the
tray shows it: its name, what it is doing and its state. A tap opens Work
detail. A Work Brain names inside a sentence opens the same way.

- Brain marks a part with the Work's link, `[<title>](mewla://brain/work/<work_id>)`,
  on a line of its own or at the head of the part's first line, as its
  workspace `AGENTS.md` tells it; every Brain agent (Claude, Codex, Gemini, Pi)
  writes the same link. A link inside a sentence (`… is waiting on [Docs](…)`)
  stays a link.
- A part's header shows once its link is complete, also while the reply is
  written ([above](#brains-reply-as-it-is-written)); a link in code stays code.
- A Work the tray no longer lists shows the name Brain gave it. **Copy
  message** copies the name without the link.

## Find in Brain

**⋯ › Find** on a phone, **⌘F** (Ctrl F) on a desktop or wide window. Type a
word or phrase, Chinese or English; matches come as you type, across every Brain
chat, newest first.

- The newest match opens where it is, lit, in its chat. A match in an earlier
  chat opens that chat read-only, marked **Earlier chat**, and pages older and
  newer as you scroll.
- The words you searched for are bold wherever they stand in the chat's
  messages, yours and Brain's, in lists, bold text, headings, links, tables and
  code; on the match you are on they are shaded too.
- **⌃** and **⌄** step to the older or newer match; "4 of 25" counts from the
  newest. On a keyboard, Enter steps older and ⇧Enter newer.
- **☰** lists every match by day, who said it and when, the matched words in
  bold and the match you are on shaded. **From me** and **Brain** narrow it when both sides matched. A tap
  shows that match in its chat.
- **Cancel** (Esc, Android Back) closes Find. The live chat never moved, so you
  are back where you were.

Find searches what you and Brain wrote and Work results, as `mewla memory
search` does ([below](#brains-memory-of-the-chat)), without the `context` rows.
It matches the text as the chat shows it: Brain's and Work's formatting marks
(`**`, backticks, `#`) are gone and a link is its words, never its address or a
Work's id; your own messages are as you typed them. After an update that
changes the search index, Mewla rebuilds it in the background when it starts
(about 12 s for 37,000 messages), and Find answers from the earlier index
meanwhile. Sessions are not searched.

## Brain's memory of the chat

Brain looks up what you said or decided in its own chat, rather than guessing:

```sh
mewla memory search "不要用写死的规则"               # exact phrase first, then newest
mewla memory search handoff --from user --since 30d  # only your messages, last 30 days
mewla memory show <id> --around 5                    # one message and the 5 on each side
```

Search covers visible text only: your messages, Brain's replies and Work result
cards, including messages you sent while Brain was busy. Text Brain's own
agent session fed back into the chat that you did not type (a compaction
summary, a forwarded Work event, a notification) is labelled `context`: it is
left out of `--from user`, and under `all` it ranks after real messages. Tool output and
thinking are not in the chat log, so they are never searched. Any phrase works,
including Chinese and partial phrases; one- and two-character queries are
matched literally. `--from` is `user`, `brain`, `context` or `all`, `--since` and `--until`
take a date, an RFC 3339 time or an age such as `30d`, and `--json` prints the
hits with their ids, times and Work ids.

The index is a file in Brain's state directory that Mewla builds from the chat
log and updates on each query; the first search on a long history takes several
seconds. Text that looks like a credential (known key prefixes, JWTs, private
keys, `KEY=value` secrets, long random strings) is masked before it is stored.
The chat log itself is unchanged.

## The cat

The cat at the left of the header is Brain on this computer. Tap it for the
computer page. What it does is Brain's real state:

| Cat | Brain |
| --- | --- |
| Naps | All quiet |
| Wakes and sits up | Connecting, or Brain is starting |
| Works | Brain's own turn is running |
| Delegates | Workers are running and Brain waits on them |
| Raises a paw | Something needs you |
| A short "done" | A Work came back done |
| Naps, greyed | Offline, must pair again, or Brain can't start |

It moves once when the state changes, then holds still. It never moves while
you scroll or type, and with reduced motion on it shows only a still.

Pick another pet in **Settings › Pet**: Dango (the default), Ash, Kami, Bit,
Doodle or Riso. The choice stays on that device (the phone and the web app each
keep their own).

## Worker routing

Brain picks the agent, model and reasoning level for every Worker. Before each
launch it reads `routing.md` in its workspace, a few lines of Markdown such as
"use Codex with high reasoning for refactors". It rewrites a line when you
state a preference, when a new model appears or when a choice went badly.
Upgrades never overwrite it. Mewla reads these rows itself: `Watch judgment`,
which picks the agent that reads [Watch](watch.md) signals, `Work progress`,
which picks the agent that judges how far a running Work has come,
`Friends post` and `Friends check`, which decide and check a
[Friends](security-and-privacy.md#friends-labs) post after a Work finishes, and
`Scheduled action`, which picks the executor, model and reasoning of a
[Mewla action](calendar.md#mewla-actions) that names none of its own. Without
a valid judgment row, Mewla uses Brain's own agent (Claude Code: Sonnet, at low
reasoning, and medium for `Friends check`); without a `Scheduled action` row,
an action runs on Brain's own executor and model.

```markdown
| Work progress | claude | sonnet | low |
| Scheduled action | claude | sonnet | low |
```

A Worker launch looks like this:

```sh
mewla worker spawn -name "Fix flaky test" -executor claude \
  -model claude-opus-5-5 -reasoning high -cwd /path/to/repo -prompt "..."
```

Without `-executor`, the Worker uses Brain's own agent. Mewla maps `-model` and
`-reasoning` to each client's flags:

| Executor | `-model` becomes | `-reasoning` becomes |
| --- | --- | --- |
| `codex` | `--model` | `-c model_reasoning_effort=...`: `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`, `ultra` |
| `claude` | `--model` | `--effort`: `low`, `medium`, `high`, `xhigh`, `max` |
| `pi` | `--model provider/id` | `--thinking`: `off`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max` |
| `grok` | `--model` | Not supported |
| `agy` | `--model` (an id from `agy models`, or its family: `gemini-4-neon`) | `--effort`: `low`, `medium`, `high`, `xhigh`; refused with an id that already names a level (`gemini-4-neon-high`) |
| `opencode` | Not supported; OpenCode 2 uses the model saved in OpenCode | Not supported |

A launch value replaces the same flag in the configured command. An executor
that cannot take an option fails the launch with an explanation rather than
dropping it; empty values keep the client's default. Name executors after
clients, not capabilities: no `codex-high`.

## Watch and steer Workers

Workers are in the tray like any other Session: open one, read it as Chat or
Terminal, type into it. What you send to a Worker from its Chat is a follow-up
on its Work: it is recorded on the Work (Brain, the Work's judges and a later
Worker read it), a closed Work opens again, and the Work is not judged finished
until the Worker has answered. A Worker's Session is not closed under you while
you have it open or have typed in its Chat and not sent (for up to a day). Text
typed straight into its Terminal goes to the agent and is not recorded on the
Work. Once a Worker ended, its row in Work detail opens its conversation to
read. From the computer:

```sh
mewla worker list --json
mewla worker status -id <session-id> --json
mewla worker capture -id <session-id> --json      # transcript
mewla worker send -id <session-id> --work-id <work-id> -text "Also update the tests"
mewla worker receipt -id <session-id> --work-id <work-id> --turn-id <turn>
mewla worker close -id <session-id>
```

`--work-id` delivers the follow-up as part of that Work. If a send's outcome is
unknown, the input may still have arrived; `mewla worker receipt` checks
without sending it again. Closing a Worker, or accepting its Work, stops the
processes that Worker started. A closed Work's Worker, and a finished
scheduled run's Session, are closed for you once they sit idle at their
prompt, even when the Worker never reported done. `worker close` needs
`--force` only for a Session that is still at work. Your own Sessions and
Brain are never cleaned up this way.

## Brain's workspace

Brain keeps plain-file notes under `~/.mewla/brain`; `mewla brain workspace`
prints the path. **Browse workspace** in Brain's menu opens them in the app.

| File | Holds |
| --- | --- |
| `routing.md` | Which agent, model and reasoning for which kind of task |
| `profile.md` | Your background and preferences |
| `memory.md` | Durable facts and decisions |
| `current.md` | A short handoff of the active work |
| `AGENTS.md` | Brain's standing instructions, partly managed by Mewla |
| `worklog/` | Brain's reports and handoffs |

Video and audio files in the workspace play in place, through the same stream
as a file in a reply; that needs Brain's agent to be running.

Edit them freely. Mewla refreshes only its own marked blocks in `AGENTS.md`.
`mewla brain gc` reports when a note has outgrown its size budget.

## Switch Brain's agent

In the app, **⋯ › Switch executor** lists the installed agents with their
provider and account, the current one checked, then "Install more with mewla
deps". Pick one and Brain moves to it. From the computer:

```sh
mewla brain executors --json
mewla brain use claude
```

The thread and its history move with Brain. First run asks which agent Brain
uses when more than one is ready and keeps that answer. A start without a
terminal (a service, CI) never asks: Brain takes the first installed agent in
the order Claude Code, Codex, Grok, Pi, OpenCode, Antigravity, and the daemon
log names it and the `mewla brain use` command that changes it.

When Brain has no running host, the state control reads "Can't start". The
tray says why: the agent is not installed, did not start, or is open but never
became ready, quoting what the agent itself shows (its own sign-in screen, a
first-run question, an error); **Open terminal** opens it there to answer. It
offers **Use** and an agent's name (**Use Codex**) for another installed agent
when Brain's own is not installed, and **Switch executor** when the computer has
another agent installed; with none installed, `mewla deps` is the next step
(Mewla for Mac says "No agent on this Mac" in Brain's thread with Install Claude
Code and Install Codex, each its own `mewla deps -agent` in a terminal Session
that installs it and moves Brain to that agent). Nothing needs a restart: Mewla
checks again every few seconds and starts Brain's host as soon as the agent is
installed. Mewla never checks whether an agent is signed in and never holds
Brain back for it: the agent starts, and asks for its own sign-in if it needs
one. A host that has taken Brain's activation is past its sign-in and
first-run screens, so it never shows as open but not ready, and the tray clears
as soon as it takes it.

When Brain's Session is gone (a reboot, a crash, an upgrade), Brain starts again
in its conversation when its agent can resume it. When it cannot (no
conversation was recorded, or the agent cannot resume it), Brain starts a new
conversation from its workspace notes and Chat shows **Brain restarted** once:
the earlier conversation couldn't be resumed.

When the agent ends right after it starts, Chat and the tray show how it ended:
its exit code and the last lines it printed. Mewla then waits two minutes before
it starts that agent again by itself, and stops starting it once it has ended the
same way twice in a row; `mewla brain use`, or choosing the agent in
the app, tries again at once and prints the same reason if it ends again.

A Worker whose agent ends right after it starts fails `mewla worker spawn` with
how it ended (exit code and last output) instead of answering ok, and its Work
says why it was cancelled. A Worker report Mewla could not record (for a turn
that was replaced, say) is logged, shows on the Worker as **Report not
recorded** with the reason, and is kept on its Work with what the Worker said.
`mewla brain use` waits up to a minute for the agent to answer and reports a
slow start as started, not failed.

When the agent Brain runs on has no chat view, the thread says "Chat isn't
available" with **Open terminal** and **Switch executor**.

## Brain from elsewhere

- **Calendar**: a **Mewla action** runs as Work and posts back to the thread it came from. See [Calendar](calendar.md).
- **Extensions**: Brain and Workers can read Linear, Notion, GitHub and more, and change them with your consent. See [Extensions](extensions.md).
