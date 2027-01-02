# Live surfaces: the contract

The live notification, Live Activity and home-screen widgets the user guide
describes in [Notifications](../notifications.md#live-notification-and-widgets).
This is how the daemon feeds them and how each platform draws them.

The daemon decides what they show; the app draws it. Nothing here is new state:
it is read from the same Brain snapshot and Sessions the app already receives,
and counted the way the app's header counts.

## live_state

One projection, `live.State`, from the Brain snapshot:

```json
{
  "kind": "running",
  "epoch": 1792751234567,
  "seq": 12,
  "run_key": "run:%123@1792751300000",
  "title": "perpetuo-fre17-18",
  "phase": "releasing",
  "started_at": 1792751300000,
  "done": 2,
  "total": 5,
  "workers": [{"name": "main:7", "phase": "releasing"}],
  "worker_count": 1,
  "needs_count": 0,
  "question": null,
  "items": [
    {"key": "work:w1", "open": "session", "id": "%7", "title": "perpetuo-fre17-18",
     "line": "Releasing", "agent": "claude", "ring": {"stage": "moving", "percent": 45},
     "started_at": 1792751300000}
  ],
  "running": 1,
  "queued": 0,
  "waiting": 0
}
```

- `items` are what the surfaces draw, at most five (the tallest widget), their
  text clipped so five CJK rows still fit one push: what needs the person
  (Brain's question first, then the newest), then what runs, the one that
  started last first. Each has where a tap goes (`open`: `work`, `session` or
  `brain`, and its `id`), its title and a line (what it does, or what it asks),
  the Session's `agent` (`brain` for Brain's mark: Brain itself, or a Work with
  several Workers), `needs` (`answer` or `approve`) while it waits for the
  person, the Work's progress `ring` as the app draws it (`moving` or `back`
  rounded to 5 and at most 95, or `last`; never a number for the person to
  read), `started_at` (orders the rows, never shown) and, only on a running row
  whose delegated Worker has reported nothing for 20 minutes (`live.StallAfter`)
  and is past the quiet it declared (its `--lease`), `quiet_since`: its last
  report, else its start. A Work's row reads as its
  card: the judge's `shown` title and line, the Work's name and its Worker's
  words only until the judge has written them.
- `running` and `waiting` are the In progress and Waiting counts of the Work
  page, from the same list (`brain.NewWorkList`, `brain/work_list.go`): a Work
  with several Workers counts once. A Session on its own contributes only requests.
  Routine Trigger checks and maintenance are excluded from both counts.
  Questions and faults still use the ordinary request and failure rules.
  `needs_count` is the open-request count other computers show ("1 needs you"):
  Work questions, a Session’s approvals or prompt and Brain’s own prompt. Requests linked to the same thing count once.

- `kind` is `idle`, `running` or `needs_you`. A question outranks running work.
- **Running** uses the executing Worker for each active thing on the Work page. One Worker shows its Work's title and phase; several collapse to
  "N workers". `started_at` is the earliest start (the elapsed clock).
- **Needs you** comes from a Work's own question (structured, with choices) or,
  failing that, the Brain chat chips. `question` is
  `{"id", "kind": "work"|"chat", "work_id", "text", "choices"}`, at most three
  choices, shortened for a notification. A thing with several open requests contributes one to `needs_count`.
- `run_key` names the run: a new Worker starting, or a new question, is a new
  key. The phone uses it for "dismissed stays away until a new Work starts".
- The payload stays well under 2 KB.

`(epoch, seq)` orders states. The epoch is the daemon's boot time, so a restart
cannot make an old state look newer. Only changes a person would see produce a
new state; the elapsed clock and bookkeeping do not, and neither does a running
row's line (what a Worker reported it does): that shows with the next new state
and in every fetch. A row going quiet (`quiet_since` appearing) and moving
again are new states. A row's line is only what its Session reported, never the
terminal's text, and a Session is titled as the app's rows title it. A burst of changes is
coalesced for about 1.5 seconds, and a 20-second safety net catches changes no
broadcast announced.

## How it reaches the phone

- **WebSocket**: `{"type": "live_state", "live": <State>}` to every
  authenticated client on each change. `live_state_get` returns the current
  state (same shape, with the request's `request_id`) so a reconnecting phone
  catches up.
- **Push** (Android, while the app is not connected): a data-only, high-priority
  message through the existing Expo push path, with no title, body, sound or
  `channelId`. Expo turns a `channelId` into an FCM notification block, and a
  phone whose app is not running would then show an empty system notification
  instead of waking the app's service.
  Its data is strings: `mewla_live` = `"1"`, `server_ref` (the phone drops
  state from a server that is not its current one), `epoch`, `seq`, and
  `payload` (the State as JSON). Going idle after idle is not pushed.
- **Push** (iOS, while the app is not running): the same data message with
  `contentAvailable: true`, a silent push that wakes the app so it can update the
  Live Activity and widgets. This is the chosen route, not a fallback: the APNs
  key stays in Expo, and Expo's push API has no ActivityKit (`liveactivity`)
  push type, so the daemon sends the silent push and the app applies it. iOS
  does not deliver it to an app the user force-quit and throttles it, so an
  update can be late or, after a force-quit, missing until the app is opened
  again.
- A device gets live pushes only if its `register_push` said
  `"live_state": true`. Registering again without it turns them off, so a
  device that cannot show them (an iOS build without the extension) receives
  nothing.

## Answering from the notification

`live_answer` with `{request_id, question_id, choice_index}` (0-based):

- The daemon recomputes the current question and requires `question_id` to
  match it. Otherwise it answers `answer_stale` and sends nothing.
- A **Work** question is answered through the Work's existing reply
  (`brain_work_action`'s reply), with the full choice text and the request id.
- A **chat** chip has no daemon-side send, so the daemon only vouches for it
  (`kind: "chat"`, `text`) and the app sends the text through its own outbox.
- The same `request_id` twice is the same answer: the second reply carries
  `"duplicate": true` and nothing is submitted again.

## Widget snapshot token

A home-screen widget cannot hold the device's signing key and must not be able
to do anything but read. It gets its own credential:

- `widget_token_issue` (an authenticated device) returns
  `{"token", "id", "url_path": "/widget/snapshot"}` once. The daemon keeps only
  the token's hash, in `widget_tokens.json` (0600) in its state directory.
- One token per device: issuing again replaces the earlier one.
- `widget_token_revoke` removes the caller's token. Revoking the device removes
  its token, and a token whose device is no longer trusted is refused.
- `GET /widget/snapshot` with `Authorization: Bearer <token>` returns
  `{"live": <State>, "generated_at": <ms>}` with `Cache-Control: no-store`.
  Unknown, revoked or missing tokens get `401` with `WWW-Authenticate: Bearer`;
  other methods get `405`. Pairing and device credentials are not accepted
  there, and the token opens no other route.

A push only tells the widget "changed, fetch now"; the widget reads the state
from this endpoint, so a revoked token stops it for good.

## On the phone (Android)

- The Android host (`client/android`, package `live`, with `LiveController`,
  `LiveNotifier` and `WidgetSync`) owns the surface. Its FCM service
  (`MewlaFirebaseMessagingService`) takes the live data message with the app
  closed; a calendar alert push goes to the calendar alert code, and any other
  message is drawn as a notification.
- The live update is one ongoing notification (id 7101) that asks to be
  promoted. Its title and the status-bar chip's text (ColorOS's 流体云
  capsule) are the summary, what waits for you first ("1 needs you · 6
  running"), never one item's name; its text is the first item, and expanded
  every row as the widget has it. The large icon is the app's cat, attentive
  when something waits for you. No clock: a stalled row's line says "No
  progress since 21:30". With "Live updates" off for the app, or before Android 16 QPR1,
  the same content is a plain ongoing notification. It is taken down when the
  state goes idle, and a swiped-away run stays away until a new run key arrives.
- A tap opens that item (`mewla://sessions/<id>`, `mewla://brain/work/<id>`,
  `mewla://brain`, naming the computer). A Work's question carries its choices;
  a choice opens the app on that question (`mewla://live/answer?q=…&c=…`), which
  sends the answer once. A Session's approval or prompt opens its card.
- The widgets (2x2 and 4x2) draw from the last state and repaint when one
  arrives, by push or by socket. Both resize in both directions. Narrower than
  200 dp a widget shows the cat, the summary and the first item (its title,
  what it does or asks, the red tag when it waits for you); wider, the cat and
  the summary over as many rows as its height fits (`WidgetRender.rowsFor`:
  46 dp plus 44 dp a row, at most five), each in an equal slot so the gap
  between rows is always wider than the one inside a row. Android 12+ gets one
  layout per size and picks by itself; older Android draws for the size the
  launcher reports. Each row is its mark (the progress ring in one colour, the
  bare track, or the red dot when it waits for you; no agent logo), its title,
  its line (in the warning colour when stalled) and the red tag, and each
  opening its Session or Work. Quiet, the cat naps over "All
  quiet" or "1 queued"; a widget that knows nothing (not set up, refused, or
  nothing heard for 12 hours) shows the cat greyed, with no words.
- Debug builds have `live.LivePreviewActivity`, which draws every surface from
  sample states (`--es post running|needs` posts the live update too). A token the daemon refuses clears the widgets
  and is not re-issued until the server is switched; an unreadable token is
  dropped and issued again.
- A server paired through Mewla Relay has no address a widget can fetch, so its
  widgets are fed instead: every state the app applies, by socket or by a push
  that wakes the service with the app closed, is cached and repainted. States
  are ordered by `(epoch, seq)`, so a late one never overwrites a newer one.
  Nothing is issued for the widget on that path.

## On the phone (iOS)

- The iOS host (`client/ios/Sources/Live`) and a WidgetKit extension,
  `MewlaLiveWidgets` (`client/ios/LiveExtension`, a target of
  `client/ios/project.yml`). The app and the extension compile the same
  `MewlaLiveState.swift`, so the state has one shape.
- The Live Activity shows the summary over the first item, as Android's live
  update does: on the Lock Screen and in the expanded Dynamic Island the cat and
  the summary, the first row (mark, title, line, tag), and either a Work
  question's choices or the next two rows; compact, the cat and the running
  count or the tag ("Answer", "Approve"); minimal, the cat. No clock. A tap opens the item; a
  choice opens `mewla://live/answer?q=…&c=…`, which sends the answer once. It
  starts while the app is in the foreground (iOS only allows that), updates in
  the background, and ends when nothing runs or waits. A removed card stays away
  until a new run key arrives.
- Widgets read `live_state.json` from the App Group the app writes on every
  state, and, on a plain URL, fetch `/widget/snapshot` with the same revocable
  token as Android. Small is the summary over the first item, medium and large
  the summary over the tray (three and five rows in equal slots, each a link to
  its Session or Work); on the
  Lock Screen a round one shows the first item's mark and a line one the summary
  and the item. Quiet, the cat naps; a refused token or nothing heard for 12 hours shows
  the cat greyed. Mewla Relay servers show only what the app and pushes applied.
- The cat's stills are PNG sets in the extension's asset catalog.
- The extension is always built and embedded, so every iOS build needs its App ID,
  App Group and provisioning profile: see `docs/ios-ci-release.md`.

## Limits

- iOS: with the app closed, a Live Activity is updated by the silent push above
  (best effort: late sometimes, absent after a force-quit) and cannot be started
  from the background, so the first card of a run appears once the app is open.

- On a plain URL the widget fetches the daemon itself and a revoked phone stops
  at the next refresh. On Mewla Relay the widget only shows what was pushed: it
  shows the greyed cat once its last state is more than 12 hours old. Revoking
  that phone stops the pushes (the daemon turns live pushes off for the device
  that registered them), but the widget keeps its last state until that point.
- Push registrations (token, server ref, platform, alert setting, live state)
  are kept in `<state>/push-registrations.json` (0600) and reloaded at start,
  dropping devices no longer paired; until 12-03 they lived in memory, and
  every daemon restart left a closed app unreachable until it was opened. Only
  the production identities (`ai.mewla`, `.debug`) have a Firebase
  entry; Preview and Mewla Dev builds have no push. The proof is the lane flow
  `client/scripts/flows/push-after-restart.sh` (run it with a production
  debug build: `PHONE_PKG=ai.mewla.debug`).
- With no phone registered for live pushes (the app got no push token), a closed
  app's surfaces keep the last state the open app saw. The daemon logs that
  once per spell ("no phone takes live pushes"); the app sends a
  `push_unregistered` client diagnostic naming why it has no token.
- Live pushes are not receipt-tracked: a newer state always follows, and a lost
  one costs nothing. Dead tokens and missing credentials are handled like any
  other push.
- A Work question is answered only if it is still the current one; a late tap
  changes nothing.
