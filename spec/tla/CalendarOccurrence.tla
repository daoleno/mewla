------------------------- MODULE CalendarOccurrence -------------------------
(***************************************************************************)
(* One Mewla scheduled action (daemon/calendar) across launches, agent     *)
(* results, Run now, edits, cancellation and daemon crashes.               *)
(*                                                                         *)
(* Code covered (b2a0e067e):                                               *)
(*   scheduler.go  tick (due / missed window / isLaunching), run,          *)
(*                 failOccurrence, reconcile                               *)
(*   store.go      Claim, RecordLaunch, FinishRunWithOutcome, Update       *)
(*                 (settleSpentOccurrence), Cancel                         *)
(*                                                                         *)
(* Time is in ticks; a series repeats every Period ticks; Window is the    *)
(* missed-action window. The launch goroutine is the pc variable: claim,   *)
(* start the agent, record the launch. A crash loses pc and launching,     *)
(* which live only in memory; the item and its runs are durable.           *)
(*                                                                         *)
(* PreFixSpent restores Update before the CAL-SPENT fix: an edit put the   *)
(* item back to scheduled whatever runs it had. PreFixEarly restores Claim *)
(* before the CAL-NO-EARLY-RUN fix: a scheduled claim took whatever        *)
(* occurrence the item was on, due or not. Both fixes: 2026-12-03.         *)
(***************************************************************************)
EXTENDS Naturals, Sequences, FiniteSets

CONSTANTS Recurring, PreFixSpent, PreFixEarly, MaxT, Period, Window, MaxRuns

VARIABLES
  now,       \* the clock
  up,        \* the daemon runs
  status,    \* "scheduled" | "running" | "completed" | "failed" | "cancelled"
  nextAt,    \* the occurrence the item is on
  runs,      \* Seq of [sf, at, manual, st, launched, prev]: occurrence, claim time
  pc,        \* launch goroutine: "idle" | "claim" | "start" | "record"
  pcManual,  \* the goroutine is a Run now
  starts     \* occurrence -> number of agents started for its scheduled runs

vars == <<now, up, status, nextAt, runs, pc, pcManual, starts>>

Times == 0..(MaxT + 2 * Period)
Statuses == {"scheduled", "running", "completed", "failed", "cancelled"}

RunningIdx == {i \in 1..Len(runs) : runs[i].st = "running"}
Spent(t) == \E i \in 1..Len(runs) : runs[i].sf = t
\* advanceItem until after now: the next occurrence of the series after t.
Advance(t) == CHOOSE u \in Times : u > now /\ u > t /\ (u - t) % Period = 0 /\
                                   \A v \in Times : (v > now /\ v > t /\ (v - t) % Period = 0) => u <= v

TypeOK == /\ now \in 0..MaxT /\ up \in BOOLEAN /\ status \in Statuses /\ nextAt \in Times
          /\ pc \in {"idle", "claim", "start", "record"} /\ Len(runs) <= MaxRuns

Init == /\ now = 0 /\ up = TRUE /\ status = "scheduled" /\ nextAt \in 1..2
        /\ runs = << >> /\ pc = "idle" /\ pcManual = FALSE
        /\ starts = [t \in Times |-> 0]

\* FinishRunWithOutcome for run i with outcome o ("completed" | "failed").
Finish(i, o) ==
  LET r == runs[i]
      runs1 == [runs EXCEPT ![i].st = o]
  IN /\ runs' = runs1
     /\ IF r.manual /\ r.prev = "scheduled" /\ nextAt > now
          THEN status' = "scheduled" /\ nextAt' = nextAt
        ELSE IF Recurring
          THEN status' = "scheduled" /\ nextAt' = Advance(nextAt)
        ELSE status' = o /\ nextAt' = nextAt

(* ---- scheduler pass (tick + reconcile) ------------------------------- *)

\* A due item within the window starts the launch goroutine.
TickLaunch ==
  /\ up /\ pc = "idle" /\ status = "scheduled" /\ nextAt <= now /\ now - nextAt <= Window
  /\ pc' = "claim" /\ pcManual' = FALSE
  /\ UNCHANGED <<now, up, status, nextAt, runs, starts>>

\* Past the window: failOccurrence claims and fails it, or Claim refuses.
TickMissed ==
  /\ up /\ pc = "idle" /\ status = "scheduled" /\ nextAt <= now /\ now - nextAt > Window
  /\ IF Spent(nextAt) \/ Len(runs) >= MaxRuns
       THEN UNCHANGED <<status, nextAt, runs>>
       ELSE /\ runs' = Append(runs, [sf |-> nextAt, at |-> now, manual |-> FALSE, st |-> "failed", launched |-> FALSE, prev |-> status])
            /\ IF Recurring THEN status' = "scheduled" /\ nextAt' = Advance(nextAt)
                            ELSE status' = "failed" /\ nextAt' = nextAt
  /\ UNCHANGED <<now, up, pc, pcManual, starts>>

\* reconcile: a running run whose launch was never recorded is failed, never
\* started again ("so it would not run twice").
Reconcile ==
  /\ up /\ pc = "idle" /\ status = "running"
  /\ \E i \in RunningIdx : ~runs[i].launched /\ Finish(i, "failed")
  /\ UNCHANGED <<now, up, pc, pcManual, starts>>

RunNow ==
  /\ up /\ pc = "idle" /\ status # "running" /\ status # "cancelled"
  /\ pc' = "claim" /\ pcManual' = TRUE
  /\ UNCHANGED <<now, up, status, nextAt, runs, starts>>

(* ---- the launch goroutine ------------------------------------------- *)

Claim ==
  /\ up /\ pc = "claim"
  /\ LET sf == IF pcManual THEN now ELSE nextAt
         refused == status = "running" \/ status = "cancelled" \/ Len(runs) >= MaxRuns
                    \/ (~pcManual /\ Spent(sf))
                    \/ (~pcManual /\ ~PreFixEarly /\ (status # "scheduled" \/ sf > now))
     IN IF refused
          THEN pc' = "idle" /\ UNCHANGED <<status, runs>>
          ELSE /\ runs' = Append(runs, [sf |-> sf, at |-> now, manual |-> pcManual, st |-> "running", launched |-> FALSE, prev |-> status])
               /\ status' = "running" /\ pc' = "start"
  /\ UNCHANGED <<now, up, nextAt, pcManual, starts>>

\* The agent starts (counted per scheduled occurrence) or fails to start.
Start ==
  /\ up /\ pc = "start"
  /\ LET i == Len(runs) IN
     \/ /\ starts' = IF runs[i].manual THEN starts ELSE [starts EXCEPT ![runs[i].sf] = @ + 1]
        /\ pc' = "record" /\ UNCHANGED <<status, nextAt, runs>>
     \/ /\ Finish(i, "failed") /\ pc' = "idle" /\ UNCHANGED starts
  /\ UNCHANGED <<now, up, pcManual>>

RecordLaunch ==
  /\ up /\ pc = "record"
  /\ LET i == Len(runs) IN
       /\ runs[i].st = "running"
       /\ runs' = [runs EXCEPT ![i].launched = TRUE]
  /\ pc' = "idle"
  /\ UNCHANGED <<now, up, status, nextAt, pcManual, starts>>

(* ---- the agent, the person, the machine ------------------------------ *)

AgentEnds ==
  /\ up /\ pc = "idle" /\ status = "running"
  /\ \E i \in RunningIdx, o \in {"completed", "failed"} : runs[i].launched /\ Finish(i, o)
  /\ UNCHANGED <<now, up, pc, pcManual, starts>>

\* Update: any time (the client sends its time back, or a new one), also
\* while a launch goroutine has begun but not yet claimed (status scheduled).
Edit ==
  /\ up /\ status # "running"
  /\ \E t \in 0..MaxT :
       LET last == CHOOSE i \in 1..Len(runs) : runs[i].sf = t /\ \A j \in 1..Len(runs) : runs[j].sf = t => j <= i
           series == CHOOSE u \in Times : u >= t /\ (u - t) % Period = 0 /\ ~Spent(u) /\
                       \A v \in Times : (v >= t /\ (v - t) % Period = 0 /\ ~Spent(v)) => u <= v
       IN IF PreFixSpent \/ ~Spent(t)
            THEN status' = "scheduled" /\ nextAt' = t
          ELSE IF Recurring
            THEN status' = "scheduled" /\ nextAt' = series
          ELSE status' = runs[last].st /\ nextAt' = t
  /\ UNCHANGED <<now, up, runs, pc, pcManual, starts>>

Cancel ==
  /\ up /\ status # "running" /\ status' = "cancelled"
  /\ UNCHANGED <<now, up, nextAt, runs, pc, pcManual, starts>>

Crash == /\ up /\ up' = FALSE /\ pc' = "idle" /\ pcManual' = FALSE
         /\ UNCHANGED <<now, status, nextAt, runs, starts>>
Restart == /\ ~up /\ up' = TRUE /\ UNCHANGED <<now, status, nextAt, runs, pc, pcManual, starts>>

Advance1 == /\ now < MaxT /\ now' = now + 1 /\ UNCHANGED <<up, status, nextAt, runs, pc, pcManual, starts>>

Pass == TickLaunch \/ TickMissed \/ Reconcile
Launch == Claim \/ Start \/ RecordLaunch

Next == Pass \/ Launch \/ RunNow \/ AgentEnds \/ Edit \/ Cancel \/ Crash \/ Restart \/ Advance1

\* The scheduler passes and the launch goroutine run whenever they can.
Spec == Init /\ [][Next]_vars /\ WF_vars(Pass) /\ WF_vars(Launch)

(* ---- properties (CAL-* in spec/INVARIANTS.md) ------------------------ *)

\* CAL-AT-MOST-ONCE: no scheduled occurrence starts two agents, across crashes.
AtMostOnce == \A t \in Times : starts[t] <= 1

\* CAL-RUNNING-IFF and CAL-ONE-RUNNING.
RunningIff == /\ Cardinality(RunningIdx) <= 1
              /\ (status = "running") = (RunningIdx # {})

\* CAL-OCCURRENCE-ONCE: scheduled runs have distinct occurrences.
OccurrenceOnce == \A i, j \in 1..Len(runs) :
                    (i # j /\ ~runs[i].manual /\ ~runs[j].manual) => runs[i].sf # runs[j].sf

\* CAL-NO-EARLY-RUN: a scheduled run never starts before its occurrence.
NoEarlyRun == \A i \in 1..Len(runs) : ~runs[i].manual => runs[i].sf <= runs[i].at

\* CAL-SPENT: a scheduled item never sits on an occurrence a run already took.
NotSpent == status = "scheduled" => ~Spent(nextAt)

\* CAL-DUE-SETTLES: while the daemon runs, a due scheduled item leaves that
\* state (it runs, fails as missed, or moves on). Bounded by MaxRuns: past it
\* the model refuses new runs, so the property is checked only below it.
Due == up /\ status = "scheduled" /\ nextAt <= now /\ Len(runs) < MaxRuns
DueSettles == [](Due => <>~Due)

=============================================================================
