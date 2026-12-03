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
  on the real code. The fix landed with that test, and the spec keeps a
  pre-fix switch that must still find the trace.
- **by construction**: the code makes the violation impossible in one place
  that a reader can verify.
- **example-tested**: only hand-written cases cover it.
- **open**: nothing checks it yet.

**Running the checks.**

- `cd daemon && go test ./lifecycle ./calendar` runs the rapid state machines
  at their default size.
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
| LC-LOAD | Every reachable durable image loads and passes `validateWorks`, so it cannot stop the daemon from starting. The loaded image equals memory, including `SeenSources` and `next_seq`. | store.go `loadWorks`/`validateWorks`; docs/work-lifecycle.md (one authority, startup reads rows) | checked 3000×100 |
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
| LC-WAKE-SETTLES | After a sweep, NextWakeAt is in the future. The one designed exception is an expired review claim whose handler token a live admission still owns; Sweep holds it, and runWakeLoop backs off on it (1 s→30 s). | engine.go `Sweep` | checked 3000×100 with that exception. The exception was found as a trace; it is by design. |

### Admission

| ID | Invariant | Source | Status |
|---|---|---|---|
| LC-FOLLOWUP-LANDS | A review follow-up delivered to the Worker always has its own signal accepted, including after Brain resolved the review while the old Attempt was still active. | WorkAdmission `SignalNeverRejected` | counterexample (11-04 pilot, Work 616e1401) → fixed de9f6ce57. TLC MaxT=8 holds on main; the `PreFixHandover` switch still finds the 11-step trace. |
| LC-STALE-FENCE | A prepared prompt proven stale (the provider settled after it and stayed idle for 45 s or more, and the Session is alive) is released on that watcher pass. | WorkAdmission `NoStaleFence`; watcher/turn_recovery.go | checked TLC MaxT=8 (model synced at 09e49709; only the handover was re-synced) |
| LC-HOST-ACCEPTED-CLAIM | A Host delivery whose admission was accepted but whose `MarkReviewDelivered` never ran, for example because of a crash between the two, does not hold its review forever. | engine.go `Sweep` claim expiry (holds while the admission is not aborted) | open, suspected. Accepted is not aborted, so Sweep keeps the claim. What reconciles it after a restart was not traced. |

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
| CAL-RUNS-APPEND | Runs are only added, and a finished run never changes. | store.go `FinishRunWithOutcome` | checked rapid 4000 |
| CAL-LOAD | A restart reloads exactly the calendar that was in memory. | store.go/db.go | checked rapid 4000 |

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

## Elsewhere: inventoried, not yet checked

These are stated here so they can be checked next. "Example-tested" means only
hand-written cases cover them.

### State, files and garbage collection

| ID | Invariant | Source | Status |
|---|---|---|---|
| FILE-ATOMIC | A failed write leaves the old or the new content, never a torn file. A failure before the rename keeps the old content; one after it is `ErrDirSync`. | atomicfile/atomicfile.go | checked exhaustively over all 8 fault phases (existing atomicfile_test.go). This covers error returns, not a process kill, which can leave a `.tmp-*` file behind. |
| GC-KEEP | A kept path outlives its Session until its date, then goes to the trash. The keep record is written before the move, so a crash between them finishes the move next time. | gc/keep.go `MoveKept`, `ExpireKeeps`, `ReleaseKeep` | example-tested |
| GC-NEVER-LIVE | The collector never trashes a live Session's scratch or a path under a keep. | gc/ | open |

### Triggers and notifications

| ID | Invariant | Source | Status |
|---|---|---|---|
| TRIG-BUDGET | A Trigger wakes Brain at most 6 times an hour; outputs over budget merge and deliver later, nothing lost. | trigger/engine.go; docs/calendar.md | example-tested (`TestOverTheHourlyBudget…`, `TestRunawayCheck…`) |
| TRIG-ONCE | A poll Trigger fires once per new output, and outputs gathered while a firing is unhandled coalesce into one wake. | trigger/engine.go | example-tested |
| ALERT-ONCE | An item's alert fires once per alert instant. A stale pass never marks a later alert as sent. | calendar/store.go `MarkAlerted` | example-tested |

### Sessions and servers

| ID | Invariant | Source | Status |
|---|---|---|---|
| SESS-OWNER | Exactly one Worker Session owns a delegated turn. Brain delegates and the Worker executes. | brain/turn_ledger.go, lifecycle Attempt | partly covered by LC-ONE-ATTEMPT; open beyond the lifecycle |
| PROG-REFUSED-LOUD | A refused `worker progress` fails loudly, names the reason and the current turn ID, and never silently drops a report. | docs/work-lifecycle.md "Refused progress reports" | example-tested |
| SERVER-ONE | Exactly one server is current. On a switch, the client rebinds or clears the old server's state. | AGENTS.md; client/core | open (client-side; no model) |
| AUTH-PAIR | A pairing link is single-use and bound to one device key, and a revoked device cannot reconnect. | daemon/auth, daemon/pairlink | example-tested |
| TERM-RESUME | A terminal reconnect resumes from the last acknowledged output with no lost and no duplicated bytes. | daemon/terminal, client/core/terminal | open (terminal corpus covers rendering, not resume) |
