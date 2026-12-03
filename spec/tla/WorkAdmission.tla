---------------------------- MODULE WorkAdmission ----------------------------
(***************************************************************************)
(* One Mewla Work, one delegated Worker Session, two prompts:              *)
(*   "w" = an ordinary `worker send` that starts the Work's first Attempt   *)
(*   "r" = a Brain follow-up sent under a claimed review handling           *)
(*         (Purpose review, no claim token, Mode fresh)                     *)
(*                                                                         *)
(* Code covered (commit 09e49709; handover re-synced at b2a0e067e):       *)
(*   daemon/lifecycle/reduce.go   KAdmission*, KTurnAdmitted/Done/Lost,     *)
(*                                KReview*, releaseAttempt                  *)
(*   daemon/lifecycle/engine.go   PrepareAdmission, AcceptAdmissionBySignal,*)
(*                                followUpEvents, newerWorkerSubmission,    *)
(*                                FailReviewDelivery, Sweep,                *)
(*                                RetireAbsentPreparedAdmission             *)
(*   daemon/watcher/turn_recovery.go  staleSignalAdmission / release        *)
(*   daemon/brain/settle.go       releaseOrphanAdmissions                   *)
(*                                                                         *)
(* Time: one tick = 5 minutes. Lease = LeaseTicks (the Worker picks it: the   *)
(* incident shows 10, 25 and 30 min), LostGrace 30 min = 6,                   *)
(* orphanAdmissionAfter 10 min = 2, signalAdmissionStaleAfter 45 s -> 1.    *)
(* Tick runs one watcher pass, one Sweep and one settle pass, in that       *)
(* order, after advancing the clock; every action between two Ticks is      *)
(* interleaved freely.                                                      *)
(*                                                                         *)
(* Two switches restore the behaviour before 724b50b3, separately:         *)
(*   PreFixPurpose: a Purpose exempts a prompt from staleSignalAdmission    *)
(*   PreFixStall:   the release runs only when the Worker looks stalled     *)
(*                  (stalledDelegatedTurn: a blocked pane is not stalled)   *)
(* PreFixHandover restores the behaviour before de9f6ce57: a review         *)
(* follow-up's signal needs an open Review or a free Attempt slot, so once  *)
(* Brain resolved the review with the old Attempt active it was rejected    *)
(* forever (SignalNeverRejected, LC-FOLLOWUP-LANDS in spec/INVARIANTS.md).   *)
(*                                                                         *)
(* Origin: the 2026-11-04 formal pilot (Brain worklog pstack-fusion-1104);  *)
(* moved here 2026-12-03 with the handover of de9f6ce57 (followUpEvents'    *)
(* "Purpose review and an active Attempt" case). Re-check after changing    *)
(* the files above: spec/check.sh.                                          *)
(***************************************************************************)
EXTENDS Naturals, FiniteSets

CONSTANTS PreFixPurpose, PreFixStall, PreFixHandover, MaxT, FenceBound, RejBound, LeaseTicks

Tokens == {"w", "r"}
Purpose(t) == IF t = "r" THEN "review" ELSE "none"

LostTicks == 6
OrphanTicks == 2
StaleTicks == 1

VARIABLES
  now,          \* tick
  work,         \* "open" | "closed"
  attempts,     \* set of tokens that are the active Attempt (code: s.Attempt != nil)
  leaseAt,      \* tick of the last lease renewal
  adm,          \* token -> admission status
  prepAt,       \* token -> tick it was prepared
  tstarted,     \* token -> transport marker written
  fate,         \* token -> "none" | "landed" | "dropped": did the text reach the provider
  settledPost,  \* token -> provider settled after this admission was prepared
  prov,         \* provider activity: "busy" | "idle"
  settledAt,    \* tick the provider last settled
  review,       \* "none" | "open" | "claimed" (open = no handler)
  ledger,       \* Session's current brain_turns record: "none" | "running" | "terminal"
  alive,        \* the Session exists
  paneBlocked,  \* the pane is classified blocked (waiting for user input)
  rej      \* ticks during which a landed prompt's signal was rejected

vars == <<now, work, attempts, leaseAt, adm, prepAt, tstarted, fate, settledPost,
          prov, settledAt, review, ledger, alive, paneBlocked, rej>>

Prepared == {t \in Tokens : adm[t] = "prepared"}
ActiveAdmission == Prepared # {}
\* newerWorkerSubmission: a later non-claim, non-aborted submission exists.
Newer(t) == t = "w" /\ adm["r"] \notin {"none", "aborted"}
\* AcceptAdmissionBySignal does not fail with ErrAttemptActive:
CanAccept(t) == /\ adm[t] \in {"prepared", "ambiguous"}
                /\ \/ Newer(t)
                   \/ review # "none"      \* followUpEvents (needs st.Review != nil)
                   \/ attempts = {}
                   \* followUpEvents since de9f6ce57: a Purpose=review follow-up
                   \* whose review Brain already resolved hands the Attempt over.
                   \/ (~PreFixHandover /\ Purpose(t) = "review" /\ attempts # {})
Rejected(t) == /\ alive /\ work = "open" /\ fate[t] = "landed"
               /\ adm[t] \in {"prepared", "ambiguous"} /\ ~CanAccept(t)
WorkerToken == IF fate["r"] = "landed" THEN "r" ELSE "w"

TypeOK ==
  /\ now \in 0..MaxT /\ work \in {"open", "closed"} /\ attempts \subseteq Tokens
  /\ adm \in [Tokens -> {"none", "prepared", "ambiguous", "accepted", "aborted", "retired"}]
  /\ fate \in [Tokens -> {"none", "landed", "dropped"}]
  /\ prov \in {"busy", "idle"} /\ review \in {"none", "open", "claimed"}
  /\ ledger \in {"none", "running", "terminal"}

Init ==
  /\ now = 0 /\ work = "open" /\ attempts = {} /\ leaseAt = 0
  /\ adm = [t \in Tokens |-> "none"] /\ prepAt = [t \in Tokens |-> 0]
  /\ tstarted = [t \in Tokens |-> FALSE] /\ fate = [t \in Tokens |-> "none"]
  /\ settledPost = [t \in Tokens |-> FALSE]
  /\ prov \in {"busy", "idle"} /\ settledAt = 0
  /\ review = "none" /\ ledger = "none" /\ alive = TRUE
  /\ paneBlocked \in (IF PreFixStall THEN BOOLEAN ELSE {FALSE}) /\ rej = [all |-> 0, idle |-> 0]

(* ---- Brain / user ---------------------------------------------------- *)

\* `worker send` with no review handling: Purpose empty, Mode fresh.
SendFirst ==
  /\ alive /\ work = "open" /\ adm["w"] = "none" /\ ~ActiveAdmission
  /\ attempts = {} /\ review # "claimed"
  /\ adm' = [adm EXCEPT !["w"] = "prepared"]
  /\ prepAt' = [prepAt EXCEPT !["w"] = now]
  /\ settledPost' = [settledPost EXCEPT !["w"] = FALSE]
  /\ UNCHANGED <<now, work, attempts, leaseAt, tstarted, fate, prov, settledAt,
                 review, ledger, alive, paneBlocked, rej>>

\* An external judgment obligation opens (stall escalation, lease expiry, ...).
OpenReview ==
  /\ work = "open" /\ review = "none" /\ review' = "open"
  /\ UNCHANGED <<now, work, attempts, leaseAt, adm, prepAt, tstarted, fate, settledPost,
                 prov, settledAt, ledger, alive, paneBlocked, rej>>

ClaimReview ==
  /\ review = "open" /\ review' = "claimed"
  /\ UNCHANGED <<now, work, attempts, leaseAt, adm, prepAt, tstarted, fate, settledPost,
                 prov, settledAt, ledger, alive, paneBlocked, rej>>

\* `worker send` while a handling is claimed: Purpose review, Mode fresh, and
\* the boundReview exception lets it through even with an active Attempt.
SendReviewFollowUp ==
  /\ alive /\ work = "open" /\ review = "claimed" /\ adm["r"] = "none" /\ ~ActiveAdmission
  /\ adm' = [adm EXCEPT !["r"] = "prepared"]
  /\ prepAt' = [prepAt EXCEPT !["r"] = now]
  /\ settledPost' = [settledPost EXCEPT !["r"] = FALSE]
  /\ UNCHANGED <<now, work, attempts, leaseAt, tstarted, fate, prov, settledAt,
                 review, ledger, alive, paneBlocked, rej>>

\* FailReviewDelivery: a definitely unsent review prompt is aborted, handler released.
FailReviewDelivery ==
  /\ review = "claimed" /\ adm["r"] = "prepared" /\ ~tstarted["r"]
  /\ adm' = [adm EXCEPT !["r"] = "aborted"] /\ review' = "open"
  /\ UNCHANGED <<now, work, attempts, leaseAt, prepAt, tstarted, fate, settledPost,
                 prov, settledAt, ledger, alive, paneBlocked, rej>>

\* ResolveReview continue / wait (the exact session_terminal wait names the Attempt).
ResolveReview ==
  /\ work = "open" /\ review # "none" /\ review' = "none"
  /\ UNCHANGED <<now, work, attempts, leaseAt, adm, prepAt, tstarted, fate, settledPost,
                 prov, settledAt, ledger, alive, paneBlocked, rej>>

\* Brain / user closes the Work (complete or cancel): releases the Attempt.
CloseWork ==
  /\ work = "open" /\ work' = "closed" /\ attempts' = {} /\ review' = "none"
  /\ UNCHANGED <<now, leaseAt, adm, prepAt, tstarted, fate, settledPost,
                 prov, settledAt, ledger, alive, paneBlocked, rej>>

(* ---- transport / provider / Worker ----------------------------------- *)

MarkTransportStarted(t) ==
  /\ adm[t] = "prepared" /\ ~tstarted[t] /\ tstarted' = [tstarted EXCEPT ![t] = TRUE]
  /\ UNCHANGED <<now, work, attempts, leaseAt, adm, prepAt, fate, settledPost,
                 prov, settledAt, review, ledger, alive, paneBlocked, rej>>

\* The text reaches the provider, which starts working on it.
Land(t) ==
  /\ alive /\ tstarted[t] /\ fate[t] = "none"
  /\ fate' = [fate EXCEPT ![t] = "landed"] /\ prov' = "busy"
  /\ UNCHANGED <<now, work, attempts, leaseAt, adm, prepAt, tstarted, settledPost,
                 settledAt, review, ledger, alive, paneBlocked, rej>>

\* The keystrokes are swallowed: nothing ever starts for this prompt.
Drop(t) ==
  /\ tstarted[t] /\ fate[t] = "none" /\ fate' = [fate EXCEPT ![t] = "dropped"]
  /\ UNCHANGED <<now, work, attempts, leaseAt, adm, prepAt, tstarted, settledPost,
                 prov, settledAt, review, ledger, alive, paneBlocked, rej>>

\* The provider finishes its activity and goes idle.
ProviderSettle ==
  /\ alive /\ prov = "busy" /\ prov' = "idle" /\ settledAt' = now
  /\ settledPost' = [t \in Tokens |-> IF adm[t] = "prepared" THEN TRUE ELSE settledPost[t]]
  /\ UNCHANGED <<now, work, attempts, leaseAt, adm, prepAt, tstarted, fate,
                 review, ledger, alive, paneBlocked, rej>>

TogglePane ==
  /\ PreFixStall    \* the pane only matters to the pre-fix stall gate; keep the state space small otherwise
  /\ paneBlocked' = ~paneBlocked
  /\ UNCHANGED <<now, work, attempts, leaseAt, adm, prepAt, tstarted, fate, settledPost,
                 prov, settledAt, review, ledger, alive, rej>>

KillSession ==
  /\ alive /\ alive' = FALSE
  /\ UNCHANGED <<now, work, attempts, leaseAt, adm, prepAt, tstarted, fate, settledPost,
                 prov, settledAt, review, ledger, paneBlocked, rej>>

\* The Worker's prompt-carried progress signal: AcceptAdmissionBySignal.
\* When it would return ErrAttemptActive the command is not committed at all.
Signal(t) ==
  /\ alive /\ fate[t] = "landed" /\ CanAccept(t)
  /\ adm' = [adm EXCEPT ![t] = "accepted"]
  /\ IF Newer(t) \/ work = "closed"
       THEN UNCHANGED <<attempts, review, leaseAt, ledger>>
       ELSE /\ attempts' = {t}              \* followUpEvents: resolve review, relinquish, admit
            /\ review' = "none" /\ leaseAt' = now /\ ledger' = "running"
  /\ UNCHANGED <<now, work, prepAt, tstarted, fate, settledPost, prov, settledAt,
                 alive, paneBlocked, rej>>

\* brain.ReassertLiveTurnOwnership: provider-running evidence bound to the Session's
\* CURRENT Attempt renews that Attempt, whichever prompt the Worker is now working on.
Renew ==
  /\ alive /\ prov = "busy" /\ attempts # {} /\ leaseAt' = now
  /\ UNCHANGED <<now, work, attempts, adm, prepAt, tstarted, fate, settledPost,
                 prov, settledAt, review, ledger, alive, paneBlocked, rej>>

\* The Worker reports done under the token it was last given: KTurnDone.
ReportDone ==
  /\ alive /\ attempts = {WorkerToken}
  /\ attempts' = {} /\ review' = "open" /\ ledger' = "terminal"
  /\ UNCHANGED <<now, work, leaseAt, adm, prepAt, tstarted, fate, settledPost,
                 prov, settledAt, alive, paneBlocked, rej>>

\* RetireAbsentPreparedAdmission: only without a Purpose.
ReconcileAbsent(t) ==
  /\ ~alive /\ adm[t] = "prepared" /\ Purpose(t) = "none"
  /\ adm' = [adm EXCEPT ![t] = "retired"]
  /\ UNCHANGED <<now, work, attempts, leaseAt, prepAt, tstarted, fate, settledPost,
                 prov, settledAt, review, ledger, alive, paneBlocked, rej>>

(* ---- periodic: watcher pass, Sweep, settle pass --------------------- *)

Tick ==
  LET n == now + 1
      lost == attempts # {} /\ n >= leaseAt + LeaseTicks + LostTicks
      attempts1 == IF lost THEN {} ELSE attempts
      review1 == IF lost THEN "open" ELSE review    \* KTurnLost: Review reopened, handler gone
      ledger1 == IF lost THEN "terminal" ELSE ledger
      \* watcher: staleSignalAdmission + releaseStaleAdmissions
      stale(t) == /\ adm[t] = "prepared" /\ alive /\ prov = "idle" /\ settledPost[t]
                  /\ n - settledAt >= StaleTicks
                  /\ (PreFixPurpose => Purpose(t) = "none")
                  /\ (PreFixStall => ~paneBlocked)
      \* settle pass: releaseOrphanAdmissions
      orphan(t) == /\ adm[t] = "prepared" /\ work = "open" /\ attempts1 = {}
                   /\ n - prepAt[t] >= OrphanTicks /\ ledger1 # "running"
  IN /\ now < MaxT /\ now' = n
     /\ attempts' = attempts1 /\ review' = review1 /\ ledger' = ledger1
     /\ adm' = [t \in Tokens |-> IF stale(t) \/ orphan(t) THEN "ambiguous" ELSE adm[t]]
     /\ rej' = IF RejBound < 99
                  THEN [all |-> rej.all + (IF \E t \in Tokens : Rejected(t) THEN 1 ELSE 0),
                        idle |-> rej.idle + (IF prov = "idle" /\ (\E t \in Tokens : Rejected(t)) THEN 1 ELSE 0)]
                  ELSE rej
     /\ UNCHANGED <<work, leaseAt, prepAt, tstarted, fate, settledPost, prov, settledAt,
                    alive, paneBlocked>>

Done == now = MaxT /\ UNCHANGED vars

Next ==
  \/ SendFirst \/ OpenReview \/ ClaimReview \/ SendReviewFollowUp \/ FailReviewDelivery
  \/ ResolveReview \/ CloseWork
  \/ \E t \in Tokens : MarkTransportStarted(t) \/ Land(t) \/ Drop(t) \/ ReconcileAbsent(t)
  \/ ProviderSettle \/ TogglePane \/ KillSession \/ Renew \/ ReportDone
  \/ (\E t \in Tokens : Signal(t))
  \/ Tick \/ Done

Spec == Init /\ [][Next]_vars

(* ---- properties ------------------------------------------------------ *)

\* At most one active Attempt per Work.
SingleAttempt == Cardinality(attempts) <= 1

\* The promise in superviseDelegatedTurns: a prepared prompt proven stale
\* (provider settled after it, idle >= 45 s, Session alive) is released on that
\* very watcher pass, whatever its Purpose or the Worker's pane.
NoStaleFence ==
  \A t \in Tokens :
    ~(adm[t] = "prepared" /\ alive /\ prov = "idle" /\ settledPost[t]
      /\ now - settledAt >= StaleTicks)

\* How long a prepared admission (any shape) holds the fence, in ticks.
FenceAgeOK == \A t \in Tokens : adm[t] = "prepared" => now - prepAt[t] <= FenceBound

\* The fence while nothing runs: a prepared prompt, a live Session, an idle provider.
\* Ticks since the later of (prepared, provider settled). The provider is idle
\* either because it settled after the prompt (the covered shape) or because it was
\* already idle before preparation and the prompt never started (the shape the
\* earlier RESULT left uncovered on purpose).
IdleFenceBounded ==
  \A t \in Tokens :
    (adm[t] = "prepared" /\ alive /\ prov = "idle" /\ work = "open") =>
      now - (IF prepAt[t] > settledAt THEN prepAt[t] ELSE settledAt) <= FenceBound

\* The same, for the covered shape only: the provider settled AFTER the prompt was
\* prepared (the staleness the watcher is built to catch).
StaleFenceBounded ==
  \A t \in Tokens :
    (adm[t] = "prepared" /\ alive /\ prov = "idle" /\ work = "open" /\ settledPost[t]) =>
      now - settledAt <= FenceBound

\* A prompt that reached the Worker can always have its own signal accepted.
SignalNeverRejected == \A t \in Tokens : ~Rejected(t)

\* ... and if it is rejected, for how many ticks in total, and for how many of them
\* with the provider idle (the tail after the Worker stops renewing the old Attempt).
RejectionBounded == rej.all <= RejBound
RejectionIdleBounded == rej.idle <= RejBound

=============================================================================
