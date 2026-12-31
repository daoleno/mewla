# Mewla's implicit invariants

What Mewla's core relies on without always saying so, stated precisely, each
with how it is known to hold. Started 2026-12-03 (radical experiment, track D)
at main b2a0e067e.

**Status words.**

- **checked N**: a machine check covers every reachable state up to a bound,
  either TLC (exhaustive, bound in the config) or a rapid state machine on the
  real code (random sequences; the default `go test` run is small, and the
  number given is the deep run recorded here).
- **counterexample → fixed**: a check found a trace and a Go test reproduced it
  on the real code. The fix landed with that test, which fails before the
  fix and passes after it. A TLA+ spec also keeps a pre-fix switch that must
  still find the trace; a rapid model has no switch and simply checks the
  fixed rule.
- **by construction**: the code makes the violation impossible in one place
  that a reader can verify.
- **example-tested**: only hand-written cases cover it.
- **open**: nothing checks it yet.

**Running the checks.**

- `cd daemon && go test ./lifecycle ./calendar ./brain ./auth ./trigger ./gc`
  runs the rapid state machines at their default size (the Brain one is
  `-run TestSessionOwnershipAndProgressInvariants`). Each test's doc comment
  gives its deep-run flags.
- For a deep run: `go test ./lifecycle -run TestLifecycleInvariants
  -rapid.checks=3000 -rapid.steps=100`, and the same flags with
  `./calendar -run 'TestScheduledActionInvariants|TestNextOccurrence'`.
- `spec/check.sh` runs every TLA+ config. It uses the pinned TLC 1.7.4
  (sha256-checked) with 2 workers, and takes about 2 minutes.

**Model drift.** The specs model code at the commits named in their
headers. A change to `daemon/lifecycle`, `daemon/watcher/turn_recovery.go`,
`daemon/brain/settle.go` or `daemon/calendar/{scheduler,store}.go` should
re-check the matching spec. The Go state machines run on the real code and
cannot drift.

## Work lifecycle (daemon/lifecycle)

The checks are `daemon/lifecycle/lifecycle_model_test.go` (rapid, real Engine
on real SQLite) and `spec/tla/WorkAdmission.tla`.

### Persistence and the event log

| ID | Invariant | Source | Status |
|---|---|---|---|
| LC-LOAD | Every reachable durable image loads and passes `validateWorks`, so it cannot stop the daemon from starting. The loaded image equals memory, including `SeenSources` (an ended Work's is read when a command comes) and `next_seq`. | store.go `loadWorks`/`validateWorks`; docs/work-lifecycle.md (one authority, startup reads rows) | checked 3000×100 |
| LC-ATOMIC | A command that returns an error, including a commit that fails inside the transaction (injected with a SQLite trigger), leaves memory and disk unchanged. | engine.go `dispatch` | checked 3000×100 |
| LC-LOG-APPEND | `lc_event` only grows. Earlier rows are byte-identical. | store.go header comment | checked 3000×100 |
| LC-LOG-DENSE | Event seqs are 1..n with no gaps, and `next_seq = n+1`. | store.go `commit` | checked 3000×100 |
| LC-REV | A Work's Revision equals its number of events, whether applied or audit-only no-ops. Revision never decreases. | reduce.go `Reduce` doc | checked 3000×100 |
| LC-SOURCE-ONCE | A Work's `SeenSources` is exactly the set of its events' source IDs, and no source is appended twice (I4). | reduce.go:27, store.go unique index | checked 3000×100 |

### Attempt, fence and status

| ID | Invariant | Source | Status |
|---|---|---|---|
| LC-ONE-ATTEMPT | At most one active Attempt (I2). | reduce.go:209; WorkAdmission `SingleAttempt` | checked 3000×100; TLC MaxT=8 |
| LC-FENCE | An active Attempt's Generation equals the Work's Fence. | reduce.go `KTurnAdmitted`/`releaseAttempt` | checked 3000×100 |
| LC-FENCE-MONO / LC-FENCE-STRICT | The Fence never decreases, and any change of execution authority moves it (I3). | reduce.go:480 | checked 3000×100 |
| LC-ADMITTED-IDENTITY | The newest `turn.admitted` event of the active turn names exactly the active Attempt (session, token, fence). Late results and revival read their authority from it. | engine.go `admittedAttemptLocked` | checked 3000×100 |
| LC-RUNNING | Status is `running` exactly when an Attempt is active. | reduce.go | checked 3000×100 |
| LC-WAKE | A Wake exists only on a `waiting` Work with no Attempt. | reduce.go `KWakeSet`, docs "Without an Attempt, wait retains its usual typed external Wake" | checked 3000×100 |
| LC-ONE-PREPARED | At most one admission is `prepared`. | store.go `validateWorks` | checked 3000×100 (via LC-LOAD) |

### Closing a Work

| ID | Invariant | Source | Status |
|---|---|---|---|
| LC-TERMINAL-ENTRY | A Work becomes done or cancelled only by an explicit close: Cancel, Complete, a terminal Amend, or a complete/cancel review resolution. Silence, loss, a lease, a sweep and turn results never close it. | docs/work-lifecycle.md "Work" | checked 3000×100 |
| LC-TERMINAL-EXIT | Only Reopen leaves a terminal state, and only after a runtime close. | reduce.go `KWorkReopened` | checked 3000×100 |
| LC-TERMINAL-CLEAN | A closed Work holds no Attempt, Wake or Review, and has a TerminalAt. | store.go `validateWorks` (wake part) | checked 3000×100 |

### The deadline timer

| ID | Invariant | Source | Status |
|---|---|---|---|
| LC-WAKE-TIMER | When a sweep acts, NextWakeAt had already come. The daemon sleeps on that one timer (brain/service.go `runWakeLoop`). | engine.go `NextWakeAt` | checked 3000×100 |
| LC-WAKE-SETTLES | After a sweep, NextWakeAt is in the future. The one designed exception is an expired review claim whose handler token a live admission still owns; Sweep holds it, and runWakeLoop backs off on it (1 s→30 s). | engine.go `Sweep` | checked 3000×100 with that exception. The exception was found as a trace; it is by design while the admission is live. Its permanent form (an accepted Host admission never marked delivered) was LC-HOST-ACCEPTED-CLAIM, fixed. |

### Admission

| ID | Invariant | Source | Status |
|---|---|---|---|
| LC-FOLLOWUP-LANDS | A review follow-up delivered to the Worker always has its own signal accepted, including after Brain resolved the review while the old Attempt was still active. | WorkAdmission `SignalNeverRejected` | counterexample (11-04 pilot, Work 616e1401) → fixed de9f6ce57. TLC MaxT=8 holds on main; the `PreFixHandover` switch still finds the 11-step trace. |
| LC-STALE-FENCE | A prepared prompt proven stale (the provider settled after it and stayed idle for 45 s or more, and the Session is alive) is released on that watcher pass. | WorkAdmission `NoStaleFence`; watcher/turn_recovery.go | checked TLC MaxT=8 (model re-synced 2026-12-03 to the current watcher/settle/engine code: loss by stall and other evidence, revival, renewal without a busy provider, abort of an unsent follow-up, r-before-w ordering; `PreFixPurpose`/`PreFixStall`/`PreFixHandover` each still find their trace). Not modeled: the 10-min stale-release hold after an agent relaunch, steer with a third prompt. |
| LC-HOST-ACCEPTED-CLAIM | A Host delivery whose admission was accepted but whose `MarkReviewDelivered` never ran, for example because of a restart between the two, does not hold its review forever. | brain/service.go `reconcileReviewLeasesLocked` | counterexample → fixed 2026-12-03. After a restart the lane released such a claim only from the Host's transport receipt; with the receipt evicted from the Session's 64-entry ledger or unreadable, nothing ever ended it (review claimed, undelivered, wake loop backing off forever). The canonical accepted admission now marks it delivered before the receipt is read. `TestAcceptedHostReviewClaimSurvivesACrashBeforeDelivery` (fails before the fix). With the Host gone, the claim is released and replayed to the new Host by design (I8). |
| LC-HOST-LATE-RECORD | A Host delivery the provider recorded after Mewla stopped waiting is marked delivered by the first lane pass that can read the record, whatever was sent after it. | brain/service.go `recoverPendingFromBoundHostConversation` | counterexample → fixed 2026-12-30. Two events sent during a Claude compaction were recorded when it ended, each before a message of the person's; the pass compared only the newest message, so both leases stayed held and their Triggers' next firings waited. `TestEventsClaudeTookDuringACompactionAreDelivered` and the two after it (fail before the fix). |
| LC-REVIVE-AFTER-DONE | A lost turn that then reported done is not resumed by a later running report. | engine.go `ReviveLostAttempt` | counterexample → fixed 2026-12-03, found reading the code during the TLA+ re-sync: the revived turn's next done was deduped away (`done:` source already seen) and the Work read running until the lease lost it again. `TestALostTurnThatReportedDoneIsNotRevived`. |

## Calendar scheduled actions (daemon/calendar)

The checks are `daemon/calendar/calendar_model_test.go` (rapid, real Store and
Scheduler with a fake agent runner), `spec/tla/CalendarOccurrence.tla` and
`daemon/calendar/spent_occurrence_test.go`. The documented contract
(docs/calendar.md) is **at most once**, not exactly once. If a crash comes
after Claim and before the launch is recorded, that occurrence fails and is
not started again. A skipped occurrence is by design.

### Runs and occurrences

| ID | Invariant | Source | Status |
|---|---|---|---|
| CAL-AT-MOST-ONCE | No scheduled occurrence starts two agents, across crashes and restarts. | docs/calendar.md "Each occurrence runs at most once" | checked TLC (MaxT=4, 3 runs, crashes anywhere) |
| CAL-OCCURRENCE-ONCE | Scheduled runs have distinct occurrences. | store.go `Claim` | checked TLC; checked rapid 4000 |
| CAL-RUNNING-IFF / CAL-ONE-RUNNING | An item is `running` exactly when one of its runs is running, and at most one is. | scheduler.go `reconcile` | checked TLC; checked rapid 4000 |
| CAL-RUNS-APPEND | Runs are only added, and a finished run never changes, but for `results`: the Feed gives a result it can make nothing of to the chat, once. | store.go `FinishRunWithOutcome`, `ResultToChat` | checked rapid 4000 |
| CAL-LOAD | A restart reloads exactly the calendar that was in memory. | store.go/db.go | checked rapid 4000 |
| CAL-RUN-ENDS | A running scheduled action ends: its Session lost, its agent at rest without a result, its Work closed by Brain, or past `heldDeadline` each fail the run with the cause, and Cancel ends a stuck one. | scheduler.go `reconcile`/`endOverdueRun`/`Cancel`, work_runner.go | counterexample → fixed 2026-12-14: two daily items stayed `running` for days (agent stopped at an API error, Session alive at its prompt). Go tests only (`stuck_run_test.go`); not TLC-modelled. |

### Scheduling and edits

| ID | Invariant | Source | Status |
|---|---|---|---|
| CAL-SPENT | A `scheduled` item never sits on an occurrence a run already took. Claim refuses such an occurrence forever. | store.go `Update` → `settleSpentOccurrence` | counterexample → fixed 2026-12-03. Editing an action without moving its time, for example to fix the instructions of a failed one-off, left it "scheduled" in the past forever: it never ran, never failed and never moved on. Go test plus TLC `PreFixSpent`. |
| CAL-NO-EARLY-RUN | A scheduled run never starts before its occurrence. | store.go `Claim` | counterexample → fixed 2026-12-03, found by TLC: Edit, TickLaunch, Edit, Claim. An edit between the tick that saw the item due and its goroutine's Claim moved the item to a later time, and Claim took that later occurrence now. Go test plus TLC `PreFixEarly`. |
| CAL-DUE-SETTLES | While the daemon runs, a due scheduled item leaves that state: it runs, fails as missed, or moves on. | scheduler.go `tick` | checked TLC liveness (MaxT=3, weak fairness on the scheduler); rapid 4000 after each tick. Both fail before the CAL-SPENT fix. |
| CAL-CANCELLED-FINAL | Nothing but an edit takes an item out of `cancelled`. | store.go | checked rapid 4000 |

### Recurrence

| ID | Invariant | Source | Status |
|---|---|---|---|
| CAL-NEXT-FORWARD | The next occurrence is strictly later. The catch-up loops and once-per-occurrence rely on it. | recurrence.go `NextOccurrence` | checked rapid 4000 over 12 hostile zones, 2009–2031 |
| CAL-NEXT-WALL / CAL-NEXT-WEEKDAY / CAL-NEXT-NOSKIP / CAL-NEXT-OFFSET | Repeats keep the local wall clock and the weekday (weekly) or a weekday (weekdays). They skip only days on which the wall time does not exist, and keep the previous UTC offset when the wall time occurs twice. | recurrence.go doc; docs/calendar.md | checked rapid 4000 |

## Sessions and Worker progress (daemon/brain)

The check is `daemon/brain/session_owner_model_test.go` (rapid, the real
Brain Store: `worker send`, `worker progress` of every kind with stale and
current turn IDs, stall escalation, `SweepLifecycle`, close and restart, two
Works over two Sessions).

| ID | Invariant | Source | Status |
|---|---|---|---|
| SESS-OWNER | A Worker Session holds the active Attempt of at most one Work, and that Attempt is a prompt sent to it for that Work. The newest prompt Brain sent a Session owns it, whatever its Work: an older turn's report is refused and admits or revives nothing; the newest prompt's admission releases another Work's older Attempt still on the Session as lost, which tells Brain. | AGENTS.md; brain/work_workers.go "a reused Session that has since taken another Work's turn is finished for this one"; docs/work-lifecycle.md | counterexample → fixed 2026-12-03 (two shapes, both found by the model): a lost turn of Work A revived by its own late report after Brain sent the Session a prompt for Work B; and Work B's first report admitting B while A's unreported turn still held the Session, then refused as superseded by A's turn, sending the Worker to report B's work on A. Both left two Works' Attempts on one Session. `brain/turn_ledger.go` `claimSessionForTurnLocked`/`takeSessionLocked`; `TestALostTurnIsNotRevivedOnASessionNowRunningAnotherWork`, `TestANewerPromptForAnotherWorkTakesTheSession`. Model checked 2000×60 after the fix. |
| PROG-REFUSED-LOUD | A report on a Session that runs delegated prompts is applied or refused with a reason, never dropped; a refusal names the turn to use when there is one. | docs/work-lifecycle.md "Refused progress reports" | checked 2000×60 |
| PROG-REFUSED-INERT | A refused report changes no Work's Attempt or status. | turn_ledger.go | checked 2000×60 (the SESS-OWNER traces first showed here) |
| PROG-SUPERSEDED | A heartbeat or terminal report from a turn older than the Session's newest prompt never ends or replaces the newer turn's Attempt. | turn_ledger.go | checked 2000×60 |
| PROG-LOST-ONCE | An Attempt (turn, generation) is lost at most once, whoever reports it (stall supervisor, lease sweep). | engine.go `lostSourceID` | checked 2000×60 |

## Auth and pairing (daemon/auth)

The check is `daemon/auth/pairing_model_test.go` (rapid, the real Manager on
a real storage directory: token issues, enrollments with right and wrong
daemon, fresh, retried and foreign keys, live and expired tokens, revocations,
fresh and replayed signed requests, restarts).

| ID | Invariant | Source | Status |
|---|---|---|---|
| AUTH-PAIR-ONCE / AUTH-PAIR-EXPIRY / AUTH-PAIR-DAEMON / AUTH-PAIR-KEY | A pairing token pairs exactly one device key, only before it expires, only for this daemon, and never takes a paired phone's id for another key. | auth.go `enroll` | checked 3000×80 |
| AUTH-PAIR-RETRY | The device key that consumed a token gets the same answer when it retries (its response was lost), until the token would have expired, restarts included. | auth.go `repeatedEnrollmentLocked` | counterexample → fixed 2026-12-03: the spent record was memory-only, so a restart turned the retry into "invalid pairing token" for a phone that was in fact paired. Now kept in pairing-tokens.json. |
| AUTH-TRUST / AUTH-PERSIST | A request is accepted exactly when it is signed by the key its device is currently paired with; the trusted set across restarts is exactly what pairing granted and revocation did not take back. A revoked device is refused at once. | auth.go `VerifyAuthorization`, `RevokeDevice` | checked 3000×80 |
| AUTH-REPLAY | A signed device request is accepted at most once, restarts included. | auth.go `VerifyAuthorization` | counterexample → fixed 2026-12-03 (Brain's decision: durable nonces): the used-nonce set was memory-only, so a captured header was accepted again after a restart within its 5-minute window. Nonces now ride the atomic trusted-devices write that already records LastSeenAt (no extra sync), with expiry = header timestamp + maxAge, merged on load and save. `TestASignedRequestIsNotAcceptedAgainAfterARestart`; isolated-daemon proof: replay after a real restart accepted before, refused after; a fresh request after restart accepted. |
| SERVER-ONE | Exactly one server is current. On a switch the client rebinds or clears the old server's state: a request goes only to its own computer, a closed store stays silent, the current stores show only what the current computer sent, the phone's armed alerts are the current computer's, and a Done or Snooze taken on a notification reaches its own computer (a switch, drop or timeout never loses it). | client/ui/session.ts `switchTo`; client/core stores | checked 200 runs × 40 steps per `bun test` (`client/core/serverOne.prop.test.ts`: the real CalendarModel with the phone's alert host, TriggersModel and WorkItems through switches, connects, drops, frames, late frames, replies, errors and notification answers). Two counterexamples → fixed (D3). (1) A switch away while a notification's Done was being replayed lost it: the replay took the Done off the waiting list, and the failed request read as "gone". It now waits for its computer again unless the computer answered. (2) The old computer's alerts stayed armed until the new computer's list arrived, which never happens while that computer is offline. A Calendar for another computer now clears them at once; an app start on the same computer keeps them. Regression tests are in the same file. Through the app's own switch (D3 follow-up): `client/ui/serverOne.prop.test.ts` (nsh test, 40 runs × ≤24 steps) drives `ui/session.ts` `switchTo` with the real Transport and the features bound through `onTransport` (Sessions, Calendar, Triggers, Work files, Brain's snapshot) against two scripted computers on their own addresses, with late frames, drops and switches to the same computer or none. It found no counterexample. Mutation check: dropping a feature's clear on switch is caught; the Brain snapshot's owner guard is not reachable, because the Transport already drops a closed socket's frames. Not modelled: Brain's chat and outbox through a switch, and the More pages bound with `bindDaemon`. |
| TERM-RESUME | Restated to the protocol (there are no byte offsets): every attachment (the first one, and again after a drop, a move onto another socket, a lost attachment, a retry, or on the daemon side a view that fell behind or was resized) starts with a reset and a replay of the screen, then the program's output. After its latest reset a view shows the output of one attachment, and that attachment is of its own Session. Daemon side, the pump forwards a new attachment only after the old one's output has ended, with a full reset ahead of its replay. | client/core/terminal/session.ts; daemon/terminal/host.go `pump`, manager.go | checked 3000 histories × ≤40 steps per `bun test` (`client/core/terminal/resume.prop.test.ts`: two real TerminalSessions, of one Session or two, on one connection against a fake computer that answers opens in order, with timeouts, drops, moves, retries, lost attachments and closes). Two counterexamples → fixed (D3); in both a view showed another view's Session. (1) On a move, a view whose open still waited behind another view's open asked again early, and once more in its turn; the answer left over went to the next open on the connection. A move now asks again only an open already sent. (2) Opens are answered in order and `terminal_opened` named no Session, so the late answer to an open given up on (15 s) went to the next view's open. The daemon now names `target_id` in `terminal_opened` and in an open's error, and a view takes only its own. An older daemon names none, and (2) stays possible with it. An attachment no view took (a late answer, or an open whose view closed) is closed by the client at once: each connection watches `terminal_opened` and gives back what no terminal holds (D3 follow-up), checked by the same model (no live attachment is left that no open view shows). Regression tests are in the same file. The host's replay and subscription (ATTACH-ATOMIC, D3 follow-up) are checked by `daemon/sessionhost/attach_model_test.go`, rapid on the real `session` with the fake screen, whose replay is all output so far. A replay plus its tap is always a prefix of the output, and all of it for a viewer still attached. OutputSeq equals the replay's length. A viewer never attaches inside a sequence. A viewer that fell behind or was resized ends with that reason. A viewer attaching after the program ended gets everything as its replay. A concurrent property (a writer racing 1–6 attachers, also under `-race`) holds; taking the replay and the tap in two lock holds fails it at once (mutation check). 2000 checks. |

## Triggers (daemon/trigger)

The check is `daemon/trigger/trigger_model_test.go` (rapid, the real Engine
and store with a fake runner and Work sink; restarts, crashes before a check's
commit and between a wake and its record, failing checks, Brain handling
reviews). `wake_budget_prop_test.go` covers the plain
budget.

| ID | Invariant | Source | Status |
|---|---|---|---|
| TRIG-EDGE | A committed check leaves one block, in a payload, pending or kept as a repeat, exactly when its output is non-empty and differs from the last committed success; a failing check does not move the edge. | engine.go `apply` | checked 2000×100 |
| TRIG-REPEAT | An output sent on within 30 min wakes Brain only with something that goes anyway, or once the window is over. New output is never held for a count or a gap. Brain hears at most once that a check is badly written. | engine.go; docs/calendar.md | `TestARepeatedOutputDoesNotWakeBrainAgain`, `TestARepeatGoesWithWhatGoesAnyway`, `TestASecondAlertThatClearsIsStillTold`; `TestPropTriggerSendsNewOutputAtItsCheck` |
| TRIG-FAIL | After 3 failures in a row spanning 30 min the Trigger is Failing and raises one actionable notice, repeated every 24 h while failing; a success resets it. It never pauses itself. A notice reaches Brain at most once, and never from the check that shows the Trigger recovered or after it; a Trigger still failing gets its latest notice to Brain. | engine.go | checked 2000×100. Counterexample → fixed (D3): a failing notice held behind an open firing woke Brain after recovery. Not by design: docs/calendar.md says the notice is there so watching never stops silently, and once checks succeed nothing is left to fix (the `trigger.recovered` record says what happened). A success now drops a held failing notice. `TestTriggerFailingNoticeDoesNotWakeBrainAfterRecovery`. |
| TRIG-NO-LOSS | Every committed change eventually wakes Brain, repeats too. | engine.go `checkOnceResult` | checked 2000×100. Counterexample → fixed (D3): `apply` appended the wake to the sink and the payload file before `store.Update` committed. When the commit failed (full disk, busy database), the next output reused the firing number and was deduped as already handled, so that change never woke Brain. Now commit-then-wake: the check is committed as state first (a new firing's number and outputs included), and its event is raised after. A try with no answer reuses its key, so a wake whose record failed resolves to the same event. `TestTriggerChangeSurvivesAFailedCommit`. |
| TRIG-ONCE | One stretch of the same output never wakes Brain twice, and a payload never changes after its wake. | engine.go | checked 2000×100. Counterexample → fixed (D3), same window: an uncommitted output stayed in the held payload, so it was delivered once with the held firing and again as a change. Now a held firing's outputs live in the committed row (`held`), and its file is written whole from them before each try. A change joins it only after the Work has just refused it. `TestTriggerCrashedCheckOutputWakesBrainOnce`. |
| ALERT-ONCE | An item's alert fires once per alert instant. A stale pass never marks a later alert as sent. | calendar/store.go `MarkAlerted` | example-tested |

## State, files and garbage collection

| ID | Invariant | Source | Status |
|---|---|---|---|
| FILE-ATOMIC | A failed write leaves the old or the new content, never a torn file. A failure before the rename keeps the old content; one after it is `ErrDirSync`. | atomicfile/atomicfile.go | checked exhaustively over all 8 fault phases (existing atomicfile_test.go). This covers error returns, not a process kill, which can leave a `.tmp-*` file behind. |
| GC-KEEP | A kept path outlives its Session until its date, then goes to the trash; a released keep goes to the trash; a Session end interrupted after the record write or the moves finishes next time. Keeps do not nest. | gc/keep.go | checked 2000×100 (`daemon/gc/gc_model_test.go`; the model tries nested keeps and expects the refusal). Counterexample → fixed (D3): nested keeps (`d` for 1 day, `d/h` for 12) were both accepted. The outer keep moved `d`, the inner was dropped as gone, and `h` was trashed 11 days early. `AddKeep` now refuses a path inside or around another unmoved keep (`ErrNestedKeep`, in `mewla gc` help). Rejecting is simpler than merging: one keep per tree, and the outer one can be kept until the later date. `TestNestedKeepIsRefused`. |
| GC-NEVER-LIVE | The collector never trashes a live or ending Session's scratch, a kept path, a path in use or a pre-rule item. | gc/ | checked 2000×100 |
| GC-SWEEP / GC-TRASH | The sweep trashes exactly the new, unmarked, unkept, unused items untouched for 48 h; trash content is unchanged until 72 h, then deleted; a restore puts the same content back and refuses an occupied path. | gc/trash.go, review.go | checked 2000×100 |
