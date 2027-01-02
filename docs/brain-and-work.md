# Brain and Work

Hand Brain a goal, follow the Work it starts, answer what it asks and steer its
Workers.
Brain is your personal agent in Mewla. It leads the other agents.

## The words

| Term | Meaning |
| --- | --- |
| Brain | The agent that leads the others: one long-running Session on your computer, on the agent you choose (its **host**). Its conversation is the app's home screen. |
| Work | One durable piece of your goal: an objective, a status and its history. It survives restarts. |
| Worker | A Session Brain started for a piece of Work. You can open it, read it and type into it. |
| Session | Any agent or shell running on your computer ([Sessions](sessions.md)), Brain and Workers included. |

## Give Brain a goal

Say the outcome you want and anything Brain must not do:

> Ship atlas-notes v1.4 this week: fix the sync bug, tidy the settings copy,
> write release notes, post them to Notion.

Brain records each part as Work, starts Workers, reads what they bring back
and decides the next step. You don't type "continue"; it asks you only when a
decision is yours. Brain plans, dispatches and reviews; Workers do the
execution, including long test runs, CI waits, deploys and their monitoring,
so Brain stays free to answer you. Ask Brain to do something itself and it
will. Routine background steps (a passing check, a retry, a Worker handing
over mid-way) stay in the Work; Brain writes to you for a finished result, a
failure that matters, a decision only you can make, an answer to your
question, or what you asked to hear. Workers run unattended, so read
[Permission bypass risks](executors.md#permission-bypass-risks) before you let
Brain work on a machine with secrets.

In the composer, **+** attaches files ([Attachments](sessions.md#attachments))
and `@` lists your installed agents. A message that starts with `/` is text for
the agent, not a Mewla command.

**Share to Brain (Android).** Pick Mewla in the phone's share sheet or **Open
with** to bring files, text or links into Brain's composer. Files upload at
once; nothing is sent until you press Send. A share goes to the
computer you are using and waits while it cannot be reached. iOS, Mewla for Mac
and the web do not receive shares yet.

**Sending.** A sent message shows a small clock until your computer has it;
it is retried across dropped connections and app restarts, in order and never
twice, and goes even while the agent is busy. Only a message the computer keeps
refusing shows **Not sent**, with **Send again** and **Delete**.

## Follow the Work

**The state control**, next to **Brain** in the header, says how things stand:
"All quiet", "3 in progress", "2 need you", "4 waiting", or the connection ("Connecting…",
"Offline", "Pair again"). A Work with three Workers counts once. Tap it to open
the tray; while offline the tray gives the reason with **Try again**. On a
phone, a swipe to the left on Brain's chat opens the tray from the right (where
the control is), and a swipe to the right on the tray, from the first project
tab, closes it; project tabs themselves swipe left and right.

**Brain's chat holds what is for you**: its answers, results with their pictures,
pages and files, failures, what it asks you, cards, and anything you asked to
hear. A message in which Brain only says where a Worker stands (started, sent
back, being checked) is not in it: on the phone the state control
says how many run, on a computer the Work list beside the chat shows it, and the Work's
page lists those words with their times under **Activity**. Such a message stays
in the chat when you wrote while Brain was on it, when the Work ended, failed or
was left with no Worker, when the Work's page does not list it, and when it
shows, asks, links or names a file (the link to its Work does not count). Workers'
result cards always stay, and Find still finds and shows the messages left out.
Brain itself works on every result as before.

**Work** shows each thing once on the current computer. The number in the
header covers all projects. Project tabs, Search and Filter narrow the list,
and the numbers beside the section names count the matching rows. Tap the
filter with the × to clear it.

| Section | What you can see |
| --- | --- |
| **Needs you** | Questions, approvals and other [requests](#requests) you can act on |
| **Blocked** | Failures without an automatic retry, stopped checks and work that has stalled for a day |
| **In progress** | A Worker is executing at least one part of this thing |
| **Waiting** | Tap to see the condition and next check when known. Filtering to Waiting opens the list directly |
| **Today** | Checks and completions today in the selected project, with Calendar available here |
| **Done** | Up to 100 recent completions from the last seven days, filtered by project |
| **All Sessions** | All the computer’s Sessions, including those you started separately |

A question takes precedence even if a Worker is busy. A thing with one part
running and another blocked counts once under In progress. Its title wraps
above the current action. A ring with **2/5** means two of five checklist
steps are complete. Tap the title to see all tasks and their count, then a
task to read its **Activity**. If there is one Session, the Session button
on the row opens it directly.

Tap **1 offline** to see the device name, affected steps and work still
running elsewhere. Tap the device to inspect it or **View work** to see the
task. An offline device may still be working. Use **Filter → Device offline**
to find affected rows in the selected project.

**Waiting** groups work awaiting review, external conditions and scheduled
checks when the computer can tell them apart. Other waits stay visible.
The time shown is when to check again. Completion appears under **Done**.
Routine maintenance and healthy Trigger checks stay in **Sessions** and
**Triggers**. Failures and requests for your input still appear in Work.
Browsing the list leaves unread chat replies alone.

To group related Work, use **⋯ › Move to…** or **Show on its own** in
[Work detail](#work-detail). A thing of several Works waits for its next
part until Brain calls it done, or ends with its last Work when you close
that one yourself.

**Work cards.** In Brain's chat each Work has one live card with its title and
up to three Workers; older cards of the same Work shrink to one line. Tap the
title for Work detail, a Worker for its Session.

**Progress ring.** When there’s a checklist, the fraction and ring both
count completed steps. Without a checklist, a ring can show Brain’s estimate
when it has one. A Work without a finish line has no fraction.

**Results.** A Work that comes back posts a result card: the summary and its
next steps as buttons (the pull request, **Review changes**, the files it
names). Once opened it shrinks to one line.

**Dots.** Red means something needs you (on the cat it can also mean: pair
again, update, or another computer needs you). Ink means new or running.
Reading a result on one device clears it on all.

## Requests

Anything that waits for you is one **request**, in three places: a card in the
chat that asked (an agent's prompt shows in its Session and, for a Worker, in
Brain's chat too), a **Needs you** row in the tray, and a
[notification](notifications.md). Answer in any of them and all three close
at once; the card shrinks to one line with your answer.

**Answer in the row.** Short two-choice questions offer both answers immediately. A Needs you row says what is asked and a hand marks
something only you can do. Tap it and the question opens there, whole:
its lines and links, its answers with the recommended one first, **Done** for
something you have to do, and **Other…** for your own words. One is open at a
time. Once answered, the row says so for a moment and leaves, and the next one
is right under it. A send that failed stays open with your words. A plain
yes/no has **Approve** on the row itself. A row that ends in **Open** has
a Calendar alert or a permission to open. A failed Session or check opens from **Blocked**. **Show in chat** in an opened question goes to its card in Brain's
chat, however far back it is.

A request that passed unanswered reads **Not answered**; an answer you typed too late reads
**Not sent** and waits in the message box.

A permission reaches you only from a Session in a mode that asks, or under an
`ask` rule of yours ([bypass mode answers the rest](executors.md)). Its card
says in words what the Session wants to do, with the command behind
**Show command**. A Worker's row
has no **Approve**: open the card. Brain answers a Worker's prompts before they
[reach your phone](notifications.md#a-workers-prompt-goes-to-brain-first).

**What reaches you.** Needs you holds only what you can act on: a question
Brain asks you, a sign-in or approval only you can give, or a Calendar alert. A Worker's own decisions go to
Brain (its Work reads **Reviewing**), unless Brain cannot answer them (a
sign-in, an approval outside the brief). A Session you started yourself asks
you directly. A Work waiting on something with nothing asked is under
**Waiting**.

**Brain's questions** come with up to four one-tap answers; the one Brain
recommends is tagged **Brain's pick**. Brain can ask while a Worker still holds
the Work; the Worker keeps going.

**Answer one part of a message.** Hold it (with a mouse: right-click). It lifts,
with emoji over it and **Reply**, **Copy** and **Select text** under it. **Reply**
quotes that part above your message, and Brain reads which Work and which words you
mean, also when its reply spoke of several. A tap on the quote in your sent message
goes back to it. **Select text** starts with what your finger was on (a paragraph,
a list line, a code block, a table); drag the handles to take more. With words
selected, **Reply** quotes just those.

An emoji is a light word to Brain. On a question it goes to Brain at once, with
which question it is and whether that is still open. Brain judges what you mean and
asks before anything that cannot be undone: money, sending, publishing, deleting. On
anything else Brain sees it with your next message. Tap the emoji to change it or
take it back.

**What Brain asks in chat** is a card in its reply: the question with its
answers, or something only you can do, with **Done**. The same ask is a row in
Needs you, answered there or here. It stays there until it is settled, however much is said after it and whether or not its Work is closed.
Press an answer, write your own under **Other…**, or just say it in the chat:
Brain closes the ask it answers, and asks which one you mean when that is not
clear. **Not needed** takes an ask off the list.

## Work detail

Open it from a Work card's title, a tray row, or a Worker Session's **⋯ › Open
its Work**. Its head is the title, the state (**Needs you**, **Running**,
**Done**, or **Closed** when an outcome was left unmet) and since when.

| Part | Does |
| --- | --- |
| **Question** | What Brain asks, its answers as buttons, Brain's pick marked. Answering here answers it everywhere. |
| **Outcomes** | The steps in checklist order. Tap the proof beside a step to open a pull request, document, picture or page. |
| **Task and reports** | Until outcomes are judged, in their place: the task as you would read it (without the instructions Mewla adds for Workers), the latest report in its Worker's words (marked **Reported** or **Failed**; **More** opens the whole text in place), **Earlier reports (N)** opening the ones before it in place (another Worker's, or why an attempt failed), the Workers that ended without one, and the files it produced. While nothing came back, what its running Workers say they are doing. **Accept** comes after them. |
| **Latest report** | Once outcomes are judged, under them: the same latest report and earlier ones, and the files no outcome shown names (a report file, what a Worker produced that no proof claims, and the proofs of done outcomes while they are folded; opened, each sits beside its outcome instead). A report the page holds only in part says so: only its first line was kept, or it is shown up to 3,000 characters. A file a Worker wrote on another computer opens from that computer. |
| **Details** | Read the full action and brief, open a device or Worker Session, or go to the full log. |
| **Activity** | Opens in place with one row per round of a Worker (when, what it came back with, why Brain sent it back, the pull requests and files it made). The newest two show, **Earlier (N)** opens the rest. Every row has one text column and its time at the right edge. A row of a Worker opens its report, with its **Open Session**; the running Worker's row, last, has the list's one **Session** button. |
| **⋯** | **Rename**, **Move to project** (your text sticks; clear it to hand it back: the name Brain gave returns), **Kind**, **Move to…** (the thing it belongs to; **Show on its own** takes it out), **Full log** (the whole thread), and the actions its state allows, such as **Snooze 1 hour**, **Accept**, **Not needed anymore** and **Stop** (closes its Workers and cancels the Work, after you confirm). |
| **Ask Brain** | Opens Brain's chat with this Work attached; nothing is sent until you send. |

There is one conversation, with Brain: a message with a Work attached reaches
Brain about that Work, and on a closed Work it reopens the Work, whoever closed
it, so a redo lands in the same Activity list. A Work started by a Calendar item
links that item.

## Who decides that Work is done

Brain, after it reviews the result, or you. A Worker saying "done", a process
exiting or a quiet pane is evidence, not completion. Brain accepts the Work,
sends a follow-up or tries again; a Worker that disappears leaves its Work
marked for review.

You never have to close finished Work: once Brain has read a result and
nothing is pending, a small model closes the Work if it is over, and Brain
reopens it if it acts on it again. A result left undecided for a day wakes
Brain once. A model read also checks each "done" Brain claims and flags a
clear gap back to Brain, without blocking the close or asking you.

When you close a Work yourself, Brain does not reopen it; only your own message
about it does. From the computer:

```sh
mewla brain work list --json                 # open Work
mewla brain work list --json -all -full      # include closed Work and objectives
mewla brain work list --json -id WORK        # one Work with its history
mewla brain work update -id WORK -status done
```

`work list -id` also gives each Worker attempt's transcript path (Claude Code
deletes its own transcripts after about 30 days).

## Worker routing

Brain picks the agent, model and reasoning level for every Worker from
`routing.md` in its workspace, a short Markdown guide ("use Codex with high
reasoning for refactors"). Tell Brain your preference or edit the file.
Brain also updates it when a choice went badly. Mewla upgrades replace only
an untouched copy of the original guide.

Work progress, Work acceptance, Watch, Feed, comics and Friends use Brain's
current agent by default. Switching Brain changes the agent for the next run.
To keep a task on a particular agent, add a row to the table in `routing.md`.
Remove that row to follow Brain again. If you edited an older guide, check
whether its original Claude rows are still there.

Mewla reads the first matching row for each task.

| Row | Picks the agent for |
| --- | --- |
| `Work progress` | Judging how far a running Work has come |
| `Work acceptance` | Checking Brain's claim that a Work is done |
| `Watch judgment` | Reading [Watch](watch.md) signals |
| `Feed reading`, `Feed privacy`, `Feed finding`, `Feed checking`, `Feed writing` | Reading, privacy checks, web search, verification and writing for the [Feed](sessions.md#feed) |
| `Comics`, `Private things in comics` | Writing a comic and checking it for private details |
| `Friends create`, `Friends scout`, `Friends make`, `Friends critic`, `Friends facts`, `Friends check` | Ideas, chart research, scripts, critique, fact checks and privacy checks for [Friends](security-and-privacy.md#friends-labs) |
| `Scheduled action` | A [Mewla action](calendar.md#mewla-actions) that names no agent of its own |

For example, this row keeps progress checks on Claude Code when Brain switches
to another agent.

```markdown
| Work progress | claude | sonnet | low |
```

Each judgment goes only to the chosen agent. An invalid row, an unavailable
agent or a missing capability stops that step. For example, `Feed finding`,
`Friends scout` and `Friends facts` need an agent that supports isolated web
search. A scheduled action with no settings of its own and no applicable row
uses Brain's agent and model.

Brain launches a Worker like this:

```sh
mewla worker spawn -new-thing "Green tests" -name "Fix flaky test" -executor claude \
  -model claude-opus-5-6 -reasoning high -cwd /path/to/repo -prompt "..."
```

`-new-thing` names what the Work is for; `-thing <id>` adds it to one that is
open (`mewla brain thing list`). One of the two is needed.
Without `-executor`, the Worker uses Brain's agent. `-model` and `-reasoning`
become each client's flags:

| Executor | `-model` becomes | `-reasoning` becomes |
| --- | --- | --- |
| `codex` | `--model` | `-c model_reasoning_effort=…` |
| `claude` | `--model` | `--effort` |
| `pi` | `--model provider/id` | `--thinking` |
| `grok` | `--model` | `--reasoning-effort` |
| `agy` | `--model` (an id from `agy models`) | `--effort` |
| `opencode` | Not supported; uses the model saved in OpenCode | Not supported |

A launch value replaces the same flag in the configured command; an option the
executor cannot take fails the launch rather than being dropped.

Models and levels are the installed agent's own: `mewla brain executors` lists
them as that version has them. A level the agent does not list is refused with
the ones it has; when an agent does not say (Grok) or cannot be asked, its row
gives the reason in `offers_error`, your word is passed on and the agent answers
for itself.

## Watch and steer Workers

Open a Worker from the tray, its Work card or Work detail. What you send from
its Chat is a follow-up on its
Work: it is recorded on the Work for Brain and later Workers, a closed Work
opens again, and the Work is not judged finished until the Worker has
answered. Text typed straight into its Terminal goes to the agent but is not
recorded on the Work. A Worker's Session is not closed while you have it open
or have an unsent draft in it (for up to a day). An ended Worker's row in Work
detail opens its conversation to read.

From the computer:

```sh
mewla worker list --json
mewla worker status -id SESSION --json
mewla worker capture -id SESSION --json      # transcript
mewla worker send -id SESSION --work-id WORK -text "Also update the tests"
mewla worker close -id SESSION
```

Closing a Worker, or accepting its Work, stops the
processes it started. A closed Work's Worker and a finished scheduled run's
Session are closed for you once idle at their prompt. `worker close` needs
`--force` only for a Session still at work. Your own Sessions and Brain are
never cleaned up this way.

## Brain's workspace

Brain keeps plain-file notes under `~/.mewla/brain` (`mewla brain workspace`
prints the path). **⋯ › Browse workspace** opens them in the app. A folder of any size
opens at once and reads more as you scroll; one with more than 30 entries offers **Filter by name**.

| File | Holds |
| --- | --- |
| `routing.md` | Which agent, model and reasoning for which task ([Worker routing](#worker-routing)) |
| `profile.md` | Your background and preferences |
| `memory.md` | Durable facts and decisions |
| `current.md` | A short handoff of the active work |
| `AGENTS.md` | Brain's standing instructions, partly managed by Mewla |
| `worklog/` | Brain's reports, handoffs and helpers that must last |

Edit them freely; Mewla refreshes only its own marked blocks in `AGENTS.md`.
A note that outgrows its size budget is archived under `worklog/` and Brain
gets a Work to compact it.

Brain looks up what you said or decided in its chat with
`mewla memory search` rather than guessing; text that looks like a credential
is masked in its index. What Mewla or an agent sent Brain (Watch's problems, an
outside agent's request) is searchable but is not `--from user`.

## Brain's menu

**⋯** at the right of the header:

| Row | Does |
| --- | --- |
| **Find** | Searches every Brain chat (also ⌘F or Ctrl+F on a wide window); a match in an earlier chat opens it read-only |
| **Open terminal** | Brain's own Session on its terminal, to answer a prompt Brain is blocked on |
| **Browse workspace** | Brain's notes; a file opens in the preview |
| **Switch executor** | The agent Brain runs on ([below](#switch-brains-agent)) |
| **Model** | Brain's model and **Effort** (**Low**, **Medium**, **High**). Brain keeps your pick across restarts and new chats. |
| **New chat** | A fresh thread, after you confirm. Open requests stay open. |

Rows that do not apply right now are dimmed. Earlier chats are reached through
**Find** or a notification, read-only, with **Current chat** to return.

A Claude Brain on a Mewla Provider ([Model providers](executors.md#model-providers)),
a Codex Brain and a Pi Brain show their reply while writing it;
`mewla brain live-text off` turns that off.

The cat at the left of the header is Brain on this computer: it naps when all
is quiet, works while Brain does, raises a paw when something needs you and
greys out when Brain is offline or cannot start. Tap it for the computer page,
or, on a phone, swipe right on Brain's chat: the computer page comes in from the
left, where the cat is, and a swipe left sends it back. A swipe counts only when it is
clearly sideways: scrolling back through the chat, a code block or a table, and
the system's edge gestures are left alone. **Settings › Pet** picks another pet on that device.
While the [Feed](sessions.md#feed) is on, as it is unless you turn it off, the cat lies on the message box instead.

## Switch Brain's agent

In the app, **⋯ › Switch executor** lists the installed agents with their
provider and account. Pick one and Brain moves to it, with its thread and
history. From the computer:

```sh
mewla brain executors --json
mewla brain use claude
```

The first run asks which agent to use when more than one is ready; a start
without a terminal (a service, CI) takes an installed agent and logs the
`mewla brain use` command that changes it.

**When Brain can't start**, Brain's chat shows the one next step:

- **No agent:** **Install Claude Code** or **Install Codex** (the phone and
  Mewla for Mac alike) runs the agent's own installer on the computer, in a
  terminal you see; `mewla deps` does the same at the computer.
- **Not signed in:** **Sign in to Claude Code** (or Codex): **Sign in** opens
  Brain's terminal, where the agent's own sign-in waits.
- **Anything else** (did not start, never became ready): the reason, quoting
  what the agent shows, with **Open terminal**; **Use Codex** (or another
  installed agent) or **Switch executor** moves Brain.

Brain starts by itself the moment the agent is ready, with no restart or
refresh. `mewla` at a terminal prints the same next step there
(`Sign in to Claude Code: mewla attach brain`), then `Brain is ready.`: the
daemon's own terminal when it was started by hand, and the terminal that ran the
first run when Mewla runs in the background (after the pairing code, for up to
ten minutes). The first run's agent row says when that agent is not signed in.

If the agent exits right after starting, Chat and the tray show its exit code
and last lines. Mewla retries after two minutes and gives up after two
identical failures; `mewla brain use` or picking the agent retries at once.

When Brain's Session is gone (a reboot, a crash, an upgrade), Brain resumes its
conversation if the agent can. Otherwise it starts a new one from its workspace
notes, and Chat shows **Brain restarted** once. An agent with no chat view
shows "Chat isn't available" with **Open terminal** and **Switch executor**.

## Brain from elsewhere

- **Calendar**: a **Mewla action** runs as Work and posts back to the thread it came from. See [Calendar](calendar.md).
- **Extensions**: Brain and Workers can read Linear, Notion, GitHub and more, and change them with your consent. See [Extensions](extensions.md).
- **Agents outside Mewla**: a terminal agent can hand work to Brain. See [Agents outside Mewla](outside-agents.md).
