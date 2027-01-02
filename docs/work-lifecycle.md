# Mewla Work Lifecycle

Mewla's durable coordination model has one `Work` aggregate with at most one
`Attempt`, one `Wake`, one `Review`, and append-only `Event` records. They are persisted by one lifecycle authority in
the `lc_work` and `lc_event` tables of `state/brain.db` (see
[the state store](internal/state-store.md)); a command's new Events, the Work
row they reduce into and the next sequence number commit in one transaction.
Provider, Session, PID, transcript, and UI state are evidence or projections,
never lifecycle truth.

Normal startup reads the database and nothing else; it never falls back to an
earlier scheduler directory or reconstructs execution state from presentation.
The one exception is the first start after upgrading from the whole-file JSON
store, which moves `state/lifecycle/state.json` into the database once (see the
state store page). Schemas older than that image are still not migrated; see
Worker Upgrade below for the fresh-state maintenance handoff.

## Work

A Work is the aggregate root. Its current row contains objective, completion
policy, status, monotonic revision, monotonic fence, durable context, the
optional active Attempt, and its Events. A Work can be terminal only after an
exact lifecycle command establishes completion or cancellation. Process
silence, an idle pane, and provider disappearance cannot complete it.

Work revision changes only for lifecycle changes. Attempt heartbeat renewal is
excluded: identical or coalesced heartbeats update no Work revision and create
no Event, notification, or card.

## Attempt

A Work has at most one active Attempt. There is no separate lifecycle Owner.
The Attempt's authority is the exact tuple:

```text
(session_id, turn_token, fence)
```

`fence` increases monotonically whenever execution authority changes. Every
progress, completion, failure, and liveness command must match the active
Attempt's session, token, and fence before state changes. A duplicate current
input is idempotent; an old token, wrong session, or wrong fence is rejected.

A Session runs one turn at a time, so it holds at most one Work's Attempt: an
Attempt admitted on a Session releases, as lost and in the same commit, any
other Work's Attempt on that Session ("superseded: its Session went on to a
turn of Work …"). Brain is handed that loss once, like any other.

Attempt loss releases execution authority but never completes Work. A later
Attempt can reuse the viable Session or start anew from the Work's
durable objective, completion criteria, context, and workspace facts.
The last lost execution remains eligible for exact authoritative terminal
evidence after an explicit wait and restart. Eligibility follows its durable
loss fact and execution fence, not whether the provisional Review is still
displayed. A newer execution or closed Work invalidates that authority.

### Supervision And Decisions

Execution, supervision, and Brain decisions have separate responsibilities:
the Attempt owns execution, the daemon supervises its progress deadline, and
Brain receives result and exception facts through a durable delivery record. A check-in deadline is not a
terminal result and does not create a Review, notification, or Brain turn.

| Current state | Evidence or command | Result | Brain admission |
| --- | --- | --- | --- |
| Owned Attempt | Exact check-in or recent bound provider progress | Renew the same Attempt deadline | None |
| Owned Attempt | Deadline reached | Record one expiry fact; retain ownership | None |
| Expired Attempt | Same unchanged expiry | No new state; next timer is loss-grace deadline | None |
| Expired Attempt | Fresh exact progress | Renew the same Attempt | None |
| Owned Attempt | Exact completion or failure | Release ownership and persist result | One result for Brain |
| Expired Attempt | Loss-grace deadline with no new progress | Release ownership as lost, never as completed | One loss decision |
| Owned Attempt | Producer disappears | Record uncertain/lost outcome, never fabricated success | One loss decision |
| Active decision | Exact session_terminal wait naming its Attempt | Close decision, retain Attempt; do not add a Wake beside it | None |
| Delivered decision | Handling ends without a valid disposition | Retain the ended capability; the Work is left to the settle judgment ([Settlement](#settlement)) | None |
| Ended decision | Explicit actor replay | Clear handler; allow a fresh handling | One authorized delivery |
| Ended decision | Genuinely new actionable fact | Replace decision and invalidate old capability | One new decision; unchanged content cannot reopen it |
| Any producer decision | New exact terminal evidence | Supersede prior decision and capability | Fresh result for Brain |

Provider `running` is an activity status, not proof of continuing progress.
Only recent source-timestamped events bound to the exact Turn renew its lease;
rereading a cached status cannot keep a hung producer owned indefinitely. The
deadline scheduler reconciles due producers before sweeping. After an expiry
fact is recorded it schedules the loss-grace deadline, not the expired timer.
Normal Worker check-ins remain useful when a long tool call emits no structured
provider activity. Silence remains uncertain until the existing loss boundary.

#### A Worker's check-in lease

`worker progress --lease SECONDS` says when the Worker will report next. The
latest report's lease is the lease: a shorter one replaces a longer one, and a
longer one replaces a shorter, so a lease given by mistake is corrected by the
next report. A report with no `--lease` leaves a running lease as it is. The
lease is at most 24 hours (86400 s). A longer one is cut to it, not refused, so
the Worker is never stuck on it; the answer carries `"lease_capped": true` and
`lease_seconds` is the value in force.

The Turn's record keeps the declared check-in, so it holds when Mewla restarts on
the computer that runs the Worker, as it does to update: the Worker is not then
reported as stopped. A question to Brain (`attention`) withdraws it.

A Worker that waits a long time for something outside itself (a deploy, a
backfill, a review by a person) has no `waiting` status to report. It stays
`running` with a lease that fits the wait, at most 24 hours, and renews it on
schedule with another `running` report before it lapses. A lease that runs out
without a report is how a Worker that died during the wait is found, so a
realistic lease finds it in hours, not in days.

### Provider Interruptions And Automatic Resume

A delegated signal Turn is settled only by the Worker's own progress report.
When the provider's turn ends first, the Session sits idle at its prompt while
its Work stays running. Causes include a dropped stream, an overloaded or 5xx
upstream, a rate limit, or a daemon reload that cut the local model route.
The watcher supervises exactly that shape after every complete poll. The
canonical Turn is live (or, for a drop before the first progress report, the
delegated prompt is still prepared), the provider Activity has settled, and
the Session shows no approval prompt.

The reason comes from the provider's own structured record, not the screen:

- **Claude Code:** an assistant record with `isApiErrorMessage`, its `error`
  category and `apiErrorStatus`. It can follow a partial `end_turn` flush and
  still ends that Activity.
- **Codex:** an `event_msg` of type `error` with `codex_error_info`.

A compaction is not a turn. When Claude Code compacts an idle conversation to
save its prompt cache, its summary is no input to the Worker and its last
message stays the last one.

The record is carried as `ProviderActivity.error`. Only its code and HTTP status
are read; the message is for people. Mewla never guesses from wording, so an error
a provider leaves as `other` or `unknown` is tried twice more and then goes to Brain once.
Grok records no turn error, so it has nothing to classify.

| Shape | Action |
| --- | --- |
| Transient error by the provider's own code or HTTP status: dropped connection or stream, timeout, overloaded, 5xx, 429 | Submit one continuation after 30 s, 2 min, 5 min, 10 min and 10 min |
| Five resumes in one episode, the Turn still dropping (a transient error) | Held, never escalated: one more continuation after each further 10 min while the provider seems available; while it is unavailable (see Provider outages below), only the family's probe continues it |
| Persistent error by code or status: login, billing, unknown model, invalid request, 4xx | One stall escalation after 30 s (`provider_error`); never resumed |
| Claude: a request too large to send (HTTP 413, "Request too large … Run /compact") | Once the stall is seen (under a minute after the error), Mewla compacts the conversation and continues (see Compaction below); one stall escalation (`compaction_failed`) if that fails |
| An error the provider recorded without a code or status that classifies it (`other`, `unknown`) | Two continuations on the same backoff, then one stall escalation (`retries_exhausted`) |
| Stopped with no error and no terminal report, the pane idle at its prompt or the agent's own hook saying its turn ended | One stall escalation after 90 s (`stopped`, "Worker's turn ended without a progress report; review the result"), or, when the Worker declared a lease (`worker progress --lease`) during the Turn, once that lease ends; never while Claude's status below its prompt box (the footer and every subagent panel row, such as "waiting on 2 shells") shows background shells, agents, tasks or monitors, or while the screen shows the agent working |
| Stopped with no error and no terminal report, the pane not recognized as idle | One stall escalation after 15 min (`idle`), never before the Turn's own check-in lease |

**Provider outages.** A transient error is not an outcome. When two requests of
one agent family (claude, codex, pi, opencode, …) settle with a transient or account error,
from the agents' own records (`ProviderActivity.error`), and no request is answered
between them, that family's provider is **unavailable**
(`daemon/watcher/provider_availability.go`). A refusal older than 30 minutes does
not start one. While the outage lasts:

- No Worker Turn cut off by it is escalated or reported lost, so its Work is not
  closed and its Session (with its TMPDIR scratch and background watchers) is not
  reclaimed. The ordinary backoff does not run. One request per probe interval
  goes out for the whole family (5, 10, 20, then every 30 min): a held Turn's
  continuation, a Brain delivery, or a held scheduled action.
- Brain's Host lane delivers nothing except that probe. A result whose Host turn
  the provider refused was never read: its handling ends without counting as
  handled, and the same review is delivered again (lifecycle
  `ReplayInterruptedReview`). This is the one case where delivered input is
  delivered again. The person's own messages are never held.
- `brain_snapshot.provider_outages` lists every affected family for diagnostics.
  On a Mewla app connection it contains only the observed Brain Host's outage.
  Switching to a healthy Host clears the Chat footer as soon as the new Host
  is observed, even while Workers on the previous family are still waiting.
  When the Host's own family is down, Brain's Chat shows one line:
  "Claude hasn't answered since 07:03 (rate limit). Work is held, not lost." The
  log names the provider's own error. The provider's refusal text that ends a
  Host turn handed a Work event ("API Error: Request rejected (429) …") stays
  out of Chat, since that delivery is replayed. A refused reply to the person's
  own message stays, and so does any refusal that is not transient.

The first answer after the latest refusal clears the outage, including a
reply, thought or tool call in the middle of a Turn. Switching providers makes
the next probe due immediately. Other held requests wait for an actual answer.
A Session that wakes on a timer or a background completion after reporting Done
can also be cut off. For a new Activity refused during the outage, Mewla checks
that the Work is still open and no input is pending, then submits a continuation
with one admission token for that Activity. The earlier Turn stays Done.

An isolated account refusal still gets its usual handling. Bad requests remain
local to their Turn. See [Notifications](notifications.md#when-a-model-provider-stops-answering)
for the alerts and timing.

A Turn that carries its identity in the prompt (a signal Turn) is settled only by
the Worker's own `worker progress --status done|failed`. The provider's own
`completed` / `failed` is evidence: it ends whenever the model stops answering,
and a background wake or a retry resumes it, so it never settles the Turn. The
Turn still binds to the provider Activity that carried its exact input (matched
by the input's digest) even when the Worker's first check-in arrived before the
transcript was read; without that, every later provider fact stayed unbound. The
`stopped` row above is how Brain hears about a Worker that ended without
reporting. Until then the Turn reads "Turn ended without a progress report;
waiting for the Worker's report" and its Work is `waiting` ("The Worker's turn
ended without a progress report; Brain is told if none follows."), not
`running`. These sentences of Mewla's own are for Brain (a Worker's `note` on
the wire): on every screen the Worker's line keeps the last thing the Worker
itself reported, or stays empty. A new provider Activity (a background wake) or the Worker's late
report sets it running or settles it. A screen capture cannot tell a dim hint in Claude's
composer from typed text, so a turn end that Claude's `Stop` hook reported
counts as stopped whatever the composer shows.

Delegated Workers have Claude Code's next-prompt suggestion off
([executors](executors.md)). Brain, a Session you start, a Claude you type into a
Shell, or a Session started by an earlier version may show one, or the dimmed
`Try "…"` of a new conversation. Nobody typed either: the daemon takes a
suggestion out of every plain read of the screen, so readiness, `/model` and a
rewind read an empty composer.

A delegated prompt is admitted either by the Worker's own first report or by
the provider admission that carried its exact bytes. Claude receives Mewla's
typed prefix plus one paste envelope, so its `UserPromptSubmit` hook and its
transcript carry the wrapped bytes; the admission is matched by the unwrapped
digest too, so a Claude Worker that never reports, fresh or resumed (`-command
"claude --resume <id>"`), is still admitted and its turn followed.

The wait is counted from the first poll that saw the Session idle, not from when
the provider settled. A Worker idle at its prompt while a background Monitor,
shell or agent runs is not stopped (the footer says `· 1 monitor`); when that work
ends, the footer disappears a moment before the provider's next Activity shows,
and the Worker is not reported in that gap: the idle clock restarts whenever the
pane changes, so a Worker already writing its answer is not reported either. A
Worker whose pane stays unchanged is reported after the 90 s as before.

The lifecycle lease follows the same rule. A Worker waiting on its own background
shell, agent or monitor cannot check in, so while its pane shows that work the
supervision sweep renews the Turn's lease instead of letting it lapse and be
released as lost (`lease_expired_escalation`, 30 minutes after the lease). When the
work is gone and the Worker has not reported, the lease runs out and Brain hears
once. The loss review states that reason and time itself; it never reuses the
provider's provisional "reported done" row.

A blocked report is heard once. A Worker left waiting on the person renews its
lease with the same blocked report every few minutes; while its Turn is already
Blocked, a report that asks nothing new (the same summary, or none) only renews
the lease and opens no review, so it starts no Brain turn. A different question
is a new fact and opens one.

The event Brain is delivered for it carries the report's own words and names the
Worker: the newest ask of that turn at the time Brain claims it. The Worker may
well be working again by then, with `attention none`; what it asked still stands.
A question asked while Brain still handles an earlier one is opened once that
handling is over, whether Brain disposed it, its turn ended or its message to the
Worker landed, and also when the Worker has gone on working. Only the newest one
is raised, and only a question no review has carried; a prompt on the Worker's
screen is raised only while the turn still waits at it. A line cut at 160 bytes
says so and names the command that reads the whole report. A Worker that started
a sub-Worker is told each of its questions once, from the report's own row.

Kept is not silent. A Worker's provider turn can end many times inside one
delegated Turn (a `/loop` wakeup, a background task's notification), and the
provider's "reported done" row is one per Turn and never reaches Brain. Two
notices make such an end reach Brain without releasing the Worker; each opens a
`session.needs_input` review and keeps the Attempt. Neither is raised twice for
the same thing, so Brain's `continue` is not answered by the same notice again:
an ask once per message of the Worker, an idle notice once per provider turn end.

- **The Worker's last message asks Brain something.** The progress judge reads the
  whole last message of the turn (the tail clips each line to its start, and
  "Still waiting on Brain: …" sits at the end) and names in `waiting_on_brain` what
  it leaves Brain to answer. When the provider's turn has ended and the Worker did
  not raise it itself (`--attention user_input`), Brain gets that ask at once. The
  computer the Session runs on reads that message from the agent's transcript, so
  a Worker on another computer is read the same way. An ask needs that message:
  with none since the Worker was last written to, or from a computer whose Mewla
  does not send it yet, none is read from reports, events or what was shown
  before. It is also dropped when the Worker has been written to since the
  judgment began; a Worker that merely said more after its turn ended (a
  background task woke it) still asked. When the read itself fails, the judgment
  goes on without the message and the Worker is read again, after a minute and
  then less often (at most every 10 minutes), with no model call until it
  answers. The judge is told what Brain was asked before and
  what Brain noted when handling it, and the runtime's own notices are never
  given to it as the Worker's result.
- **Its own check-in ran out while background work keeps it.** Once the provider's
  turn ended and the lease the Worker itself declared, plus 10 minutes, has passed,
  the sweep tells Brain (a `session.stale` row) when the turn ended, when the
  check-in ran out, and that background work still runs. The deadline is the
  Worker's own, not the lifecycle lease the sweep renews.

Case 12-10: a Worker checked in `running` with a 30-minute lease, then ended its
turn with three questions for Brain; a leftover shell kept it "waiting" and Brain
heard nothing for four hours.

Case 12-24: a Worker on another computer, whose last message never reached the
judge, "asked" Brain to review two merged PRs at the end of nearly every turn:
the judge read the question back from the earlier notice and the Work's line.

A Worker at work is never released as lost. Besides its own check-ins and its
background work, the sweep renews the lease when:

- the provider's record shows a turn running whose latest input is this Turn's
  own prompt (its digest). A prompt Brain sends while the agent is busy is queued
  into the turn already running, so no activity of its own starts for it, and a
  daemon restart mid-turn leaves the provider's record named differently from the
  one Mewla kept; the digest ties them together either way;
- the Session's own screen shows the agent working: Claude's spinner with the
  turn's running time near the bottom (`✻ Calculating… (1h 34m 36s · thinking
  with high effort)`), or the interrupt hint in its footer. The stall supervisor
  above does not report a Worker its screen shows working either.

Real silence still ends as lost. Just before the loss, the sweep records what it
saw (a `session.stale` row the loss review carries): when the check-in ran out,
what the provider's record says and when it was last active, that the screen
does not show the agent working, and that no background work runs. A screen
stuck on a spinner keeps the Turn until the person or Brain stops it.

A Worker's report that ends its turn (`--status done`, `failed` or `blocked`) is
taken whatever phase word comes with it; the phase is stored as `reporting`. A
`--phase done` report used to be refused, and a Worker that hid the command's
output ended its turn with no report at all.

The brief Mewla submits is a typed `Execute: ` followed by one paste envelope.
Its submitted digest is the brief's own, so the transcript parser and the hook
both report that unwrapped digest; without it the provider's admission never
matched the Turn and every later provider fact stayed unbound.

**Continuation.**
- The continuation is "The previous response was cut off by a provider error.
  Continue the task from where you stopped; don't redo finished steps." with a
  fresh turn contract.
- It goes through the normal delegated admission path (`worker send`
  semantics, one in flight per Session).
- Each delivered or possibly delivered continuation is a durable
  `session.auto_resumed` Work Event. Its details record the attempt, the
  stalled and new Turn identities, and the classified error.
- The budget is derived from those Events, so it survives daemon reloads.
  Resumes more than 30 minutes apart start a new episode.
- After a dev reload the first complete poll re-reads every Session and resumes
  any whose provider turn died, once its backoff has elapsed.

**Compaction.** A Claude Worker whose conversation grew too large to send stops
on "Request too large (max 32MB) … Run /compact". The same request fails the
same way, so it is not resumed. Mewla runs the agent's own remedy:
- It types `/compact` into the Session (as `worker send -command /compact`
  does) and records a `session.auto_resumed` Work Event that says so.
- It waits up to 10 minutes for Claude to record the compaction in its
  transcript (`compact_boundary`). The 413 and the compaction are read from the
  transcript: Claude's StopFailure hook reports the 413 only as
  `invalid_request`.
- It then submits "Your conversation grew too large to send, so Mewla
  compacted it (/compact). Continue the task from where you stopped; don't redo
  finished steps." through the normal admission path. That is a second
  `session.auto_resumed` Event.
- A compaction Claude reports failed (a `local_command` record with a failed
  outcome, such as "Compaction failed · attached media exceeds size limits"),
  no compaction within the 10 minutes, or a resumed Turn that is too large
  again: one stall escalation (`compaction_failed`), with Claude's words.
- A restart between the compaction and the continuation sends the
  continuation, not a second `/compact`.

Codex compacts on its own before its context limit, and pi compacts and retries
once on a context overflow, so Mewla does not compact for them. Brain can send
any of the three `/compact` with `worker send -command`. The Session routes
accept request bodies up to 64 MiB; at 8 MiB, Mewla itself answered 413 to
conversations Claude could still send (11-18).

**Escalation.**
- Escalation records one `session.stale` evidence row with the reason, the
  error and the last pane lines.
- It then releases the exact Attempt as lost (`worker_stalled: <reason>`),
  which opens the usual `turn_lost` review. A drop before the first progress
  report opens `submission_ambiguous` instead.
- Brain receives that review with the stall summary. A repeated escalation of
  the same Turn changes nothing.
- A later exact terminal report can still upgrade the loss.
- So can a later exact `running` or ask (`attention`) report: a loss is the
  supervisor's inference, and the Worker's own report on that Turn proves it
  is alive. The Turn is re-admitted under a new generation, the loss review is
  resolved as `continue`, and the ask opens its own review, so a Worker that
  kept working after a stall still reaches Brain. If the Turn stops again the
  same way after Brain was handed its loss (the review was delivered, or Brain
  already disposed it), Brain is not handed it again: the Attempt is released
  with no new review and the Work returns to where Brain left it, including
  the wait (and its `-until`) Brain set while the Turn was released. A loss
  Brain was never handed, or another kind of loss (the process gone, the agent
  ended), still opens its review. A newer prompt queued behind the loss keeps
  the slot; the old Turn's report is then refused. A Turn that already
  reported done after its loss is over and is not resumed.
- A Session belongs to the newest prompt Brain sent it, whatever its Work. A
  report on an older Turn of another Work is refused and changes nothing.
  When the newest prompt is admitted while another Work's older Turn still
  holds the Session (it never reported its end), that Turn is released as
  lost, so Brain hears it, and the Session is the new Work's.

**Refused progress reports.** A `worker progress` call that cannot be applied
fails loudly, never silently. The error names the reason (the turn was
superseded, the Work is already done, the prompt is not one sent to this
Session, the turn ended) and the turn ID to use instead (`--turn-id <current>`).
An ask (`attention`) that names an older turn of the same Session is recorded on
the current turn, and the response tells the Worker to switch IDs. Heartbeats
and terminal reports from a superseded turn are refused, because they would
clear or settle the newer turn.

**Stale prompt fence.** A delivered delegated prompt whose progress signal
never arrives stays `prepared` and would fence every later prompt ("admission …
is still prepared") as well as Brain delivery. Once the provider has settled
after that preparation and stayed idle for 45 s, the next send (or a stall
escalation) marks it `ambiguous`. Delivery is unknown, never replayed, and no
longer blocks. A prompt queued behind a running provider turn keeps its fence.

**Prompt prepared, daemon stopped.** A prompt's transport marker is committed
before its first byte reaches the provider, and only a prepared prompt can be
marked. A prompt prepared by a daemon process that has since ended, with no
marker, was therefore never sent: the next daemon's reconcile pass marks it
`aborted` (`daemon_stopped_before_send`), whether or not the Worker's turn is
still live, and adds a `worker_send_unsent` Event to the Work saying the
message must be sent again (it wakes Brain unless a Worker turn owns the Work).
A prompt Brain sent while handling the Worker's question carries that review as
its purpose. It is still a Worker prompt: the same-Session repair on the next
send, `worker close -force` and the absent-Session pass release it like any
other. Host review deliveries keep their own rules.

For an owned wait, the reference is `session:<session-id>:turn:<turn-token>`.
Bare Session names and another producer's Turn do not authorize changing the
active Attempt. Without an Attempt, wait retains its usual typed external Wake.

### Agent Process Ends And Relaunch

A delegated Worker's agent program can end while its Work is open: killed
(`SIGKILL`, the out-of-memory killer), exited with a code, or replaced by an
update of the agent's program. The session host keeps the ended program with
its exit code or signal, and the watcher decides once per ended program
(`daemon/watcher/agent_relaunch.go`, planned by Brain in
`daemon/brain/agent_relaunch.go`). The decision is kept on the Session
(session-host data `agent-end`), so a daemon restart reads it instead of
judging the same end again.

**What counts as a Turn in flight.** The Turn ledger decides, never the
Worker's first progress report. A Turn is in flight when the Work's live
Attempt runs on the Session, or when the Work sent the Session a delegated
prompt (its transport started) that the agent never checked in on. That second
case is the window from the paste to the agent's first `worker progress`. A
prompt that was only prepared and never sent is not in flight. Neither is one
already released as stale, or one already reported with its agent's end.

Mewla starts the agent again in the same Session and the same conversation,
with no action from the person or Brain, when all of these hold:

- the Session is a delegated Worker of an open Work (not Brain's own host, not a
  Session the person ended, not a Worker Brain closed). The plan is asked again
  after any wait, so a Work closed meanwhile is not started for;
- it died: a signal or a non-zero exit. An agent that exits 0 between Turns is
  never started again, whatever happened to its program since (Claude Code
  exits 0 on Ctrl-C and `/exit`). An exit 0 with a Turn in flight is reported:
  "it ended itself before it reported";
- Mewla recorded how the Worker was launched (`launch_command` on the Work's
  Worker record, from `worker spawn`), the agent is installed, and its sign-in
  is not known to be gone. A Worker from before launches were recorded, idle
  when it ended, is only logged. With a Turn in flight it is reported once,
  named from its record ("Claude Code … no record of how this Worker was
  launched");
- there is a conversation to resume: the Work's transcript link (Claude Code,
  Codex, agy), else the id Mewla put on the launch (OpenCode, Pi, DSH). Grok
  records none, so it is reported, not restarted;
- its provider is not refusing every request. During a provider outage
  (`providerAvailability`) the end is held back, uses no try and shows
  "Waiting for Claude Code's provider" in the waiting look (state `waiting`,
  the Session `blocked`: no running dot, nothing asked of the person). It is
  planned again every 30 s and started as soon as the provider answers. The
  wait also ends by itself. An end whose start sends a request (a Turn to
  continue, a prompt to send again) asks for the family's one probe request at
  about 1, 3 and 7 minutes, and holding it, it is started again as that
  request. An idle end never asks: its start sends nothing, so the probe stays
  with the family's held Turns. At 10 minutes any held end is started again
  anyway. No end waits longer. Every start counts toward the bounds below, and
  Brain's event says the provider was still refusing requests when it was
  started. An agent that keeps dying stops at a bound with its cause; one that
  comes up is an ordinary Worker again, and a continuation the provider refuses
  is held as any Turn is in an outage. A Worker already at a bound is reported
  at once, not held. The wait is in memory: a daemon restart forgets it with
  the outage itself and plans the end afresh;
- it has been started again fewer than 3 times in the last 30 minutes (after 0,
  10 s and 30 s). The task also has a lifetime bound: at most 5 relaunches for
  one Turn and the continuations and re-sent prompts that carry it on, however
  far apart. Three in 30 minutes catches an agent that dies at once. Five per
  task catches one that dies the same way every 40 minutes, which the window
  alone would restart forever.

A start that fails counts as a try: the folder is gone, workspace preparation
fails, or the launch adapter refuses. It is recorded (`start_failed`, with the
error), so the backoff applies. At the bound Brain hears the real cause once
("it could not be started again (…), 3 times in the last 30 minutes"), and the
dead Turn reaches the Turn ledger. A Worker the person or Brain closed during
the wait is not a try.

The update cause ("… after it was updated", "Restarted after an update")
applies only to a death, and only when the program was replaced on disk
between the agent's start and its death.

**The relaunch never stops anything it did not start.** The old program's
children in the Worker's resource unit are left running, idle or mid-Turn: a
server the Worker was told to keep up, a build half-way. They are listed
instead. The list shows each process's command line (secrets, tokens and JSON
settings redacted) and how long it has run. It goes into the continuation
prompt and Brain's event ("Still running from before: …"). Mewla's own helpers
and the agent's own control server (Codex's app-server) are left out of the
list.

**On Windows a relaunch stops what the Worker left running.** There the old
Session's processes live in its ConPTY's Job Object, and the relaunch closes it
when the new Session takes its place. So everything the dead agent had left
running ends with it, and there is nothing to list. Brain's event says so in
one sentence ("What it had left running was stopped: on Windows it ends with
the old Session."). A continuation says it too, instead of "Mewla stopped
nothing": the command in flight may have finished or run only in part, and
nothing of it is running now. This is accepted as it is
(`jobDelegatedResourceManager.EndsSurvivors`).

**Antigravity Workers.** A delegated `agy-session` starts `agy acp` once. If
that child dies, the bridge exits with an error and leaves its in-flight Turn
unsettled. The outer supervisor alone restarts the bridge, records the attempt
and sends a continuation through the normal delegated admission path. It
resumes the original agy conversation and re-applies its model, thinking level
and mode. A refused resume never creates a different conversation. A personal
Session still uses the bridge's local three-start limit because it has no Work
relaunch supervisor. Bridge and plain `agy` commands share the `antigravity`
provider family. Each ACP turn outcome reaches the provider tracker as it is
reported, including fast refusals that finish between watcher polls. Structured
provider code and HTTP status feed the ordinary outage hold and family probe;
errors without those fields remain unclassified by the same policy as other
agents.

**One launch path for every agent, started before the old one goes.** The launch is
`work.RelaunchCommand`: the spawn launch with the agent's resume flag, and a
Model Profile route restored by `routes.ResumeLaunch`. The session host's
`respawn` starts the new program under the same Session id, resource unit and
TMPDIR. It keeps the Session's data (input receipts, so a Work event already
delivered is not delivered again). Only once the new program runs does it
remove the old ended one. If the new program cannot start, the ended Session
stays as it was. A session host from before `respawn` cannot do this. Then the
agent is reported once ("needs an update"), with no try counted, until that
host is replaced (`minHostVersion`).

**The Turn in flight after the relaunch.** Mewla waits for the new program to
be ready (90 s at most). Brain's one event says which case applied:

- **Continued.** The Attempt was live, or the dead agent's conversation holds
  the prompt (the conversation's newest user message has the prompt's digest).
  The held prompt is accepted as the Turn, and one continuation goes as a
  follow-up of it. It says the agent process died and that Mewla stopped
  nothing. It says the command in flight may have finished, may still be
  running (then it is in the list) or may have run only in part. It tells the
  agent to look at the state before repeating any step. Event: "… Mewla started
  it again in the same conversation and asked it to continue the task."
- **Sent again.** The conversation provably lacks the prompt: it was read, and
  its newest user message is older than the prompt. Nothing of it ran. A prompt
  that only waited in the agent's queue is such a one, though Claude's hook had
  already named it. The prompt was kept on the Session when it was sent (session-host data
  `delegated-prompt`, up to 60 KB). It is aborted in the ledger and delivered
  again under a new turn id. Event: "… sent it its task again: the task (…)
  had not reached the conversation before it ended, so nothing of it ran."
- **Needs a decision.** Delivery cannot be shown either way: the conversation
  is unreadable, the prompt is over 60 KB or was sent before prompts were kept,
  or it was a review follow-up. The agent is started again, the prompt is not
  sent again, and Brain gets the Turn as `turn_lost`: "Whether its task (…) had
  reached the conversation … is unknown, so it was not sent again and nothing
  is running for it: decide whether to send it again." The prompt is then
  released, so it no longer fences the Work's next send.

If the agent is not ready in time, the Turn is released as `turn_lost` for
Brain. No state reads as healthy while nothing runs for an open Turn: after a
"needs a decision" or "not ready", the Session shows `stopped` with "Task not
resumed after a restart" (or "Not ready after a restart") while its agent lives. The
line stays until the agent works again. While Brain still holds an earlier
review of the Work, the report is asked again every 10 s until Brain has it.

**Codex.** A Codex Worker is a TUI attached to its own app-server. The
app-server runs the thread and its turns, and Mewla sends, approves and
interrupts through it. A Codex relaunch is never a bare `codex resume`
(`agentevents/codex/relaunch.go`):

- While the old app-server still answers on the Worker's control socket,
  nothing is started. Seen live with Codex 0.170.0: a SIGKILL of the TUI leaves
  its app-server running. The app-server then drains: it finishes the turn it
  runs, refuses any new client ("Server is draining", so a TUI cannot attach
  to it again) and exits. Until it exits it is also the thread's one writer,
  so another app-server cannot resume the thread ("already has an active
  writer"). The relaunch waits, uses no try, and shows "Restarting after its
  turn ends". The turn goes on and reports itself through the app-server
  (structured events, approvals and the Worker's own progress report). The
  wait is planned again every 30 s. After 30 minutes Brain is told
  ("its app-server is still running …"), and the app-server is not stopped.
- Once it is gone (or when it died with the TUI), a new app-server is started
  the way a fresh Codex Worker's is: trust, MCP servers, the model, a Model
  Profile route's provider (`model_provider` and its `model_providers` entry), and the permission
  flags as `-c approval_policy=… -c sandbox_mode=…` (a remote resume refuses
  them on the TUI: "Permission overrides are not supported when resuming a
  remote task"). The TUI resumes the same thread through it (`codex resume
  <thread> --remote <socket>`). The Worker's control socket becomes the new
  one, and structured send, approvals, interrupt and events follow it there.
  A Turn still in flight then (one the app-server died in, or one that ended
  without the Worker's report) gets its continuation through that new
  app-server, like any other agent.

The app-server and everything it runs (its MCP servers, the command of the
turn it is finishing) are the agent's own, so they are left out of the
survivor list.

**Staggering.** After a mass death (an out-of-memory sweep, say), relaunches
of different Sessions start at least 5 s apart. A Session's own retries are
spaced by their backoff instead.

**Words.** Brain gets one Work Event in plain words. A relaunch is a
non-actionable `session.relaunched` event. An agent not started again opens the
usual `turn_lost` review once, worded with the cause and the reason ("Claude
Code exited with code 1; not started again: it was started again 3 times in the
last 30 minutes and ended each time."). When Brain still has an earlier review
of the Work (the result the Worker reported before it died), the loss opens as
soon as that review has left Brain.

The Session carries `relaunch` (`state`: `restarting`, `waiting`, `restarted`
or `stopped`, and a short `line` in a person's words). The app shows the line on
the Session's row and the Work card ("Restarted after a crash", "… after
running out of memory", "… after an update", "Stopped after 3 restarts",
"Waiting for Claude Code's provider"). It shows the state word (Restarting,
Waiting, Restarted, Stopped) in the Session header; a waiting Worker's card row
ends in "Waiting" with no dot. The exact signal or exit code is in
Brain's event and the daemon log, never in the app. A line stays until the
agent shows something newer (restarted: work, a request, or 10 minutes).

Restarts:
- Daemon restart: Sessions live in the session host. An agent that ended while
  the daemon was down is decided on the first poll with the same rules. An end
  that was already decided keeps its stored decision, and a report Brain
  already has is not sent again. The bound counts recorded relaunches.
- Session-host restart and computer reboot end every Session. Unchanged: a
  mid-Turn Work is released as `turn_lost` once the Session is proven absent;
  nothing is started again.

### Model-Led Continuation

Normal operation is one command per decision:

```sh
mewla worker send -id <session-id> --work-id <work-id> -text '<scoped follow-up>'
mewla brain work update -id <work-id> -status done
```

Sending a follow-up mints an internal Turn identity. Exact acceptance records the
receipt, retires the previous result/Attempt if present, and starts the new Attempt
in one transaction. There is no accepted-but-non-owning Worker stage and no second
`resolve continue` call. Host delivery receipts remain separate from Worker
execution; delivering a notification cannot take Worker ownership.

A follow-up sent under a claimed review is a review-purpose admission that is
prepared while the old Attempt is still active. If Brain resolves that review
(`continue` or `wait`) before the Worker's first signal, the signal still lands:
acceptance relinquishes the old Attempt and starts the follow-up's Attempt. A wait
holds no Wake while an Attempt is active, so nothing is lost by landing it.

Unknown delivery is a fact: the input may have arrived. Brain decides whether to
inspect a receipt, reconcile effects or send another attempt. A new Worker send
is allowed after an unknown outcome, including after restart. The previous
receipt remains evidence. Repeating an identical transport receipt is idempotent;
a newer model-directed submission has precedence over late old acceptance.
The persisted submission sequence determines this order, not timestamps or
lexicographic random tokens.

A notification contains result data, not a generated command program.
`resolution_required`, `resolve_command`, the Worker send handling/event/revision
flags and the `AcceptReviewFollowUp` transition are removed. Explicit Work
updates can record acceptance during a Host turn without acquiring a capability.
The optional typed wait/recovery APIs remain available for explicit scheduling
and redelivery decisions; they are not prerequisites to normal delegation.

### Responsibility Change

| Concern | Before | Now |
| --- | --- | --- |
| Decomposition, ordering, coordination | Brain constrained by runtime choreography | Brain decides from context and user boundaries |
| Follow-up | Send with review capability, then resolve to activate | One accepted send activates execution atomically |
| Completion | Bounded provider end or criteria flag could complete Work | All reports are results; Brain, the user, or the runtime's settle judgment accepts Work |
| Unknown input | Unresolved admission prevented another mutation | Preserve uncertainty; Brain may submit a new attempt |
| Notification | Resolve instruction and frozen metadata gate | Factual result; no mandatory acknowledgement |
| Missed check-in | Clock exception woke Brain | Runtime supervises progress and reports actual loss |
| Host interruption | Unchanged decision could be re-admitted | Delivered fact remains visible, independent facts proceed |
| Source writes | Blanket writer/worktree rules in earlier design brief | Contextual model coordination; no exclusive-writer mechanism |
| Persistence and permissions | Exact receipts, atomic store, owned Sessions | Retained implementation correctness and actual permission boundaries |

The retained Attempt is execution correlation, not a source-writer lock.
Review/handler fields are internal notification bookkeeping, not a model-managed
lease. Wake represents a requested future input, not an invented program plan.
Completion policies remain descriptive Work metadata; neither policy starts
follow-ups or accepts Worker reports. No compatibility or migration layer is added.

### Completion Loop

The canonical path is Worker report, durable Turn/result, Work-change event,
serialized Host admission, receipt-confirmed delivery, Brain decision, durable
Work closure, then removal of the exact completed owned Session. The server
subscribes before its startup snapshot and reconciles durable Work changes;
heartbeat polling and client snapshot reads are not required producer wakes.

Only current provider execution defers internal result input. Delivered review
metadata is history, not evidence that Brain is running. There is no global
delivered-review gate or global single-unfinished-handler validation. Exact
terminal or superseding Turn evidence retires interrupted handlers; accepted
delivery remains consumed across restart. Unresolved results remain available
for ordinary model decisions without a mandatory receipt-resolution command.
Provider transcript probe errors defer mutation until evidence is readable.
A Worker's transcript link is proven from the live process only when its agent
does not announce its conversation. For a Worker whose agent does (Claude hooks,
Codex), the agent event Hub's binding is the proof, and a new binding (a `/clear`
or a resume) re-proves the link at once; the 30 second recheck remains only for
Workers the Hub has no binding for. The Hub is in memory, so after a daemon
restart Claude's binding returns on the Worker's next hook; until then the
launch session id names its transcript directly.
An incomplete discovery inventory also cannot prove process death: restart
reconciliation requires an authoritative absent Session probe before recording
loss. Present or unreadable Session transport preserves the original Attempt.

Terminal summaries come from the canonical lifecycle result, with the Session
reference matched by exact Work and Turn identity, never the first running
progress row. Repeated terminal Control/provider reports are idempotent for the
current Turn; superseded identities cannot mutate a reused Session.

`work update`, typed disposition and explicit Work close share cleanup. Cleanup
is derived from closed Work and each Session's current delegated Turn rather
than a second persisted workflow; the only record kept is a `reclaimed` mark on
the exact Turn once its teardown finished, so finished Sessions are not torn
down again on every reconcile.

A delegated Session exists only while it has something of its own to do. It
is reclaimed when its Work is closed; when its Work is open, a newer Worker
holds the Work's newest Turn and its own last Turn is a day old (Brain does
go back to an earlier Worker of the same Work, an author and a reviewer taking
turns); or when it is the Work's own Worker, the
Work waits and the wait has ended (the wait's `-until` or default end, a keep
verdict's end, or for a question or a runtime event 24 h after the wait
began). Until then the Work's own Worker keeps its conversation: a reviewer
waiting for the author's push, a Worker waiting on an answer. An `until_done`
Work keeps its Worker while it is open, and a result Brain has not settled
keeps it too. A Session with an Attempt or a prompt on its way in is never
reclaimed. A Session the person holds is never torn down, whatever closed its
Work: one an app has on screen (`set_active_worker`), and one whose composer
holds text the person typed and has not sent (`session_draft`, reported by the
app as it changes, kept in the daemon's memory for a day at most). A Worker the
person wrote to (below) is kept, when superseded or past its wait's end, for a
day after that message. The Turn need not have reported its end: a Worker that stopped
without a report, was released as lost, ended on a provider error that will
not be retried, or had its Work closed under it is reclaimed too, once its
Session rests. Resting is decided by the agent's own record (its hooks or
app-server, else its transcript): a last turn that ended at least 60 s ago is
rest, a running one is not, whatever the composer shows (Claude's `Resend
your message to try again` or `Once fixed, resend your message` placeholder
after a provider error). The screen only vetoes: a working spinner or
background shells, agents or monitors of its own keep the Session. Without a
readable record, the screen must sit at the agent's empty input prompt,
unchanged for 60 s. A Session that is closed for any of these reasons, or is
an open Work's Worker whose turn reported done, still waits for rest. Until
then the teardown waits, which is not an error; a wait that lasts 10 minutes
for the same reason is logged once with that reason. A closed Work's Session
whose turn reported its end goes at once, unless the person wrote to it after
that turn: then it too waits for rest (before 12-04 it was torn down at once,
cutting off a Worker answering the person). Besides Work changes and
startup, the 10 s supervision pass runs this cleanup; a Session the pass was
refused is asked again only by a later Work close or restart. A finished
scheduled-action run (Calendar) reclaims its Worker Session the same way: once
the run is completed or failed and the Session rests, through the same
teardown (its model route and Codex resources are released), and never while
Brain has given that Session open
Work since. A refused, failed or retryable teardown is never
marked. A completed Session whose pane id now belongs to another process or
pane generation is a final refusal for that record, so it ends the startup
retry instead of repeating every 10 seconds. Releasing a Session that has no
route binding writes nothing. Startup and durable Work-change events recover a
decision saved before teardown. Under the Session input lock, teardown rechecks
the exact Turn, pending admissions, delegated ownership, and process/pane
generation. A newer execution, user Session, Host or uncertain result is not
eligible. Resource/route release failures remain errors and can be retried
without undoing acceptance or replaying a notification. This guarantees durable
deduped results and idempotent effects, not exactly-once model execution.
Control reports a post-decision cleanup failure as `brain_work_cleanup_pending`
and includes the saved Work (and resolved Event for a typed disposition). It
does not imply acceptance failed. Cleanup during a decision is scoped to its
Work; unrelated historical cleanup conflicts remain visible in reconciliation.

### Settlement

A Work is open only while something real is pending. Two kinds of decision
keep it that way, and they are kept apart on purpose.

**Facts, decided in code.** A Work is never touched while a Worker Attempt is
live, a prompt is in flight, Brain is reading its result, a question awaits the
user, a wait awaits a future input, or the person's latest message to its
Worker has not been acted on (it arrived less than 3 minutes ago, or the
Session it went to has not rested since).

**The person writing to a Worker** (12-04, `brain/person_message.go`). What the
person sends from a delegated Worker's Chat is a follow-up on that Session's
Work: a `person.message` event (not actionable: Brain is not woken, the Worker
already has it; Brain's `work list -id`, the closure judge, the progress judge
and later Workers read it), and a closed Work reopens whoever closed it
(`lifecycle.ActorPerson`; Brain's and the runtime's closes stay final for
Brain). Text typed into the Terminal goes to the agent key by key and is not
seen.
A Worker whose Session ended with its Work still opens in the app as its
conversation, read only (the computer keeps it by the Session's last run): from
Work detail's Worker row, from a closed Work's line in Brain's thread (its sheet's
Open conversation, which asks the computer who worked on the Work), and from a
Work card's one-Worker row. A closed Calendar run closes its Work
(a failed run cancels it; Calendar already posts the failure to the thread).
The run's result, or its failure reason, rides the closing event as the Work's
last result (up to 2,500 characters), so the progress judge and the leftovers
read it like a Worker's; a run that wrote nothing has none and the judge says
so. A scheduled run's Work closes by fact in about a minute, before the judge
has read it once; it is still read once, within a day, so its row says what the
run did. When Brain closes a Work it checked itself, `mewla brain work close -id X
-status done -reason "<what was checked, and on what>"` stores the reason on the close
event, and the judge reads it beside the Worker's last result and the result
file that names, never in place of them (with no Worker result it is the Work's
last result; revision and actor default to the current one and `brain`); a
runtime close's reason is not one.
Run while handling the Work's own Event (the Host lane is held), the same
command ends that handling with a complete (or cancel) disposition whose
summary is the reason, instead of being refused; a close with no handling
behind it is still refused while the lane is held.
A newer occurrence of the same item supersedes an older open one. A newer
resource-pressure sample, or recovery, supersedes an older pressure Work unless
Brain is reading it right now. A prompt that never became an Attempt, whose
Session runs no turn, stops fencing the Work after 10 minutes and is marked
delivery-unknown; it is never replayed.

**An unfinished result is never closed by the runtime** (12-04). A Work whose
result is not finished is left out of judgment entirely: outcomes on its
progress checklist not done (unless the checklist is `unmeasured`), the
Worker's last progress report blocked, needing a person or failed, or a failed
turn. It stays open until Brain closes it or gives it an owner; once Brain has
read it and nothing owns it, it goes on the no-owner list below. Before this,
`acelabs-gcp-reauth` (dbb37dfa) stopped at a passkey step with 0 of 3 outcomes
done, Brain answered in prose, and the judge closed it as done 2 hours 20
minutes later because the done criteria allowed "stopped at a person step".
Done stays implicit only for a complete result; Brain's own `-status done`
closes any Work.

**Judgment, made by a model.** When none of those facts holds (and the last
fact is at least 3 minutes old, so a Work Brain just created is not judged
before its Worker starts), the Work is a candidate. A `WorkJudge` is given the
Work's objective, its recent events including the Worker's result, every wait
set on it (what Brain named with `-wait-for`, kept readable after the wait is
released), and the chat between the user and Brain since the last event, and
returns `done`, `cancelled` or `keep` with a reason. Its own earlier keep
verdicts are not shown to it: a keep is never argued from the last one. The
distinction it is given (11-21): when the delegated result is in and accepted
and what Brain or the user names is a different, later step (a check, a
follow-up, a release, the owner's own try, a decision the owner owes), the
Work is `done`, and that step gets its own Work, a calendar item or a
question. Only when this same Work's outcome is not delivered yet and the
context names what will deliver it is it `keep`. The production judge runs the user's own Claude Code once, headless, the way
Watch's judgment does (`watch/judge_agents.go`): Sonnet in print mode, no
tools, MCP servers, hooks or saved session, only the user's own settings
(they carry how this person signs in), in an empty directory. The call never runs under the
Host lane lock.

`done` and `cancelled` close the Work as actor `runtime`, pinned to the Work
revision the judge saw, so a Brain or user action in the meantime wins.

`keep` is a state, not an end. It records `brain.settle_kept` and saves the
verdict on the Work (`kept`: the judge's reason, the revision and the time).
While that revision stands, the Work shows `waiting` with `wait_for` in the
judge's words (for example "owner decision on the rate-limit options"). It is
judged again when something happens on the Work: a lifecycle change, a new
Work event, or a Brain message that names the Work by id or title. It is also
judged again once a day. A keep is a wait with an end: `kept.since` is the
first keep at that revision and `kept.until` is 24 hours later, and a keep
judged again at the same revision carries both, so the end never slides.
Nothing closes a kept Work at its end; it goes once on Brain's list of Works
with no owner (below), and Brain closes or continues it.

**Works with no owner** (`brain/no_owner.go`, 12-04). Every open Work has one
live owner: a Worker Session on it (an Attempt or a prompt in flight), a
Trigger, a time (a wait's `-until` or the judge's keep, until it passes), a
question the person has not answered, Brain while one of its events is with
Brain, or the closure judge for a complete result nothing else holds. Brain's
named wait and the judge's keep have no producer, so each has an end
(`wake.until`, `kept.until`): `-until` when Brain gave one, else 24 hours
(`WaitDefaultEnd`). Once a minute the daemon, with no model, looks for open
Works with none of these: a wait or keep past its end (`wait_ended`,
`keep_ended`), an unfinished result Brain has read (`not_finished`, after
the 3-minute quiet), and a complete result the closure judge has not closed or
kept for a day (`unsettled`: the judge keeps failing, or the Host has none). A Trigger whose firings do not reach Brain is listed too, with its `trigger_id` and once a day until resolved: its Work is closed (`trigger_closed`, whatever the status) or has refused its oldest firing for an hour (`trigger_held`: another event of it is with Brain, or a Worker owns it; `brain/trigger_watch.go`). A firing Brain read and left with no conclusion for 24 hours is listed the same way (`trigger_unsettled`): it is what the Work page has under Stuck. An open Work that waits on something only the person can do while nothing asks them is listed once per wait, whatever owns it (`unasked`): the progress judge reads it (`waiting_on_person`), and Brain asks, or records why not: `mewla brain work event -id X -kind ask.kept -summary "<why>"`, which the judge reads from then on. It is not listed while Brain is still on the Work's result or has moved the Work since the judge read it. A Work closed done whose last result names something left
undone is listed too (`leftovers`): the progress judge, which reads a closed
Work once more for how it ended, returns them in `leftovers` (a setting not
changed, a check still to run live, a step the person must take, a change not
released), a model judgment with no keyword rules. It reads the Worker's last
result whole and any result file that result names, and a leftover is a step
someone must still do and nobody owns yet: what the result shows done, a detail
nobody proved, something nice to know, a step the close reason or result hands
to another Work, card, Trigger or Worker (it also reads the titles of the other
open Works), or one that belongs to a person outside Mewla who was already told
is not one. A Work is judged on what its own objective assigns: when the
objective names one part of a shared brief ("do part A"), the other parts are
other Workers' and not its leftovers; a record the brief asked for that the
result does not restate is not one either, since Brain closed the Work after
reading the result. The files it reads are the objective's (absolute path, or
a bare name beside one named by path; two at most) and, separately, the
result's and close reason's (two at most, so the brief cannot crowd out
`RESULT-A.md`); a note's archived previous version is never one. A note
compaction Work (`note-compaction:`) is judged on its own budget and keep rule,
with the note's measured size (eval: `MEWLA_LEFTOVERS_EVAL=1 go test
./brain -run TestLeftoversEval`). They reach Brain in one Work
`no-owner:<time>` ("Works with no owner") with one actionable `work.no_owner`
event listing up to 8 (Work id, title, status, why, the person's last line,
what the wait named, what is unmet, since, for how long); Brain's event input
carries it as `no_owner`. A Work is listed when it loses its owner and, while
Brain leaves it with none, again once a day on the next list until it has an
owner or is closed (the mark is `unowned.listed`/`listed_at` on the Work, the
lifecycle revision and time it was listed); leftovers are listed once
(`unowned.leftovers_listed`), and so is an unasked wait
(`unowned.unasked_listed`). While Brain has a list (delivered or being read)
nothing new is raised, unless Brain was handed it over a day ago and still
holds it (a quarantined delivery): then the next list carries its Works. A
list Brain has not been handed yet is replaced by a newer one carrying its
Works first, unless it is full (the rest, unmarked, wait for the next list).
Brain gives each Work an owner or closes it; nothing is closed or changed
behind Brain's back. The list never reaches the person: these read-once list
Works (and the permission-answers list) are left out of `current_work`. The list's own Work closes as a fact (actor `runtime`, no judge
call) once Brain's reading ends. On the first start with ends, every open wait
without one gets the default end from that moment (written once), so the
upgrade raises nothing. Before 12-04 the list held only waits past their end
(`overdue-waits:<time>`, `work.waits_overdue`).

**Things** (`brain/things.go`, `state/things.json`, 12-25). A thing is what the
person would call done on its own; its Works take one row on the Work page.
`worker spawn` (without `-work`) and `brain work create` name it (`-thing <id>`
or `-new-thing "<name>"`) or are refused with the open ones listed
(`thing_required`); with `-work` the Work keeps its thing and naming one is
refused (`thing_kept`). It is a label no lifecycle reads, in a state file of its own
so an older daemon still starts. Mewla's own Works (a scheduled run's, a
Trigger's, resource pressure, the read-once lists) are in none and stand alone.
The person moves a Work (`with`, by naming another Work of the thing) or names
the thing, and Brain's `mewla brain thing move` or `rename` of what they set is
refused; a name they clear gives back the one before theirs (`name_before`). A
thing of one Work (cancelled ones not counted) ends with it; one of several
stays, under Waiting, until `mewla brain thing close`, the person's own close of
its last open Work, or its next Work, and goes on Brain's list as
`thing_open` an hour after its last Work closed, then once a day. Open Works in
no thing (from before things) are Brain's to sort: one read-once Work
`unsorted:<time>`, again a day later while any is left; what the person had
merged became things of theirs. The progress judge reads the thing's other
Works and writes a line and a word for the whole in the same call; they are
shown until one of its open Works moves (`said.of`), a Work waiting for a
scheduled run, which has no row, counted on both sides.

**The person's words on a Work** (`shown.asked`, `brain/shown.go`, 12-25). They
are messages about that Work, or none, and none is common: Brain starts much
Work for a teammate's message, a review or an alert. The progress judge decides,
in its one call, with Brain's title and the brief in front of it, the brief a
Work names in its context folder ("Read BRIEF.md in the context folder")
included. It first says what the Work is about, then which messages are about
that, each with what Brain had said before it (both ends of its last replies,
where a question stands, and what their ask blocks ask) and what is on record of
it (it answers an ask Brain put on this Work or another, or was sent on one's
page). A message is put to it for a Work until it is half an hour old (Brain may
not have acted on it yet), then only if it was chosen. One judgment reads the 60
oldest unread messages, the 24 newest and those on record as about this Work;
the rest wait for the Work's next judgment, and only what was put to it counts as
read (`asked_read`). A chosen message stays until two judgments call it unrelated
and none between picks it (`doubted`); meanwhile the acceptance read leaves it
out. When what is shown is about something
else, the judge says so (`misread`), and the title, line, steps and checklist
start over from the brief, except what the person set: only for a row from before
this, or one whose every message was held wrongly. An answer without `asked` changes no words.

An open Work written before this (`shown.format` 3), and one closed in the last 7
days that holds words, is read once more, when no Work with news waits. Until
then no words are shown on it, and the acceptance read takes none from it. That
reading keeps the words it cannot place, and asks again. A Work closed longer ago
is not read again and shows the words it holds, as before.

**Work placement and unread replies** (`brain/work_list.go`, `brain/told.go`).
The Work index counts a thing once when a Worker is executing one or more
parts. Routine Trigger checks and the runtime's maintenance lists stay out
of those counts. Questions, failures and stalled handoffs remain visible.
A scheduled check is a time to look again. Only a recorded completion
puts an item in Done, which keeps up to 100 items from the last seven days.

A reply about a Work can be unread in Chat independently of its placement.
Brain can link several Works in a single reply. Each link
(`mewla://brain/work/<id>`) with more than a question about that Work can
carry its own receipt. The computer keeps them in `state/told.json`.
`brain_told_seen` names the replies (`told`, by Work) visible in Chat or
covered by an open Work detail page in the foreground. Browsing the index
sends no receipt. For an older app without `says_news`, `brain_work_read`
settles all replies about that Work. Unseen replies and receipts each
last 30 days.

**The acceptance read** (`brain/acceptance.go`, 12-10). Brain owns acceptance,
and how much checking is enough differs per person and per Work, so the
runtime dictates none of it: no checklist, no required field, no rule per kind
of Work. It reads each claim Brain makes about a delegated Work's result once,
with a model: a close done by Brain or by the closure judge (within 12 hours;
not a person's, a Trigger's, a Worker's own or a scheduled run's close by
fact), and a relay, Brain's replies to the person about an open Work's newest
Worker result (a reply that links the Work, by its whole or 8-character id, or
one written while Brain handled the Work's event), once they have been quiet
for 3 minutes; each settled relay is its own claim. A Work no Worker reported
on, a cancelled one and the runtime's own lists are not read. The read
compares what the claim rests on (`checked`: `worker_report`, `own_check`,
`live_system` or `none`) with three bars: the shared method (the `## Review`
section of the workspace's `policies/delegation.md`), the person's own bar
(their `profile.md`, learned from their words) and the Work's own acceptance
(its brief, later messages, the person's asks), and sees the Work as it stood
at the claim: the brief and the files it and the result name, the Worker's
result, reports, events and transcript tail, the close reason, the other open
Works. Only a clear, material gap nobody owns is a `gap`; proportion is the
model's (a routine read, an answer or a scheduled run's result needs no
further check, and a claim that states no check is not a gap by itself). The
read is kept on the Work (`acceptance`: claim, checked, gap, reason, cost),
and a gap is a Work event (`acceptance.gap`) and goes on the no-owner list as
`unchecked`, once per claim, whatever owns the Work. Brain reopens the Work and
checks, or keeps it and records why what it checked is enough: `mewla brain
work event -id X -kind acceptance.kept -summary "<why>"`. It never blocks a
close, never reaches the person and changes nothing by itself. Acceptance and
progress checks follow Brain's agent unless their respective `Work acceptance`
or `Work progress` row in [routing.md](brain-and-work.md#worker-routing) picks
another. An invalid row or unavailable agent leaves the check unanswered.
The progress judge's loop makes at most two acceptance reads per minute
(replay: `MEWLA_ACCEPTANCE_REPLAY=<copy> go test
./brain -run TestAcceptanceReplay`, see the test).

**Permission answers** reach Brain by the same lane (`brain/grant_answers.go`).
A sealed permission card (granted, or Not now) writes its one line to a Work
`grant-answers:<time>` ("Permission answers") with one `work.grants_answered`
event. Brain is woken after the list has been quiet for 20 seconds, so cards
sealed in one go arrive as one event; a card sealed before that joins the
unopened list (a newer Work carries the older lines and replaces it), and one
sealed while Brain reads the list starts a list of its own. The Work closes as a
fact (actor `runtime`, no judge call) once Brain's reading ends, like the
no-owner list, and the stale sweep and the closure judge skip it.

**When the judge cannot answer** (the route refuses it, it is killed, rate
limited or times out, or its reply is not a verdict), nothing is decided: every
Work stays as it is, shows in the stale list below, and is judged again after
a wait that grows with each failure in a row: ten minutes, doubling, at most a
week, both for all Works (they share the route) and for the Work that failed, so
one that can never be judged does not hold up the others. A Work that changes
is asked again after ten minutes. A success, a message of yours to Brain,
choosing Brain's agent or the provider answering again ends the wait; a restart
of the daemon does not. The judge that sorts Works by kind for Stats waits the
same way, and a Work it gave no kind is not asked about again until its title
or brief changes. The progress judge and the acceptance check wait the same
way, over restarts too. For them two calls failing in a row count as the route,
and every Work waits on it; something new (a report, a turn ending, a close)
waits at most an hour. A claim is only checked within 12 hours, so a route down
longer than that leaves it unchecked. A failed judgment is not a verdict, and before 11-21 this fallback
closed every Work whose result Brain "read" during a provider outage, and
reclaimed their Sessions. Only a Host agent with no judge at all (the headless
judge runs Claude Code; a codex or pi Host has none) keeps AGENTS.md's promise
without one: a Work whose result Brain read (its handling of a delivered result
ended) with no Attempt, wait, question or prompt left closes as actor
`runtime`, and its Sessions are reclaimed; a follow-up or `work update`
reopens it, and a Work Brain named a later step for with `-wait-for` after that
result stays. One failure stands for every Work for 10 minutes, so a route that refuses
is asked once, not once per Work. The log line names the route the judge's
headless Claude used (the base URL from the user's Claude settings, which is
Mewla's gateway when the Claude takeover is on, else the daemon's environment)
and what that route answered,
e.g. `the model route http://127.0.0.1:3427 … answered HTTP 403: Insufficient
account balance`. Claude Code prints any upstream 403 as "Failed to
authenticate", whatever the upstream meant.

**Stale list.** `mewla brain context --json` carries `stale`, information for
Brain and never a gate. `stale.work` holds open Works with nothing live on
them: `kept` (listed at once, with `wait_for`), `result_read` (Brain read the
result over 2 hours ago and recorded nothing) and `idle` (no result, quiet
for 2 hours). `stale.sessions` holds delegated Sessions unchanged for 30
minutes whose Work is closed or that have none. Each list is oldest first,
at most eight entries.

**Undo.** A runtime close is the only reopenable close. Brain's `work update`
or `worker send -work-id` on such a Work reopens it first (`work.reopened`).
A close by Brain or the user stays final.

Executable Given/When/Then contracts, deterministic CI commands and the bounded
opt-in provider gate are documented in [Behavior Testing](behavior-testing.md).

### In the app

Brain's Work shows as slips in the conversation and in one Work surface (a
column on wide screens, a sheet on phones, opened from the cat's tail row
or ⋮ → Work); see
[Brain and Work](brain-and-work.md#follow-the-work). The app reads
`current_work`, then `open_work` (every unfinished Work `current_work` leaves
out, newest first, with its status, progress mode and wait; Brain's own
context keeps only the bounded `current_work`), and maps each lifecycle onto six marks in
`brainWorkLifecycleStatus` (`client/core/work/surface.ts`).

**Workers of a Work.** A Work can be run by several Worker Sessions over its
life: `mewla worker spawn -work <id>` hands it to a new Session while Brain
handles the previous result. Each `current_work` and `open_work` entry lists
them as `worker_sessions`, in the order they joined, live and finished:
`session_id`, `name`, `executor_id`, `provider`, `state` (`running`,
`blocked`, `done`, `failed`, or `ended` for a Session that left without a
result), `summary`, `phase` (live only), `live`, `joined_at`, `ended_at` and
`updated_at`. Membership comes only from the Work's admissions and delegated
turns; the name and executor a Session had when it joined are kept in
`state/work_workers.jsonl`, so a finished Worker is still named after its pane
is gone. A Session reused by another Work is finished for this one. A closed
Work is in neither list; `brain_work_detail` (`id`: the Work id) answers its
`work` with the same `worker_sessions`. `attempt_session_id` stays: it is the
one Session that owns the Work right now.

**A Session's Work.** `brain_session_works` (`session_ids`: up to 200 Session
ids, a Worker on another computer by its `rw-` id) answers `works`: for each
Session a Work of this Brain last prompted, `session_id`, `work_id`, `title`
(the person's title when set), `status`, `reviewing` (Brain has a result and
decides on it: the page's Reviewing), `review_queued` (a result waits to reach
Brain: the page's Ready), `asks` (Brain asks the person about it) and
`updated_at`. It is read only and comes from the same
admissions as `mewla gc why`: a Session no Work of this Brain prompted (a
plain terminal, one lent here by another computer's Brain) is left out, never
guessed, and a Work deleted since is left out too. A Worker's page opens its
Work through it, finished Works included; a computer older than it answers
`unknown_message_type`, which the app does not ask again. The app asks for one
Session at a time, asks again after a reconnect or a change in Brain's current
Work, and opens nothing from an answer that arrives after the page, the
computer or the link it was asked on is gone.

**A Work's thread and deliverables.** `brain_work_detail` also carries the
page Work detail draws, built by the daemon from its own records
(`brain/work_thread.go`, `brain/work_deliverables.go`); the client parses no
text for it.

- `thread`: the newest 120 items, oldest first, with `thread_earlier` counting
  the rest. Each has `id`, `kind`, `at` and, by kind, `text` (cut at 3,000
  characters, then `clipped`; a Worker's report kept only as its 160-byte line,
  the rest lost, is `cut`), `session_id`, `name`, `executor_id`, `state`,
  `choices`, `answer`, `lines` and `files` (the keys of the deliverables it
  named). Kinds: `person` (a message of yours the judge linked to the Work, or
  a reply from its page), `dispatch` (a Worker joining; the first carries the
  brief), `worker` (a result: `state` `done`, `failed`, `needs_input` or
  `uncertain`, its report in full; a Calendar run's result is one named
  Calendar), `question` (what Brain asked, its `choices` and your `answer`),
  `brain` (what Brain's reply says of this Work), `system` (`state` `stopped`, `snoozed`, `done`,
  `cancelled` or `closed`) and `updates` (the judge's routine lines and Worker
  artifact reports between two items, as `lines`). Brain's replies belong to a
  Work only by structure: the Brain host turn that handled it (`pres_turn`
  `work_id`, from acceptance to settling), the turn in which the Work was
  created, an explicit `mewla://brain/work/<id>` link or a `mewla-ask` block
  with `work=<id>`. A Work merged into this one adds its items.
- A reply about several Works, each part opened by a line with that Work's link
  (the headings Chat draws, one rule held by
  `client/core/timeline/workHeaderCases.json`), counts for a Work only by its
  own part, up to the next heading. A Work it heads no part for takes what
  stands before the first heading only when those words link it or name its
  title, never for the Host turn alone. A link alone at the reply's end, with
  nothing under it, heads no part: the whole reply is that Work's. A
  `mewla-ask` block with `work=<id>` counts for that Work wherever it stands,
  and no other. The progress and closing judges and the acceptance read the
  same cut (`brain/reply_parts.go`). An ask reads on the page as its question
  and answers in words.
- `deliverables`: up to 40, newest first, deduplicated by `key`: `kind`
  (`image`, `video`, `pdf`, `html`, `document`, `folder`, `pull_request`,
  `page`), `name`, `at`, `from` (the thread item that named it) and, by kind,
  `path` and `workspace_path` (inside Brain's workspace), `title` (a document's
  first line, a page's `<title>`), `modified_at`, `images`, `count` and `index`
  (a folder of pictures, or one with an `index.html`), `url`, and for a pull
  request `repo`, `number` and `state` (`open`, `merged`, `closed`, read with
  `gh` and kept for ten minutes; absent when unknown). Only files that exist
  are listed. A web page is listed when a Worker's report, a Calendar run's
  result or the Work's reference names it, or when Brain hands it over: its
  address written out, a link whose words are the address, or a link opening a
  paragraph. A page linked from words inside a sentence or a list is a source,
  one in a quote or code block is part of what is quoted, and a `localhost`
  address is nothing to open: none of them is listed. A bare `#123` becomes a pull request when the Worker's project has
  one GitHub origin. A file a Worker on another computer named is that
  computer's: `computer` (its pinned daemon id) and `computer_name`, its `path`
  as it is there (relative names joined to the Worker's folder there, `~/`
  kept), keyed `computer:<id>:<path>`. Nothing is looked up for it, here or
  there, while the page is built (so no `title` or `modified_at`, and one that
  is gone shows only when opened). The app opens it as a `<computer>:<path>`
  read by that id: the other computer allows or refuses it, an offline one
  says so, and a file at the same path on this computer is never read instead.
  Result actions skip such a Worker's paths and folder too.
- `progress.outcomes[].proof`: the keys of the deliverables that prove that
  outcome, attached by the progress judge in the call that marks it (the judge
  sees the same list, numbered, with who named each and in which words). A
  deliverable is on one outcome at most; absent in a judgment made before
  proofs. A closed Work's judgment of how it ended still moves proofs, never
  marks.

A Worker's `worker progress --event-kind artifact` report is kept as its own
`worker.artifact` event on the Work, one per distinct report, without moving
the Work's revision; the turn's own result event is still one per turn. A
report summary longer than 160 characters keeps the 160-character line as
`summary` and the whole report, up to 12,000 characters, as the event's
`result`. A `user.replied` event records Brain's `question`, its `choices` and
its `recommended` choice with the answer.

**A result's next steps.** Each Work result row in Brain's thread
(`source: work_result`) carries `work_actions`, and `brain_work_detail`
carries the newest result's as `result_actions`. They are only what the daemon
can show is there (`brain/work_result_actions.go`):

| Kind | When | Fields |
| --- | --- | --- |
| `pull_request` | A GitHub pull request or GitLab merge request URL is written in the result's summary or details | `url` |
| `git_review` | The Worker's project has uncommitted changes now; only on the Work's current result | `session_id`, `cwd` (the repository root) |
| `file` | The result names a file that exists inside the Worker's project; only on the Work's current result | `session_id`, `cwd`, `path` (relative to `cwd`) |
| `brain_file` | The result names a file in the Brain workspace, or the Work's context is one | `path` (relative to the workspace) |
| `brain_folder` | The Work's context is a Brain workspace folder (its worklog) | `path` |

A result that names none of these, from a Worker whose project is unknown or
clean, has none. The project is the cwd the Worker joined with
(`work_workers.jsonl`), else its live cwd. `Work.next_action` is Brain's own
note: it is not on the wire and never fills a result's text.

### User Decisions

The user acts on a Work from its slip. Each action is one typed request
(`brain_work_action` over the app WebSocket, `Service.ActOnWork`) that changes
the Work in one replacement and appends one `user.*` or `brain.work_closed`
Event with `source_name: user`, so Brain reads the decision as a fact.

| Action | Daemon effect | Event |
| --- | --- | --- |
| `reply` (a choice or free text) | Submitted to the current Brain host through the same admission as any user message (`SubmitExternalUserInput`, receipt `work-reply:<work>:<request>`), as `Re: <title> (work <id>)`, Brain's question quoted, then the text and, when the reply carries files, the same `<mewla_attachments>` tag a chat message ends with (the files are uploaded first; the daemon refuses any path outside the upload store with `attachment_not_uploaded`, and a reply needs text or a file). Once Brain has it (accepted or uncertain), the question clears and, when the Work asked, its `user_input` wake is released. A reply on a Work that asks nothing is a message to Brain about it and leaves its wait as it is; the message says the wait still stands, and Brain decides whether it holds. A not-submitted reply records nothing. | `user.replied` (non-actionable; details carry the admission) |
| `close` (Accept) | `CloseWork` as done, actor `user` | `brain.work_closed` |
| `dismiss` (Not needed anymore) | `CloseWork` as cancelled, actor `user` | `brain.work_closed` |
| `stop` | `CloseWork` as cancelled, then the delegated Worker Session is torn down; never the Host | `brain.work_closed` |
| `snooze` | Records `snoozed_until`: `snooze_seconds` from now on the computer's clock (the app offers the lengths, e.g. an hour), or a `snooze_until` time the app chose (tomorrow morning where the phone is); exactly one, at most a year. No lifecycle change, nothing scheduled | `user.snoozed` |

**Who accepts Work.** Brain accepts Work after review, and the user can
close it directly; both closes are final. When Brain reads a result and
records nothing, the runtime settles the Work by default (see
[Settlement](#settlement)); that close is by actor `runtime` and Brain's next
action on the Work reopens it. The Work page's **Ask Brain** sends nothing by
itself: it attaches the Work to Brain's draft. The message then goes as
`send_input` with `work_id`: Brain receives it framed with the Work
(`WorkReplyBody`; a closed Work is reopened by the person's message first, whoever closed it, and Brain reads that it was reopened and continues in it; a retried request keeps the body it was admitted with), an open
Work records it as `user.replied`, and the admission keeps `work_id` and the
person's words so their bubble shows only those, under the Work's title.
`send_input` may also carry `reply_to` (`message_id`, `from` `brain` or `you`,
`words`: the first words of the piece the person held and answers, `text`: the
whole piece). Brain reads the piece (a long one by its start and its end) on a line
of its own under the `Re:` line, or alone when it is about no Work, with the id of
each ask written in it and where that stands now (`brain/piece_asks.go`). The
admission and its row keep `reply_to` without `text`; a retried request reads as it
first did. An app from before leaves the field out. A daemon from before ignores
it, so an app that sees no `takes_emoji` puts the quoted words in the message. A close that races an in-flight Host delivery fails with
`brain_work_close_conflict`, and the app says to retry.

**Emoji.** `brain_react` (`reply_to`, `work_id`, `text` the whole piece, `emoji`,
empty to take it back) puts the person's emoji on a piece; the row carries them as
`reactions`, and `takes_emoji` on the Brain snapshot says this computer keeps
them. Each says when its piece was last changed (`at`), one taken back too (an empty
`emoji`), and `brain_react` answers with the same `at`: an app shows its own pick
until the thread has a word at least that new, which may be another device's. They are in `state/reactions.json` (`brain/reactions.go`), the newest 500
pieces; a file that cannot be read is set aside as `.broken`. On a piece that asks
the person something (an open ask or its Work's `question` written in it, or a
question in its other words) Brain gets it after 2 s as the person's message, framed
like a reply; its row is marked `aside`, so Chat shows only the badge. Brain is told
the piece, its asks and whether each is still open, and its Work; what the emoji
means is Brain's to judge. An ask settled before that wakes nobody. It closes no ask and no `question`, and reopens no Work: Brain
does. On any other piece it costs no turn: the note beside Brain's next message or
event names it once (again if that turn failed, or if the note came too late to be
read), and says so when the words ask something. Taken back before Brain read it,
Brain hears of neither; after, it is told so the same way.

**Questions.** Brain sets `question` and up to four `choices` with
`mewla brain work update -id <work> -status waiting -question "<q>" -choice
"<a>" -choice "<b>"`. They persist on the Work row (no schema change: the
fields are optional) and project on `current_work`. An empty `-question`
clears both.

**Nothing stays stuck.** `current_work` lists, past the four-item review
window, any open Work with a question, a review whose handling ended without
a disposition, or a reply still awaiting Brain. It adds `attention_since` (the
open review's birth, the wait's start, or the question's time, which does
not move while the Work waits; `updated_at` moves whenever the Work's
projected state changes, and a daemon start that projects the same row leaves
it alone)
and `attention_reason`. The app derives the rest; elapsed time never writes
daemon state. These are backstops for what the daemon cannot decide: a review
no Host has received, a user reply Brain has not answered, or a judge that is
unavailable.

## Worker Upgrade

The Worker release changes CLI/control and mobile wire names together. Use
`mewla worker`; `mewla agent` and the old control aliases are not supported. Native
provider Agent names and Codex subagents are separate concepts and are not
renamed. Mobile and daemon versions must be upgraded together.

Lifecycle and Calendar use schema 2. Work Markdown uses `worker_session` instead
of `agent_session`. Old records are rejected rather than silently losing their
Session links. This development release does not provide old-format migration.
Use fresh state for the new release; do not point it at an active old deployment.
Existing data can be archived separately without importing it into the new state.

Live process environments, Session ownership labels, process ownership leases, provider
transcripts and active Brain instruction overlays are not upgraded by source edits.
Plan an authorized maintenance handoff: finish and review active Work normally,
preserve native resume identities/transcripts and configuration, then stop the
old daemon/hot watcher and retire old managed Sessions through their existing
owner. Do not cancel or mark unfinished Work complete merely to permit an
upgrade. Deploy the new daemon/mobile pair and create or resume Sessions through
the new owner. Keep archived data until the new state and native resume paths are
verified. Do not integrate source into a running `mewla-dev` tree as a shortcut.

Both completion policies leave acceptance to Brain. Neither queues a
continuation, selects an executor or manufactures a prompt. Worker/provider
success is not proof that the user's larger objective was accepted.

## Event

An actionable Event has one stable `event_id`. That ID is its scheduler,
review, claim, notification, delivery, card, and resolution identity. Claimant
session/turn and expiry are lease metadata on the Event, not another action
identity.

The Host claims incoming messages, due calendar events and failures before
routine results and `retry_due`, oldest first within each group. While the
agent is running, only an incoming message can join it. A pending chat send
from the person still goes first. Calendar's passive phone alerts keep their
own schedule. Each Work has one open Review and each delivery has its own
receipt. Two Codex messages can share a turn, so their admissions use the
turn and item IDs together. An agent that queues input without naming its
turn retains the existing queue boundary.

An open Review is the durable delivery obligation. A handler atomically claims
it by `Review.EventID`. If it disappears before confirmed delivery,
`claim_expires_at` releases the claim only if no live admission owns its exact
capability. Prepared, ambiguous and accepted admissions retain their handler
until authoritative evidence resolves delivery; elapsed time cannot erase that
recovery authority. An unsent expired claim makes the same Review claimable.
Confirmed delivery is consumed even if the handling fails to resolve. Ending
that handling does not release it for automatic redelivery. The unresolved
Review remains visible and does not hold the Host lane; the existing explicit
actor lease-recovery command can authorize replay. Its ended state is canonical
and survives restart. An ended or superseded capability cannot disposition a
new decision. Repeated ending, claim attempts, and resolution are idempotent.

Definitely unsent review input records `review.delivery_failed` atomically with
release of the exact claim. The original Event stays open. Retry delays are 5
seconds, 30 seconds, 2 minutes and 10 minutes; the fifth failure stops automatic
delivery for that Event. Every attempt stores its cause. Backoff and exhausted
reviews are skipped when choosing the next eligible review, so they cannot
starve later Work. This state survives restart and does not depend on watcher
poll frequency. Successful delivery clears the failure; a new review starts with
its own retry budget. No automatic resolution, cancellation or discard occurs.

The shared Android/iOS Work slip displays the delivery failure and retry/stop
message while retaining the Worker result. `mewla brain context --json` exposes
`current_work[].review_delivery` with `attempts`, `error`, `retry_at` and
`exhausted`, including failures beyond the usual four-item attention window.
An exhausted review remains open for diagnosis and an explicit owner decision;
it must never be cleared by editing state or resolving Work just to empty a queue.
Ambiguous or accepted provider mutations keep their existing non-replay fence.

Claude Code may record a large terminal paste inside a `pasted_content` envelope.
Mewla preserves the native raw SHA-256 and derives an alternative inner SHA-256
only for the exact whole-message envelope (fixed separators, matching four-digit
hex IDs, no nested wrappers). It never trims or normalizes the inner bytes.
Initial confirmation and pending reconciliation require one of those complete
exact digests plus the existing native identity and admission-time fences. Raw
literal wrapper input remains matchable. Malformed wrappers and a different
inner payload stay ambiguous; they are not automatically replayed. A previously
expired or superseded handler is not recreated by digest matching, and evidence
from a different or older native activity cannot be attributed to today's turn.

Claude Code takes a message while it compacts but writes it down only when the
compaction ends, together with everything else sent meanwhile and dated when it
was sent. That can be minutes, longer than Mewla waits for the first proof, so
the event's lease is held as ambiguous until a Host lane pass finds the message
in the Host's transcript. It may be any message since the submission, not only
the newest, and is looked for by its digest even when Brain has changed the Work
since or Chat no longer shows it. It belongs to the native activity that took it;
two events taken into one activity both stay with Brain until that ends. While a
lease is held, a Trigger's next firings wait behind it: their outputs gather and
go out as one firing once the held one is delivered and handled.

Claude process observation retains explicit `--resume`, `-r` and `--session-id`
identities as a minimal command. Admission probes can therefore read a resumed
transcript older than the Host process, using the same provider-native session
identity as the visible conversation. Unavailable activity still blocks mutation,
and diagnostics distinguish `unlocatable` from `unreadable` probe state.

Unknown submission outcomes remain durable evidence across model-directed
retries and restart. Only one prepared transport transaction may exist per
Work; older ambiguous outcomes do not prevent reopening the store.

`prepared` is an active fence, including the interval after a delegated paste
and before its exact admission signal. The transport records
`admission.transport_started` before writing to the Session; this is not
provider acceptance. A historical preparation without that marker cannot by
itself prove non-delivery. When an authoritative inventory of the session
host proves the exact Session gone, an ordinary delegated preparation can
transition to `retired`. Retirement preserves outcome uncertainty, releases the
preparation fence, and permanently rejects late provider/control admission.
It checks the exact receipt, digest, process, pane generation, and preparation
sequence atomically. Concurrent acceptance wins over retirement. No clock,
missing discovery projection, or unreachable server authorizes this release.
The next explicit spawn against the same Work, the regular inventory pass, and
successful explicit close perform this repair. Host/review transactions and
accepted/ambiguous admissions are excluded.

Exact terminal evidence supersedes a producer's earlier decision, including an
input request or provisional lost outcome. It gets a new decision identity and
invalidates the earlier handling; the prior card becomes history, never another
active obligation. A delivered or ended provisional decision cannot swallow a
required result notification. Exact delegated terminal signals use the same
canonical result path as provider evidence, including after lease expiry.
There is no separate audit-only completion path selected by lease attention.

Provider failures, including rate limits and unavailable evidence, are factual
results, never success. Bound provider terminal results are delivered even when
the Worker could not emit its own completion command. Unknown input stays on
its receipt; it does not invent a Session, retry or fallback. Brain can request
redelivery explicitly or proceed with ordinary Work/send commands.

The daemon calculates the earliest due Wake, claim expiry, or Attempt
liveness deadline and waits on one timer plus lifecycle commit wakeups. On
restart it reconstructs the next timer from durable rows. Brain never sleeps,
polls Sessions, or holds an LLM turn open while waiting.

A Work waits on the person only when Brain asks them something (a question).
`work update -status waiting` with a question, this update's or the one
standing, sets a `user_input` wake (on Brain's thread during a review). Without
one it sets a `named` wake: the condition `-wait-for` names (tomorrow's run, a
release, another Worker's push), or `operator:<work>` when nothing is named.
A `named` wake has an end, `-until` (a duration such as `36h` or `3d`, or a
local time: `15:04`, `2006-01-02`, `2006-01-02 15:04`, RFC3339) or 24 hours;
`-until` alone moves the end of the standing named wait and keeps its start.
Past its end the Work goes once on Brain's list of Works with no owner
([Settlement](#settlement)). No producer ends a `named` wake. It ends when Brain sets a new status or wait
or an empty `-wait-for`, when a follow-up Turn starts on the Work, or when an
event opens a review for Brain (a Trigger firing on its Work, a result). Input on
Brain's thread and a reply on a Work's card end a `user_input` wait only on a
Work that asks, so the person writing on a parked Work never releases it and
never opens it to the closure judge.

`due_retry` is the generic durable wait for a discoverable external condition.
Its source reference and timestamp are exact: unrelated `user_input` is a no-op,
and repeated timer sweeps create one stable actionable Event.

## Invariants

- One lifecycle store and transaction boundary owns Work, Attempt, Wake,
  Review, Events, claims, and resolutions.
- At most one active Attempt exists per Work.
- Exact `session_id + turn_token + fence` gates all Attempt mutation.
- One `event_id` names an actionable fact from creation through resolution.
- Internal transitions and repeated resolution are idempotent.
- A definite no-submit can reuse its receipt; a new model decision can use a new receipt.
- Ambiguous or unknown admission is never replayed automatically.
- Heartbeats affect Attempt liveness only.
- Execution evidence cannot imply Work completion.
- Lifecycle timers never create Sessions or infer delegated prompts.
- Completion policies do not perform orchestration or accept results.
- Current rows are usable directly; no second event-log replay is required to
  repair a separate authority.

### Startup projection recovery and observation gaps

Startup recovers the canonical lifecycle image before serving control requests.
It repairs Work rows, accepted admission rows in acceptance-sequence order, and
then final Work presentation in one private image. The presentation is validated
and committed once; lineage cards are repaired in one subsequent atomic timeline
replacement. Unrelated conversation history remains intact. A failed presentation
commit does not publish cards; a failed card replacement is retryable on restart.
This work remains synchronous so clients never use partially repaired stores.

A watcher inventory is authoritative only when every required observation
succeeds on the daemon's session host socket. An unavailable host during the
inventory or an ownership probe is Unknown: retain remembered Sessions and their
resources, and do not publish removal or end-of-identity evidence. A later
successful inventory can confirm actual absence. A Session the session host runs
as Mewla's but the inventory has not listed yet (the first poll after a daemon
start) is undecided too, never lost.

Control ownership is decided only where input is typed (`worker send`, a
continuation, a computer reply). Checks that only ask whether a Worker may act,
such as its computer, phone and screen tools, are reads and never change it.
A Turn keeps control while its own process is the Session's. The same pane,
foreground and provider pids and start times count as the same process, even
when the launch recorded only the bare command because the kernel had not made
the command line readable yet. A command line that reads empty is undecided, not
an identity, so a launch waits until it is readable. Control is lost only on
proof of a different lifecycle: the terminal was replaced, another process now
holds the Session, or the session host no longer runs it. The loss, its Work
event and the Worker status say which, with the process now in the Session.
A Turn that lost control, and whose own process is later proven to still be the
Session's, gets control back on the next send. That send records an
`ownership_reproved` fact, and the Turn's outcome and Work stay as they were. A
Session that Mewla tore down after its Work was completed is reported that way
(`Mewla closed this Session after its Work was completed`), not as lost
ownership. Reopening that Work does not bring the Session back.

Native activity and canonical Attempt ownership can diverge after loss or release.
Historical Turn rows remain evidence and are available by exact identity. They
must not advertise a released Attempt as a currently steerable owner. For an
explicit follow-up to a signal-protocol Session, the normal `worker send -id ...
-work-id ... --stdin` path may prepare a fresh admission when the Work has no
active Attempt. That holds also when the lost Turn's own row last said blocked
(it asked and was then lost) and the provider's settled Activity binds it: only
a Turn the ledger reads as live is steered. It still validates the exact owned process and provider generation,
and only the new prompt-carried identity can admit the new Attempt. A conflicting
current owner is rejected by the existing fence. Work updates cannot manually
assign an Attempt Session; restarting a provider or editing durable state is not
a recovery operation.

The daemon starts lifecycle scheduling only after the watcher's first complete
inventory and provider projection. Listener acquisition is not that barrier.
Restored overdue leases therefore cannot be swept against an unstarted watcher.
The wait is cancelled during shutdown, and unavailable discovery leaves the
listener and read controls usable without running a startup expiry sweep. Both
lifecycle scheduling and transcript capture are joined runtime owners, started
after shared initialization and cancelled on any runtime owner's failure.

Accepted recovery input can itself resolve a prior review. Work projection repairs
those exact canonical `review.resolved` facts (event identity, disposition and time)
just as it repairs explicit operator resolutions. A superseded loss review therefore
continues to prove relinquishment after the recovery Session closes and a later
typed wait is released. Historical provider Turn rows remain unchanged; active
Attempt validation still rejects unrelated Sessions and sibling Turn evidence.

If canonical preparation succeeds but presentation persistence fails before
transport begins, the exact new preparation is aborted durably. For older failed
preparations, a subsequent explicit normal send can retire an unmarked preparation
only under the Session input lock, with the same proven process/pane generation,
matching Work/receipt/digest, and a non-full transport receipt history. The engine
atomically requires Prepared state. A transport marker, ambiguous/accepted state,
a changed generation, or possible receipt eviction cannot be treated as proof of
non-submission. Recovery never replays the old payload; the new explicit input
must acquire its own prompt-carried identity and canonical fence.
