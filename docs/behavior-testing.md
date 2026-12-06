# Executable Behavior Contracts

Mewla uses ordinary Go tests with stable `TestBDD_nnn_...` names, comments
describing Given/When/Then, and assertions against production state and effects.
There is no Cucumber dependency, custom scenario language, scheduler or test
agent. A passing provider exit or a model's assertion of PASS is not an oracle.

## Scenarios

| ID / executable suffix | Given | When | Then |
| --- | --- | --- | --- |
| BDD-001 `DurableDecisionCleanup/done` | Admitted delegated Worker | Exact terminal report emits Work change, then scripted Brain accepts | Durable result reaches Brain before Work closes; only completed owned Session is removed |
| BDD-001 `.../failed` | Worker failure | Scripted Brain inspects failure and cancels | Failure remains failure, not implicit success |
| BDD-001 `.../accept-before-cleanup-crash` | Decision saved without teardown | Store reopens and cleanup reconciles | Saved decision survives and exact Session is reclaimed idempotently |
| BDD-001 `.../cleanup-failure` | Injected teardown failure | Decision persists; explicit recovery reconciles after fault removal | Failure is visible, acceptance durable, no business input replay |
| BDD-001 `.../reused-session` | Closed old Work, new turn in same Session | Old cleanup runs after reopen | New owner, user Session and Host survive |
| BDD-002 `StaleDeliveredHandlerIncident` | Historical delivered handler never ended | Independent Worker completes, including transcript replacement/restart | New result reaches free Brain lane without manually deleting old handling; summary is terminal evidence |
| BDD-003 `BusyBrainDefersUntilProviderTurnEnds` | Exact foreground provider Activity running | Result arrives, then foreground terminal edge | No interrupt or premature admission; result delivered when lane becomes free |
| BDD-004 `CLIReportToDecisionAndSessionRemoval` | Canonical admission and isolated Unix control server | Actual CLI reports exact turn; scripted Brain explicitly accepts | Production control/Store/Service delivery and cleanup, duplicate report no-op, closure survives reopen |
| BDD-005 `PartialResultNeedsScopedFollowup` | Objective needs A and B; result contains A only | Scripted Brain asks only for missing B, then runtime reopens | Incomplete result is not accepted; later result requires explicit acceptance; no replay of original input |
| BDD-006 `UnrelatedCleanupCannotInvalidateDecision` | Historical cleanup ownership conflict | Independent Work is accepted | Decision succeeds with scoped cleanup; global recovery still reports the genuine historical conflict |
| BDD-007 `CompletedCleanupSerializesWithNewInput` | Old cleanup waiting for input lock | New turn acquires ownership first | Production watcher rejects old cleanup before transport IO |
| BDD-008 `AlreadyReclaimedSessionCleanupIsIdempotent` | Completed ledger identity, Session gone from the host | Production watcher cleanup runs twice | Proven absence succeeds idempotently through the actual cleanup boundary |
| BDD-009 `LostOriginalResultSurvivesWaitAndRestart` | Original admitted turn provisionally lost | Brain waits and Store restarts before exact supplied terminal progress | Original result supersedes loss and requires fresh judgment; duplicates dedupe; cancelled/superseded turns cannot revive |
| BDD-010 `IncompleteInventoryDoesNotDeclareOriginalLost` | Discovery snapshot lacks original Session | Authoritative probe says present, unreadable, or absent | Only proven absence records loss; present/unreadable preserves original progress eligibility without replay |
| BDD-013 `DecisionSavedWithCleanupPending` | Cleanup failure on current completed Session | Control accepts Work | `brain_work_cleanup_pending` includes persisted Work; recovery completes only cleanup, not the business action |
| BDD-015 `UnownedPresentCompletedCleanupIsProtected` | Completed ledger identity, live Session without Mewla ownership marker | Cleanup reconciled twice | Session is untouched and `ErrUnownedSession` stays visible |
| BDD-018 `StartupReconciliationAbsentCompletedIsIdempotent` | Mixed absent completed Session and genuine unowned present target | `ReconcileSignalSystemStartup` twice | Absent target is reclaimed; unowned/active/Host survive; unowned error remains visible |
| BDD-019 `PresentOwnedCleanupRequiresProvenIdentity` | Present owned completed target with recorded identity | Resolver unknown, mismatched/reused generation, matching generation, or dead pane with matching pane generation | Unknown/mismatch refuse with no kill or resource release; known match and proven-absent remain idempotent |

BDD-001 also submits duplicate control and bound provider terminals, asserts no
extra input, and reopens the Store. BDD-002 covers interrupted Host handling.
The watcher cleanup lock and missing-resource tests run in the full Go gate;
they exercise the actual watcher boundary rather than the scripted Session map.
Stable IDs are retained when contracts change.

## Local And CI

From `daemon/`:

```sh
go test -count=1 -timeout 120s ./brain ./cmd/mewla ./watcher -run '^TestBDD_'
go test -json -count=1 -timeout 120s ./brain ./cmd/mewla ./watcher -run '^TestBDD_'
go test ./...
go test -race -p 1 ./...
go vet ./...
go build ./cmd/mewla
```

Use `GOMAXPROCS=2`, `-p 1`, and `GOTMPDIR="$MEWLA_BUILD_TMPDIR"` in shared,
resource-constrained sessions. Tests use temporary directories and isolated
sockets/HTTP listeners with cleanup, not the user's daemon. Do not restart or
deploy the dev daemon for these gates. Watchers already owned by the user may
react to source changes; that is not a controlled deployment or live proof.

CI runs the deterministic contracts as part of `go test ./...`. Consumers of
`go test -json` output (the `Test`, `Action`, `Package` and elapsed-time fields)
must use terminal `pass`/`fail`/`skip` test actions and the process exit status,
not text containing PASS. Deterministic test
decisions are scripted evidence, not demonstrations of actual AI judgment.

## Brain Card Presentation

`TestBDD_BrainCardUnicodeDeliveryHistoryAndAcceptance` runs the actual progress
validator, direct-event emitter and parser, persisted provider/timeline projection,
duplicate delivery and explicit review acceptance. When Bun is installed, its
API payloads execute the mobile timeline projection for live, accepted and
reconnected history. This is deterministic transport testing, not a live AI run.
`TestBrainCardPresentationSubscriptionAndReconnect` also exercises the production
WebSocket subscription handler with a legacy escaped-replacement envelope.

Progress summaries retain their byte budget without splitting UTF-8 code points.
Admission remains byte-exact. Presentation recognizes only a complete reserved
event object with the exact schema, nonempty identities and no duplicate keys;
JSON whitespace, key order and Unicode escaping may normalize. Quoted examples,
partial/unknown envelopes and assistant results remain conversation content.
Legacy damaged summary tails are abbreviated only in the card projection; the
stored evidence is not rewritten. Diagnostic JSON is available in card details,
not expanded into default-card counters. Work lifecycle and diagnostic changes
invalidate mobile projection caches even when the event identity is unchanged.

Run `go test ./brain -run BDD_BrainCard` and
`go test ./server -run BrainCardPresentation` from `daemon/`.

## Recovery Limits

Inventory absence is not process death: reconciliation now requires an
authoritative absent Session probe. Unknown transport fails closed. A lost
producer's durable loss fact and last execution fence permit exact late
terminal evidence even after a wait decision clears the provisional review.
Newer execution or terminal Work invalidates that authority. No progress report
is forged to settle an original incident, and passing a reproduction does not
retroactively prove that a previously rejected live report was delivered.

These regressions cover an owned Session missing from discovery and the
wait/restart supplied-progress rejection. They do not prove arbitrary orphaned
native-process recovery after the underlying Session truly disappears.
The process may still run outside discoverable ownership; that uncertainty
must remain distinct from success and must never authorize business replay.

Worker Session ownership is described in [Worker Session identity](internal/worker-session-identity.md).
