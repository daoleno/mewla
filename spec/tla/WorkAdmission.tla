---------------------------- MODULE WorkAdmission ----------------------------
(***************************************************************************)
(* One Mewla Work, one delegated Worker Session, two prompts:              *)
(*   "w" = an ordinary `worker send` (no review handling claimed)          *)
(*   "r" = a Brain follow-up sent under a claimed review handling           *)
(*         (Purpose review, no claim token, Mode fresh)                     *)
(* Either can be sent first, and either can be sent again after a proven   *)
(* non-submission abort (a retry reuses the token: the aborted admission   *)
(* is ignored by every rule that reads admissions).                        *)
(*                                                                         *)
(* Code covered (synced at 5d7fb123c; first written at 09e49709, which is  *)
(* 60359a1de after the history rewrite):                                    *)
(*   daemon/lifecycle/reduce.go   KAdmission*, KTurnAdmitted/Done/Lost,     *)
(*                                KReview*, releaseAttempt,                 *)
(*                                recoverableTerminal                       *)
(*   daemon/lifecycle/engine.go   PrepareAdmission, AcceptAdmissionBySignal,*)
(*                                followUpEvents, newerWorkerSubmission,    *)
(*                                abortAdmission, ReviveLostAttempt,        *)
(*                                ReportTurnLost, Progress, Sweep,          *)
(*                                RetireAbsentPreparedAdmission             *)
(*   daemon/watcher/turn_recovery.go  staleSignalAdmission / release,       *)
(*                                stalledDelegatedTurn -> EscalateStalledTurn*)
(*   daemon/watcher/session_input.go  abortBeforeMutation                   *)
(*   daemon/brain/settle.go       releaseOrphanAdmissions                   *)
(*   daemon/brain/turn_ledger.go  prepareDelegatedSignalTurnOnce (signal,   *)
(*                                then revival), reassertTurnOwnership      *)
(*   daemon/brain/turn_recovery.go EscalateStalledTurn (a stall is a loss)  *)
(*   daemon/brain/service.go      lease supervision: provider running,      *)
(*                                provider error, background work and a     *)
(*                                screen showing the agent working renew    *)
(*                                                                         *)
(* Changes at the 5d7fb123c sync:                                          *)
(*  - Newer follows PreparedSeq (lastPrep), not "w before r".              *)
(*  - The Worker's own unsent prompt is aborted by abortBeforeMutation,    *)
(*    which leaves the review handling claimed (FailReviewDelivery is the  *)
(*    Host delivery's, keyed by the handler token); the claim is released  *)
(*    on its own (ReleaseClaim: claim expiry, failed Host delivery,        *)
(*    ReplayInterruptedReview).                                            *)
(*  - Lose: an Attempt is released as lost by evidence at any time (stall  *)
(*    escalation, process/evidence/ownership loss, Session closed, agent   *)
(*    ended), besides the Sweep's lease escalation in Tick.                *)
(*  - Revive: the Worker's own running report on the lost turn re-admits   *)
(*    it (ReviveLostAttempt, 94cbdacdf), unless a newer prompt waits.      *)
(*  - Renew needs no running provider: a held provider error (7c18b4f7c),  *)
(*    background work (f4e5fc808) or the agent working on screen          *)
(*    (ddf931aca) renew the current Attempt too.                           *)
(*  - ReportDone takes any reported active turn.                           *)
(*  - Prefix configs for PreFixPurpose and PreFixStall; every config uses  *)
(*    VIEW Canon (below): main holds without it too (MaxT = 8: 14.3M      *)
(*    states, 104 s), and at MaxT = 5 the full space projects onto exactly *)
(*    the VIEW's 68676 states.                                             *)
(*                                                                         *)
(* Not modeled: conditional steer (332793df2's steer whose predecessor      *)
(* ended), the agent relaunch (its hold skips the stale release for up to  *)
(* agentRelaunchHold = 10 min after a relaunch, turn_recovery.go           *)
(* superviseDelegatedTurns), runtime close + ReopenSettledWork (CloseWork  *)
(* is unguarded, so it over-approximates the close), Host deliveries       *)
(* (claim tokens), the late done of a lost turn (its review effect is      *)
(* ResolveReview + OpenReview).                                             *)
(*                                                                         *)
(* Time: one tick = 5 minutes. Lease = LeaseTicks (the Worker picks it: the   *)
(* incident shows 10, 25 and 30 min), LostGrace 30 min = 6,                   *)
(* orphanAdmissionAfter 10 min = 2, signalAdmissionStaleAfter 45 s -> 1.    *)
(* Tick runs one watcher pass, one Sweep and one settle pass, in that       *)
(* order, after advancing the clock; every action between two Ticks is      *)
(* interleaved freely.                                                      *)
(*                                                                         *)
(* Two switches restore the behaviour before 1f2cc2872 (724b50b3 before    *)
(* the rewrite), separately:                                               *)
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
Other(t) == IF t = "w" THEN "r" ELSE "w"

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
  rej,          \* ticks during which a landed prompt's signal was rejected
  lastPrep,     \* token prepared last (highest PreparedSeq), "none" before any
  lostTok,      \* token whose loss is the Work's latest Attempt transition
                \* (recoverableTerminal: Fence = lost generation + 1), else "none"
  lossReview    \* the open review is lostTok's turn_lost review

admVars == <<lastPrep, lostTok, lossReview>>
vars == <<now, work, attempts, leaseAt, adm, prepAt, tstarted, fate, settledPost,
          prov, settledAt, review, ledger, alive, paneBlocked, rej, admVars>>

Prepared == {t \in Tokens : adm[t] = "prepared"}
ActiveAdmission == Prepared # {}
\* newerWorkerSubmission: a later-prepared non-claim, non-aborted submission exists.
Newer(t) == /\ lastPrep = Other(t) /\ adm[Other(t)] \notin {"none", "aborted"}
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
\* ReviveLostAttempt's refusal: a newer prompt is prepared or ambiguous.
NewerWaiting(t) == lastPrep = Other(t) /\ adm[Other(t)] \in {"prepared", "ambiguous"}

TypeOK ==
  /\ now \in 0..MaxT /\ work \in {"open", "closed"} /\ attempts \subseteq Tokens
  /\ adm \in [Tokens -> {"none", "prepared", "ambiguous", "accepted", "aborted", "retired"}]
  /\ fate \in [Tokens -> {"none", "landed", "dropped"}]
  /\ prov \in {"busy", "idle"} /\ review \in {"none", "open", "claimed"}
  /\ ledger \in {"none", "running", "terminal"}
  /\ lastPrep \in Tokens \cup {"none"} /\ lostTok \in Tokens \cup {"none"}
  /\ lossReview \in BOOLEAN /\ (lossReview => lostTok # "none" /\ review # "none")

Init ==
  /\ now = 0 /\ work = "open" /\ attempts = {} /\ leaseAt = 0
  /\ adm = [t \in Tokens |-> "none"] /\ prepAt = [t \in Tokens |-> 0]
  /\ tstarted = [t \in Tokens |-> FALSE] /\ fate = [t \in Tokens |-> "none"]
  /\ settledPost = [t \in Tokens |-> FALSE]
  /\ prov \in {"busy", "idle"} /\ settledAt = 0
  /\ review = "none" /\ ledger = "none" /\ alive = TRUE
  /\ paneBlocked \in (IF PreFixStall THEN BOOLEAN ELSE {FALSE}) /\ rej = [all |-> 0, idle |-> 0]
  /\ lastPrep = "none" /\ lostTok = "none" /\ lossReview = FALSE

(* ---- Brain / user ---------------------------------------------------- *)

\* PrepareAdmission of a fresh prompt t (a first send, or a retry after abort).
Prepare(t) ==
  /\ adm' = [adm EXCEPT ![t] = "prepared"]
  /\ prepAt' = [prepAt EXCEPT ![t] = now]
  /\ settledPost' = [settledPost EXCEPT ![t] = FALSE]
  /\ tstarted' = [tstarted EXCEPT ![t] = FALSE]
  /\ fate' = [fate EXCEPT ![t] = "none"]
  /\ lastPrep' = t

\* `worker send` with no review handling: Purpose empty, Mode fresh
\* (turn_ledger.PrepareInputAdmission adds the Purpose whenever a handling is claimed).
SendFirst ==
  /\ alive /\ work = "open" /\ adm["w"] \in {"none", "aborted"} /\ ~ActiveAdmission
  /\ attempts = {} /\ review # "claimed"
  /\ Prepare("w")
  /\ UNCHANGED <<now, work, attempts, leaseAt, prov, settledAt,
                 review, ledger, alive, paneBlocked, rej, lostTok, lossReview>>

\* An external judgment obligation opens (due retry, unadmitted-prompt stall, ...).
OpenReview ==
  /\ work = "open" /\ review = "none" /\ review' = "open"
  /\ UNCHANGED <<now, work, attempts, leaseAt, adm, prepAt, tstarted, fate, settledPost,
                 prov, settledAt, ledger, alive, paneBlocked, rej, admVars>>

ClaimReview ==
  /\ review = "open" /\ review' = "claimed"
  /\ UNCHANGED <<now, work, attempts, leaseAt, adm, prepAt, tstarted, fate, settledPost,
                 prov, settledAt, ledger, alive, paneBlocked, rej, admVars>>

\* The handling goes without resolving the review: claim expiry (Sweep), a failed
\* Host delivery (FailReviewDelivery), ReplayInterruptedReview, ReleaseReview.
ReleaseClaim ==
  /\ review = "claimed" /\ review' = "open"
  /\ UNCHANGED <<now, work, attempts, leaseAt, adm, prepAt, tstarted, fate, settledPost,
                 prov, settledAt, ledger, alive, paneBlocked, rej, admVars>>

\* `worker send` while a handling is claimed: Purpose review, Mode fresh, and
\* the boundReview exception lets it through even with an active Attempt.
SendReviewFollowUp ==
  /\ alive /\ work = "open" /\ review = "claimed" /\ adm["r"] \in {"none", "aborted"}
  /\ ~ActiveAdmission
  /\ Prepare("r")
  /\ UNCHANGED <<now, work, attempts, leaseAt, prov, settledAt,
                 review, ledger, alive, paneBlocked, rej, lostTok, lossReview>>

\* abortBeforeMutation -> AbortInputAdmission: the prompt provably never left
\* (a structured send's NotSent may come after the transport marker). The
\* review handling, if any, stays claimed.
AbortUnsent(t) ==
  /\ adm[t] = "prepared" /\ fate[t] = "none"
  /\ adm' = [adm EXCEPT ![t] = "aborted"]
  /\ UNCHANGED <<now, work, attempts, leaseAt, prepAt, tstarted, fate, settledPost,
                 prov, settledAt, review, ledger, alive, paneBlocked, rej, admVars>>

\* ResolveReview continue / wait (the exact session_terminal wait names the Attempt).
ResolveReview ==
  /\ work = "open" /\ review # "none" /\ review' = "none" /\ lossReview' = FALSE
  /\ UNCHANGED <<now, work, attempts, leaseAt, adm, prepAt, tstarted, fate, settledPost,
                 prov, settledAt, ledger, alive, paneBlocked, rej, lastPrep, lostTok>>

\* Brain / user closes the Work (complete or cancel): releases the Attempt.
CloseWork ==
  /\ work = "open" /\ work' = "closed" /\ attempts' = {} /\ review' = "none"
  /\ lostTok' = "none" /\ lossReview' = FALSE
  /\ UNCHANGED <<now, leaseAt, adm, prepAt, tstarted, fate, settledPost,
                 prov, settledAt, ledger, alive, paneBlocked, rej, lastPrep>>

(* ---- transport / provider / Worker ----------------------------------- *)

MarkTransportStarted(t) ==
  /\ adm[t] = "prepared" /\ ~tstarted[t] /\ tstarted' = [tstarted EXCEPT ![t] = TRUE]
  /\ UNCHANGED <<now, work, attempts, leaseAt, adm, prepAt, fate, settledPost,
                 prov, settledAt, review, ledger, alive, paneBlocked, rej, admVars>>

\* A send error after the first byte: MarkInputAdmissionAmbiguous at once.
TransportAmbiguous(t) ==
  /\ adm[t] = "prepared" /\ tstarted[t] /\ adm' = [adm EXCEPT ![t] = "ambiguous"]
  /\ UNCHANGED <<now, work, attempts, leaseAt, prepAt, tstarted, fate, settledPost,
                 prov, settledAt, review, ledger, alive, paneBlocked, rej, admVars>>

\* The text reaches the provider, which starts working on it.
Land(t) ==
  /\ alive /\ tstarted[t] /\ fate[t] = "none" /\ adm[t] # "aborted"
  /\ fate' = [fate EXCEPT ![t] = "landed"] /\ prov' = "busy"
  /\ UNCHANGED <<now, work, attempts, leaseAt, adm, prepAt, tstarted, settledPost,
                 settledAt, review, ledger, alive, paneBlocked, rej, admVars>>

\* The keystrokes are swallowed: nothing ever starts for this prompt.
Drop(t) ==
  /\ tstarted[t] /\ fate[t] = "none" /\ adm[t] # "aborted"
  /\ fate' = [fate EXCEPT ![t] = "dropped"]
  /\ UNCHANGED <<now, work, attempts, leaseAt, adm, prepAt, tstarted, settledPost,
                 prov, settledAt, review, ledger, alive, paneBlocked, rej, admVars>>

\* The provider finishes its activity and goes idle.
ProviderSettle ==
  /\ alive /\ prov = "busy" /\ prov' = "idle" /\ settledAt' = now
  /\ settledPost' = [t \in Tokens |-> IF adm[t] = "prepared" THEN TRUE ELSE settledPost[t]]
  /\ UNCHANGED <<now, work, attempts, leaseAt, adm, prepAt, tstarted, fate,
                 review, ledger, alive, paneBlocked, rej, admVars>>

TogglePane ==
  /\ PreFixStall    \* the pane only matters to the pre-fix stall gate; keep the state space small otherwise
  /\ paneBlocked' = ~paneBlocked
  /\ UNCHANGED <<now, work, attempts, leaseAt, adm, prepAt, tstarted, fate, settledPost,
                 prov, settledAt, review, ledger, alive, rej, admVars>>

KillSession ==
  /\ alive /\ alive' = FALSE
  /\ UNCHANGED <<now, work, attempts, leaseAt, adm, prepAt, tstarted, fate, settledPost,
                 prov, settledAt, review, ledger, paneBlocked, rej, admVars>>

\* The Worker's prompt-carried progress signal: AcceptAdmissionBySignal.
\* When it would return ErrAttemptActive the command is not committed at all.
Signal(t) ==
  /\ alive /\ fate[t] = "landed" /\ CanAccept(t)
  /\ adm' = [adm EXCEPT ![t] = "accepted"]
  /\ IF Newer(t) \/ work = "closed"
       THEN UNCHANGED <<attempts, review, leaseAt, ledger, lostTok, lossReview>>
       ELSE /\ attempts' = {t}              \* followUpEvents: resolve review, relinquish, admit
            /\ review' = "none" /\ leaseAt' = now /\ ledger' = "running"
            /\ lostTok' = "none" /\ lossReview' = FALSE   \* the fence moved
  /\ UNCHANGED <<now, work, prepAt, tstarted, fate, settledPost, prov, settledAt,
                 alive, paneBlocked, rej, lastPrep>>

\* reassertTurnOwnership -> Progress: evidence bound to the Session's CURRENT
\* Attempt renews it: a running provider Activity, a provider error held for
\* recovery, the Worker's own background work, or its screen showing the agent
\* working (service.go lease supervision). None needs the provider to be busy.
Renew ==
  /\ alive /\ attempts # {} /\ leaseAt' = now
  /\ UNCHANGED <<now, work, attempts, adm, prepAt, tstarted, fate, settledPost,
                 prov, settledAt, review, ledger, alive, paneBlocked, rej, admVars>>

\* The Worker reports done on the active turn: KTurnDone opens turn_done.
ReportDone(t) ==
  /\ alive /\ attempts = {t} /\ fate[t] = "landed"
  /\ attempts' = {} /\ review' = "open" /\ ledger' = "terminal"
  /\ lostTok' = "none" /\ lossReview' = FALSE
  /\ UNCHANGED <<now, work, leaseAt, adm, prepAt, tstarted, fate, settledPost,
                 prov, settledAt, alive, paneBlocked, rej, lastPrep>>

\* KTurnLost from evidence (ReportTurnLost): stall escalation, process loss,
\* evidence or ownership loss, Session closed, agent ended. The review is
\* replaced by the turn_lost review, whose handler is gone.
Lose(t) ==
  /\ work = "open" /\ attempts = {t}
  /\ attempts' = {} /\ review' = "open" /\ ledger' = "terminal"
  /\ lostTok' = t /\ lossReview' = TRUE
  /\ UNCHANGED <<now, work, leaseAt, adm, prepAt, tstarted, fate, settledPost,
                 prov, settledAt, alive, paneBlocked, rej, lastPrep>>

\* The Worker's own running/attention report on the turn released as lost:
\* ReviveLostAttempt (after its signal, if still pending, was accepted).
Revive(t) ==
  /\ alive /\ work = "open" /\ attempts = {} /\ lostTok = t /\ fate[t] = "landed"
  /\ adm[t] = "accepted" /\ ~NewerWaiting(t)
  /\ attempts' = {t} /\ leaseAt' = now /\ ledger' = "running"
  /\ review' = IF lossReview THEN "none" ELSE review
  /\ lostTok' = "none" /\ lossReview' = FALSE
  /\ UNCHANGED <<now, work, adm, prepAt, tstarted, fate, settledPost, prov, settledAt,
                 alive, paneBlocked, rej, lastPrep>>

\* RetireAbsentPreparedAdmission: only without a Purpose.
ReconcileAbsent(t) ==
  /\ ~alive /\ adm[t] = "prepared" /\ Purpose(t) = "none"
  /\ adm' = [adm EXCEPT ![t] = "retired"]
  /\ UNCHANGED <<now, work, attempts, leaseAt, prepAt, tstarted, fate, settledPost,
                 prov, settledAt, review, ledger, alive, paneBlocked, rej, admVars>>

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
     /\ lostTok' = IF lost THEN CHOOSE t \in attempts : TRUE ELSE lostTok
     /\ lossReview' = IF lost THEN TRUE ELSE lossReview
     /\ adm' = [t \in Tokens |-> IF stale(t) \/ orphan(t) THEN "ambiguous" ELSE adm[t]]
     /\ rej' = IF RejBound < 99
                  THEN [all |-> rej.all + (IF \E t \in Tokens : Rejected(t) THEN 1 ELSE 0),
                        idle |-> rej.idle + (IF prov = "idle" /\ (\E t \in Tokens : Rejected(t)) THEN 1 ELSE 0)]
                  ELSE rej
     /\ UNCHANGED <<work, leaseAt, prepAt, tstarted, fate, settledPost, prov, settledAt,
                    alive, paneBlocked, lastPrep>>

Done == now = MaxT /\ UNCHANGED vars

Next ==
  \/ SendFirst \/ OpenReview \/ ClaimReview \/ ReleaseClaim \/ SendReviewFollowUp
  \/ ResolveReview \/ CloseWork
  \/ \E t \in Tokens : \/ MarkTransportStarted(t) \/ TransportAmbiguous(t) \/ Land(t)
                       \/ Drop(t) \/ AbortUnsent(t) \/ ReconcileAbsent(t)
                       \/ Signal(t) \/ ReportDone(t) \/ Lose(t) \/ Revive(t)
  \/ ProviderSettle \/ TogglePane \/ KillSession \/ Renew
  \/ Tick \/ Done

Spec == Init /\ [][Next]_vars

\* VIEW for TLC: forgets clock values nothing can read again, so states that
\* differ only there are explored once. Each forgotten value is rewritten before
\* any action or checked invariant reads it again:
\*   leaseAt without an Attempt (every admission sets it; Tick and Renew read it
\*   only with an Attempt), prepAt / settledPost of a token not prepared (Prepare
\*   resets them; orphan, stale and NoStaleFence read them only while prepared),
\*   settledAt while no prepared token has settledPost (settledPost turns TRUE
\*   only in ProviderSettle, which sets settledAt). FenceAgeOK, IdleFenceBounded
\*   and StaleFenceBounded read prepAt/settledAt otherwise: check them without it.
StaleSeen == \E t \in Tokens : adm[t] = "prepared" /\ settledPost[t]
Canon == <<now, work, attempts, IF attempts = {} THEN 0 ELSE leaseAt, adm,
           [t \in Tokens |-> IF adm[t] = "prepared" THEN prepAt[t] ELSE 0],
           tstarted, fate,
           [t \in Tokens |-> adm[t] = "prepared" /\ settledPost[t]],
           prov, IF StaleSeen THEN settledAt ELSE 0,
           review, ledger, alive, paneBlocked, rej, admVars>>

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
