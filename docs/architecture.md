# Architecture

Mewla is a mobile-native control plane for coding agents that continue to run on
the user's computer. The daemon remains the business-logic and data owner.
Self-managed Pair/direct connectivity is the normal path. Explicitly configured
Mewla Relay adds an optional reachability path; it does not move Sessions,
Terminal, Brain, Chat, Calendar, Work, files, or credentials into the relay.

## System shape

```text
                          operator-only HTTPS
                          /healthz /readyz /metrics
                                      │
[Android / iOS app]                   │
  shared StoredServer owner           │
  native SPKI-pinned TLS              │
          │                           │
          │ inner TLS 1.3 carrying HTTP/1.1 + WSS
          ▼                           ▼
┌───────────────── Regional Mewla Relay ──────────────────┐
│ bounded TLS ClientHello SNI routing only                │
│ opaque bidirectional L4 streams; no inner TLS keys      │
│ in-memory route presence and one-time admissions        │
└───────────────┬─────────────────────────────────────────┘
                │ outer TLS 1.3, daemon-initiated only
                │ one control connection + one outbound data
                │ connection per mobile stream
                ▼
        [daemon Relay Connector]
                │ terminates the pinned inner TLS
                ▼
        [the existing daemon HTTP handler]
 /ws /pair /auth-check /upload /session-file-capability /session-file /health /devices
                │
                ▼
 [session host, agent CLIs, repositories, daemon-local state]
```

LAN, Tailscale, Cloudflare Tunnel, and reverse-proxy origins continue to call
the exact same daemon HTTP handler without Mewla Relay. The daemon opens no new
public listener for Mewla Relay.

The same handler also serves the client's web build (`daemon/webui`, built by `scripts/build-web-ui.sh`) to loopback
and to the HTTPS addresses in the daemon's address book (`mewla address`). A
browser pairs as one more device and uses the same signed requests; see
[In a browser](connect-and-pair.md#in-a-browser).

## Durable invariants

1. Exactly one `StoredServer` is current. Relay regions and future direct paths
   are transport candidates of that record, never extra servers and never a
   feature-local server picker.
2. The daemon is the sole application endpoint. Relay loss cannot make a
   self-managed/LAN transport depend on the relay.
3. The relay has no inner TLS private key and cannot read HTTP paths, headers,
   device signatures, WebSocket messages, Terminal bytes, prompts, or files.
4. Existing Ed25519 daemon identity and enrolled device keys remain the
   application trust anchors. A separate Relay TLS key is explicitly signed by
   the daemon identity in Pairing V2.
5. Pairing admissions, enrollment tokens, stream tickets, auth nonces, and
   device signatures are purpose-bound and replay resistant. A signed device
   request is accepted at most once, across daemon restarts too: its nonce is
   written with the request's last-seen record and kept until the request's
   time window has passed.
6. Android and iOS consume the same TypeScript transport contract. Only the
   TLS/SPKI socket bridge is platform native.

## Execution Ownership

Brain owns objectives, scheduling, review and acceptance. A Mewla Worker is its
managed execution unit, distinct from provider-native Agent roles and Codex
internal subagents. The lifecycle engine serializes Work transitions; Watcher
supplies exact Session/process evidence and publishes ordered projections.
Host transport receipts and Worker execution authority are separate records.
See [Work lifecycle](work-lifecycle.md) for receipt and upgrade contracts.

Watcher takes an inventory epoch before external reads. A registration or
control update after that boundary cannot be deleted or overwritten by the old
inventory. Missing-Session evidence is persisted outside the state lock and
retried on storage failure. Event publication is serialized separately, so a
slow event consumer can read a snapshot without deadlocking the publisher.

The app's current-server owner also guards delayed results. Sessions, service
discovery, Stats, Terminal and Work routes do not choose a server by latency or
aggregate configuration records. If the persisted current server is no longer
paired, the app has no current server and shows its no-server state; it does not
fall back to the first paired computer (only a phone that never stored a current
server picks the first one, once). Removing the computer in use from its settings
page moves to the next remaining computer as that action's explicit choice.
Switching servers hides old data immediately;
already-submitted operations retain their original identity until settlement.
Unsaved Work text remains in the app-lifetime Work draft store, keyed by server
and document. This is not durable offline storage; daemon saves remain the
durable document authority.

## Mewla Relay protocol

The MVP deliberately uses standard, widely implemented primitives:

| Boundary                       | Protocol                                                       | Reason                                                                                        |
| ------------------------------ | -------------------------------------------------------------- | --------------------------------------------------------------------------------------------- |
| Phone to daemon, through relay | TLS 1.3 with X.509 Ed25519 certificate and Pairing V2 SPKI pin | True end-to-end confidentiality/authentication; relay has no inner key                        |
| Direct address to a hosted computer | TLS 1.2 or 1.3 with the computer's WebPKI certificate, only for its `*.m.mewla.ai` hostname | An iPhone's WebSocket stack cannot speak TLS 1.3; forward-secret AEAD suites only. The pinned path stays TLS 1.3 |
| Inner application stream       | HTTP/1.1, WebSocket Upgrade, Range and streaming bodies        | Preserves every current full-origin route without an application rewrite                      |
| Connector control/data         | TLS 1.3 TCP, ALPN/frame protocol version 2                     | Length-bounded control, atomic pairing-admission commit, and explicit mixed-version failure   |
| Relay routing                  | bounded TLS ClientHello SNI inspection                         | Routes before forwarding while preserving the complete inner ClientHello                      |
| Each client stream             | a fresh daemon-outbound connector data connection              | Natural stream isolation and backpressure; large upload cannot block Terminal in a shared mux |

The relay does not terminate the inner TLS. Its stable SNI label is a random
128-bit route ID. Pairing uses a separate random 128-bit admission alias that
expires. A client TLS connection first reserves the alias; an empty TLS
preflight or a non-`POST /pair` request releases that reservation. The
Connector commits consumption through a daemon-signed
route+alias+stream control message only after it receives the actual pairing
request. The relay performs that commit atomically, so concurrent use and
post-pair replay still fail without the relay reading inner HTTP. Once routed,
the relay sends the connector a random stream ID and 256-bit single-use
attachment ticket.

Connector registration and admission requests carry:

- protocol version
- random route and nonce
- daemon ID and public key
- short timestamp
- operator-provisioned connector admission token
- an Ed25519 daemon signature over a domain-separated canonical frame

The operator token is an MVP service-admission control, not application trust.
It is never sent to the phone and cannot impersonate a daemon or decrypt a
stream. There is intentionally no user-account database or global control plane
in this slice.

### Backpressure and isolation

Relay copies use fixed 32 KiB buffers, one shared last-progress clock for both
directions, socket read/write deadlines, bounded client/route/handshake
concurrency, and no unbounded stream queue. Only a stream with no progress in
either direction reaches the idle timeout. A one-sided EOF propagates
`CloseWrite` and leaves the reverse direction open to drain a delayed response.
TCP backpressure reaches the sender. Each HTTP or WebSocket connection has its
own outer connector socket, so a large `/upload` body is independent of a live
Terminal WebSocket. Existing daemon uploads are HTTP, while Terminal remains on
`/ws`; Relay preserves that separation.

Inside the daemon, each `/ws` client has its own ordered send queue and a single
writer goroutine. Broadcasts, request replies and watcher events only enqueue,
so a client that stops reading (a suspended phone, a dead proxy leg) never
stalls broadcast, the watcher, control-socket writes or session creation. The
writer sends each message in 32 KiB chunks and renews the 30 s write deadline
per chunk, so the deadline measures progress: a slow link that keeps draining
is never cut off mid-snapshot, while a client that accepts nothing for 30 s or
lets its queue pass 16 MiB is closed and reconnects to fresh snapshots. JSON
messages use permessage-deflate when the client offers it. A client whose
WebSocket cannot negotiate that (the apps, on NSH's WebSocket) offers the
subprotocol `mewla.frames.deflate-raw` beside its auth subprotocol; the writer
then sends each JSON message of 1 KiB or more as one binary message of raw
DEFLATE (RFC 1951), and smaller ones as text. The handshake still selects the
auth subprotocol, and a client that does not offer it gets text. The
connection-lost log line adds `frames=deflate-raw wire=<bytes>` for such a
client.

A thread's first snapshot can come in two parts. A
`codex_conversation_subscribe` with `first_events: N` gets a
`codex_conversation_snapshot` of the newest N events, then the older events
as `codex_conversation_delta`s of the next revisions, 40 events each and the
newest first, so a phone on a slow link paints the end of the thread from a
few KB while the rest follows, and takes in each page in a call of its own.
Without it, or for a thread of N events or fewer, the snapshot is the whole
thread.

Brain Chat live text (on by default; `mewla brain live-text off` writes "off"
to a flag file in the state directory, read at most once a second). A Claude Session on a Mewla Provider
reaches its model through the daemon's gateway route; the route tees the
`text/event-stream` the agent gets into `daemon/livetext`, after the agent's
write and only for an uncompressed 200, only for Brain's host Session (a
Worker's request is not parsed), and only for a main-thread candidate
(streamed, with tools, last message from the user once Claude's own trailing
`system` messages are passed over, no `x-claude-code-agent-id`, no
`cc_is_subagent`). A compaction request (its last user message carries Claude
Code's "Your task is to create a detailed summary of …" instructions) is read
only for when it runs, none of its text: while it streams, Brain Chat gets one
`live:compact:<n>` status row, "Compacting conversation…", and once Claude
writes the summary record the durable thread has "Conversation compacted" in
its place. A Brain Chat subscription that
sends `live_text: true` then gets, beside the durable thread, `live:<key>` rows
with `partial: true` for the reply that answers the transcript's latest user
record (its text digest, or the tool_use ids its tool results answer). Each
row shows all its text at least 0.5 s old, word by word, held back only where
it would change shape once the next characters come (a last line that is only
a block marker so far, like `-`, `1.` or `|---`, or a code fence's line not yet
whole; a trailing `*`, `_`, `` ` ``, `[` with no text after it; a mermaid
block and all after it), frozen when the reply is cut off, so a partial is
always a prefix of the final text and never shrinks (a row whose text cannot
be read as a prefix keeps what it showed). What a row showed is kept per
reply of the hub (its reply id and stream key, `liveShownKey`), so a Session
never shows another Session's text whose stream key is the same (two Codex
providers can give their messages the same id). The
key is `stream_key`, `<message.id>:<text-block ordinal>`, which the final
transcript event carries too: the client keys the row by it, so the final
takes the partial's place without a remount, and the partial is dropped once
the final exists. Partials live only in the subscription: never in Brain's
store, Find, Brain context, Work events or notifications. Live rows move the
poll at most every 150 ms (so every 220 ms tick). The app types a growing row
(only a `reply:<stream_key>` row, a Claude, Pi or Codex reply's; Grok partials
show as they come) out at the reply's own pace (`client/core/timeline/reveal.ts`): it keeps about
0.45 s of arrived text in hand and lets a few characters out each frame, never
stopping inside a block marker, and counts the row as streaming until every
character is out, so the final row lands as the same text. While it types,
the row is drawn from a parsed document (`TextView.parse` with `streaming`):
the web host draws a TextView whose `markdown` a frame changed only with the
next other update. Such a client's deltas carry growth as
`body_from` (the id whose held body this one extends) and `body_append`, a
growing row as only `{id, kind, partial, body_from, body_append}`, and leave
out conversation fields the client already holds; a client that does not hold
`body_from`'s row asks for a snapshot.

Pi's replies take the same path without the gateway (Pi talks to its provider
in any wire format). Pi's extension (`daemon/agentevents/pi/extension.js`)
subscribes to Pi's `message_start`, `message_update` (text deltas) and
`message_end` and sends `reply_start`, `reply_text` (coalesced for 40 ms) and
`reply_end` over its socket, keyed by the message's own timestamp; the daemon
(`pi.Replies`) opens a `livetext.Stream` under the Session, any Session, not
only Brain's host. The reply is the agent's own report, so it needs no match
to the transcript and has no hold-back (an abort keeps all the text Pi has),
and the row is the same `live:<key>` row with `source: pi`. The key is
`pi:<message timestamp>:<text-block ordinal>`; Pi stores the same timestamp on
the message in its session file, so the final row (`work.PiStreamKey`) takes
the partial's place. A Worker's chat (not brain-scoped) gets Pi's rows from the
same hub (`sessionLiveRows`). Brain's host is a hidden Session and gets the
extension in its live-only form (`pi-extension-live.js`): reply text only, no
lifecycle, no control, no binding. Pi's thinking is not sent. A Pi started
before the daemon update has no such extension until Pi is started again.

Codex's replies come from the app-server Mewla starts beside each plain
`codex [flags]` it launches and each Codex it starts again in its thread
(Brain's host resuming, an agent relaunch; `codex --remote` against
`codex app-server --listen unix://…`). The daemon's follower of that server
(`cmd/mewla/codex_events.go`, a second client attached with `thread/resume`)
hands each notification to `codex.Replies`. A message is its thread, turn
and item ids together, and every event is placed by all three: `item/started`
of an `agentMessage` of the Session's own thread opens a `livetext.Stream`
under the Session, each `item/agentMessage/delta` of the same thread, turn and
item adds its text, and that message's `item/completed` completes it. An event
missing any of the three ids, or of a turn that already ended or another
thread, is not read (the message then shows only as its final row); an
`error` or `turn/completed` ends only its own turn's messages, so a late event
of an earlier turn never drops the current answer, and the same item id in
another turn is another message. What is known of turns is the Session's
current thread's: when it changes (the mapper's thread, which a subagent's or
a title's thread does not change), the old thread's messages go, finished ones
included, and a turn of the new thread is named by its own prompt and ended by
its own end, whatever ids the old one used. Only a turn that can still be
running shows: once the running turn is known (`turn/started`, or the attach
naming the turn `inProgress`), a late start of any other turn is not read, and
a turn the attach reports completed, interrupted, failed or without a status
stays over. An attach that answers after a newer `turn/started` leaves that
turn the running one. An attach of a thread the Worker has since left (it
answers after the next `thread/started`) binds, names and sets nothing: the
current thread is attached then (also when its turn was seen meanwhile: it
went active while that attach was out), and going back to the left thread
attaches it afresh. Codex passes the provider's message id through to its rollout
unchanged (two turns can carry one id if the provider repeats it), so a reply
is named by its turn and item together: the key is `codex:<turn id>/<item
id>:1` live (`codexadapter.MessageKey`) and in the rollout's row
(`work.CodexStreamKey`). The reader takes a row's turn from the
`item_completed` record Codex writes beside each agent message, or else from
the turn's `task_started`/`turn_context` record; it shows a response item read
again within its turn once. Both records name the turn whatever part of the
rollout is read (a long one is read from its last 4 MiB), so a row keeps its
key when the read moves on, and two finished replies with one id keep a row
each. A row whose turn the read cannot name (no `item_completed`, its turn's
start before the read) has no key, and the live text of its item is held back.
A reply that ended before the first row the read shows is not shown live
again: its final row is behind the read. Only agent messages are read: reasoning, command output, plans,
tool arguments and another thread's (a subagent's) messages are not, and a
message whose `item/started` came before the follower attached is not read at
all (no text missing its beginning; its final row lands as before). A message
shows only in a turn whose prompt (the turn's `userMessage` item, or, for a
turn that began before the attach, the turn in the thread `thread/resume`
returned) is known and is not a private Host prompt (`work.IsPrivateHostPrompt`,
the turns `SuppressPrivateHostTurns` keeps out of Chat: Brain's activation,
bootstrap, handoff); until the prompt is known its text waits in the follower,
shown to no one. A Brain thread that is not the current one shows no live row. The
agentMessage item id is the id of the `response_item` Codex writes to its
rollout, and the app-server's turn id is the rollout's, so the final row takes
the partial's place. A message
Codex abandons is never in its rollout, so its row goes at once
(`Stream.Discard`): a Stop (`turn/completed` interrupted), an `error` (Codex
retries the request as a new message, or fails the turn), a next message
starting, the follower's connection ending. A finished reply whose rollout row
has no item id (a provider that sends none) yields to the keyless row with its
text. A Codex not started by Mewla (typed into a shell) has no app-server to
follow: its chat shows each reply when Codex writes it to its rollout; a Codex
started from Mewla (New session, or Brain) has the app-server. A Session
created with a subcommand as its command (`codex resume <id>`) has none either:
it shows each reply as its final row.

What goes first on a slow link: a connection starts with `brain_snapshot`
(an app opens on Brain), then the Session list. Work, Calendar and pictures
(`work_item*`, `calendar_item*`, `codex_asset`) wait in a bulk lane while
anything else is queued, in order among themselves, until 256 KiB of other
messages went out past a waiting one. The Work and Calendar snapshots also
wait for the connection's first `codex_conversation_snapshot` (at most 1.5 s),
so the thread an app opens is not behind 300 KB of them. Each client socket
sets TCP_NOTSENT_LOWAT (16 KiB) where the platform has it, so the backlog
stays in that queue, where this order applies, instead of megabytes of it in
the kernel. A `codex_asset` with `max_edge: N` answers the picture scaled down
to N pixels on its long side and re-encoded (JPEG when opaque, else PNG) when
that is smaller; GIFs stay as they are. The apps ask 1600 for a thread's row
and the original for the full-size viewer.

A client that offers the subprotocol `mewla.sessions.tailless` beside its auth
subprotocol (the NSH apps since v0.4.3, which never show a Session's terminal
tail) gets `worker_session_list` and every `worker_session_*` change without
`last_output_lines`, in the same seq as everyone else. A running Session's tail
was most of each update (8-16 KB of terminal text every 10 s per Session). A
client that does not offer it gets the tail as before.

A message of 64 KiB or more on the wire (after frame deflate) is announced
first by `{"type":"frame_coming","bytes":N}`, its size on the wire. The apps
count a socket that carried no message for 25 s as dead and see nothing of a
message until all of it is in; told the size, they allow for it at 8 KB/s on
top of the 25 s, until the next message arrives (a full-size picture of 3 MB
takes about a minute at 60 KB/s). A client that does not know the type
ignores it.

The NSH host hands the app's JS the WebSocket messages that came in together
in one call (9 to 36 in a row, measured). The app hands each turn's messages
to its state on the next tick inside one `batch`, so what reads them (the
tray, the Session list) is worked out once a turn, not once a message. A
message of 32 KiB or more (a thread's snapshot or page, the Session list, the
Work items) is a batch of its own on a tick of its own: NSH gives each call
into JS 2 s, and an open's messages in one call passed it on a phone. A batch
of small messages weighs at most 256 KiB.

NSH measures those 2 s on a clock that keeps running while the system keeps
the app frozen in the background, so a call caught by a freeze is cut off on
thaw. Out of sight the app therefore handles only what has to work there: the
first answer to a request it sent (a message's send, a notification's answer),
the live notification and widgets (`live_state`), and on a connection the
outbox and push registration. Every other message waits, a big one unparsed,
and is handed over in order once the app is back in front. Past 8 MiB of
waiting messages (some 8 minutes of a busy computer) they are let go, and back
in front the app connects again for current snapshots. A crash report the app
makes says whether it was in front and for how long (or how long since), and
so does the one-line summary the computer logs (`app_crash`).

Connect snapshots stay small as history grows: `calendar_items_snapshot`,
`calendar_item_changed` and Calendar mutation replies omit run history
(`get_calendar_item` returns it), `brain_snapshot` carries no scheduled-result
bodies (they reach Brain through its thread conversation), and
`work_items_snapshot` lists only calendar Work that is unfinished, linked from
a Calendar item or tied to a live Session, each with its full body. Terminal output for a client waits
for room in that client's queue instead, so a busy terminal slows to the
client's pace. The watcher publishes events through an ordered overflow queue
and never blocks on its consumer.

The MVP does not add application-level resume to protocols that do not already
have it:

- WebSocket reconnect re-authenticates and the app refreshes canonical current
  server snapshots. The app's connection (`client/core/transport.ts`) arms its
  next step (an attempt's 30 s deadline, the retry) before any screen hears of
  a change, so a screen update that NSH cuts off at 2 s cannot strand it. Back
  in the foreground, a socket that has been silent longer than the daemon keeps
  a silent client (60 s) is replaced at once, and one quiet since before the
  app went away answers a `link_ping` within 2 s or is replaced. Android 15
  blocks a background app's network a few seconds after it leaves the front
  (netpolicy `blocked=APP_BACKGROUND`): the socket ends then (`Software caused
  connection abort`), and a dial made while away hangs until its 30 s deadline.
  So back in front, an attempt begun while away (or in flight through 3 s or
  more away) is given up and made again at once, on a fresh choice of path (`pathsAfresh`: a direct path that failed
  while away is tried again, and a path choice begun then is not waited on).
  On the lane phone (12-10), 60 s away and back took 13.0 s to a connection
  before, and under 1 s after. A daemon that restarts (in place onto a new
  build, an update's handover) closes each phone with 1012 (Service Restart)
  first; the app then dials every 500 ms while in front, each time on a fresh
  choice of path, for up to 2 min, instead of on its 1/2/4/5 s backoff.
  Offline is shown throughout as before.
- The Session list is a sequenced feed. The daemon sends the full
  `worker_session_list` once per connection, stamped with the `seq` it is
  current as of, and every later `worker_session_created`, `_updated` or
  `_archived` carries the next `seq`. The app applies a change only when its
  `seq` is one past the last, drops duplicates, and on a gap asks once for a
  fresh list (`list_worker_sessions`); there is no periodic full list. Every
  10 s the daemon sends a `worker_session_heartbeat` with the current `seq`
  and no Session: it keeps an idle socket from being judged silent, and a
  `seq` ahead of the app's last means a change was lost, which asks for a
  fresh list. A change that is only a Session's terminal output (its
  `last_output_lines`, which the apps since v0.4.0 do not show) is sent at most
  once every 10 s per Session, newest last; state and metadata changes are
  never held. A daemon check once a minute publishes, as ordinary sequenced changes, any
  Session whose derived fields (capabilities, executor, provider) moved
  without a watcher event. Absence from a list is never proof of anything:
  `kill_worker` is answered with `worker_killed` (or `error`), which is what a
  terminate waits for. The app and daemon change this together; an app that
  predates it must update.
- HTTP Range lets Session File Preview resume/read bounded byte ranges. The app
  spends a fresh ordinary nonce once on `/session-file-capability`, then native
  GET/HEAD/Range and retry use a two-minute daemon-signed capability bound to
  device, live Session/process/start, path, generation, and HTTP method.
  Video and audio stream through the same route: the daemon names them
  `video`/`audio` only when the extension and the container signature agree,
  serves `http.ServeContent` Range responses straight from the open file (never
  reading it whole) under a 2 GiB media bound (images and PDFs keep 50 MiB),
  and the player signs a fresh capability for the same generation when a seek
  after the two minutes is refused, resuming where it was.
- Upload retry restarts the request; the server does not claim resumable upload.
- Terminal latency comes from an independent stream, not priority scheduling in
  a custom multiplexor.

## Pairing versions

### Pairing V1 — preserved

`mewla pair` without Relay, or `mewla pair <address>`, emits the compact binary V1
payload for the chosen address (never loopback when chosen automatically). It includes
the full phone-reachable `/ws` URL, daemon public key, and one-time enrollment
token. HTTP(S) is normalized to WS(S); the app derives the other root routes.
This is the contract for LAN, Tailscale, Cloudflare Tunnel, and reverse proxies.

### Pairing V2 — Mewla Relay

When `relay.json` exists, `mewla pair` with no address requests a short-lived
relay admission and emits a JSON V2 payload inside URL-safe base64. It includes:

- daemon ID and public key
- one-time daemon enrollment token and expiration
- stable unenumerable route ID
- relay candidate names, one admission URL, and stable URLs
- Relay transport SPKI SHA-256 pin
- daemon Ed25519 signature over every field above

The app verifies this binding before opening the pinned transport. For the
admission URL it starts only the loopback listener; it does not open a remote
TLS preflight. The actual `POST /pair` creates the first admission-bearing
stream. After enrollment it stores stable relay candidates on the same
`StoredServer`. Re-importing Relay for the same daemon updates/reuses that server
record instead of creating a region-specific duplicate.

### A plain LAN or Tailscale address

`mewla --lan` (or `-addr <Tailscale IP>`) serves plain HTTP and TLS 1.3 on one
port: the listener reads a connection's first byte (`tls_listener.go`), and TLS
is answered with the same transport key as through the relay. An app that knows
that key's SHA-256 reaches the address only through its pinned tunnel, with
`pin:` device headers, and never in plain again: whoever is in between could
otherwise ask for that (`client/core/link/addressPin.ts`). The pairing stays
paired by address (`transportKind: "manual"`, now with a `transportPin`). It
learns the key

- from the pairing code: `s=` beside the payload, on addresses this computer
  found on itself and listens on, never on a proxy's. `POST /pair` then goes
  through the tunnel too. Older apps pass over it.
- from the address itself, on Android, before anything else goes there. The host
  looks at the key whoever answers TLS shows (`link.peek`); it is no one's until
  the app has asked `/auth-check` through a tunnel pinned to it, with a header
  bound to it. The daemon takes such a header only when the key is its own, and
  signs the app's challenge (since 0.4.27), so a host in the middle can neither
  answer nor hand it on. A pairing from before, or with a daemon that has not
  updated, is encrypted from its first connection on.
- over a connection it has: the `transport_key` message, signed with the daemon
  key (`TransportKeyBindingPayload`), or an older daemon's signed `link_route`,
  which names the same key. The app keeps it only once a tunnel pinned to it
  reached that address, so an address behind a plain proxy goes on as it was,
  and the open connection moves onto the tunnel make-before-break.

Phone use, the phone's data and Android's widgets pin the same key on sockets of
their own; iOS widgets show what the app and pushes bring, as on the relay. A
browser cannot pin a key; the web UI is not served at these addresses anyway.

## Request authentication and revocation

After enrollment, HTTP and WebSocket operations keep the current `Device`
signature contract. Signatures bind daemon ID, device ID, purpose, timestamp,
and nonce. `/auth-check` and the following `/ws` probe are distinct requests
and therefore each build a fresh timestamp, nonce, and signature. Session File
capability issuance also spends one fresh ordinary nonce; the resulting
short-lived GET/HEAD signatures are deliberately repeatable for native Range
recovery and are rejected after expiry, device revocation, or any bound-field
change. Current purposes cover connection, probe, upload, Session File, and
device administration. Daemon response assertions still prove the paired
daemon on Pair, Health, and probes.

`mewla devices list` and `mewla devices revoke -id <device-id>` provide the minimum
host owner for revocation. When the daemon is running, revoke goes through its
mode-0600 local control socket so an in-flight authorization update cannot
resurrect a stale key; offline revoke updates the same state directly.
Authenticated `GET /devices` and `DELETE /devices` provide the network protocol
owner. Revocation removes the key from `trusted-devices.json`; subsequent signed
requests fail immediately.

## Relay selection and failure

The daemon tries configured candidates, measures completed control TLS plus
registration RTT, deterministically selects lowest RTT (name/address breaks a
tie), closes unused registrations, and keeps one primary control connection.
On loss it performs deterministic bounded exponential reconnect and remeasures.
A route conflict is explicit and never silently replaces an existing daemon.

The app probes all stable candidates through the same native pin owner, chooses
the lowest successful RTT deterministically, and caches that selection briefly.
If the connector has failed over to another configured relay, the next mobile
selection reaches the new route. Manual candidates are not silently mixed into
Relay failover; the user selects a self-managed record/path explicitly.

A working connection is never closed to move it onto a better path; it moves
make-before-break instead (`client/core/transport.ts`). Each new connection
races the computer's announced direct addresses (LAN, Tailscale) against the
relay and takes a direct one that proves it is the paired daemon. While a
connection is open, every caller (HTTP requests, viewers) uses its path as it
is, without re-measuring it under the connection
(`client/core/link/pinnedTransport.ts`). A connection on the relay checks a
direct address beside it every 15 s (up to 5 min apart while none answers,
from the first check again after a network change). After three checks in a
row it opens a second socket there, signed in like any other. Once that socket
is open the Transport moves onto it in one step. The state stays "connected"
and nothing hears "disconnected". What waits to go out goes on the new socket.
The old socket hands over only the answers to requests asked on it, then
closes with a normal close (after 30 s at most). The computer sends its
snapshots to the new socket as to any new one. What it keeps per socket (a
followed chat, an open terminal, the Session on screen, the app's state) is
told again on the `moved` frame. A move whose socket does not open within 10 s
costs only that socket and backs off (1 min, doubling to 10 min), as does a
direct socket that dies within 2 min of a move; only one that held longer
starts the backoff over, so a path that keeps dying is moved onto ever more
rarely. Losing the direct path later is
an ordinary, visible reconnect. Each move is one `client_diagnostic` line
(`event=link_move`: from, to, time on the old path, answers owed). Before,
closing a working relay socket as soon as a direct address answered (checked
every 20 s), then falling back when the direct socket died, closed some 18
healthy sockets a day on the owner's phone (11-13 to 11-16), each followed by a
reconnect.

The Android and iOS hosts report the phone's network changes (`link.network
{online}`, from the default network callback and `NWPathMonitor`). A reconnect
waiting out its backoff goes at once when a network is back, and a live socket
answers a `link_ping` within 5 s or is replaced, instead of after 25 s of
silence. Each new connection reports how the previous one ended in one
`client_diagnostic` line (`event=link_drop`: why, path, age, time down,
attempts, network changes, and, when they apply, `away_for` (how long the app had
been out of sight), `error` (the socket's own error text from NSH) and
`last_error` (the last failed attempt's)), so the daemon log says which drops
were the network's, the app's or the connection's own. Before 11-19 an error
ended as a bare `why=error`, which could not tell a reset from a socket the app
itself let go.

Phone use's link (`/phone/device`) lives in the Android host's foreground
service. On Mewla Relay it opens its own pinned TLS 1.3 to the computer's
addresses (the direct ones it announced, then the relay; same pin and server
name as the app's tunnels) and keeps that socket through anything the app's own
connection does. Before 11-19 it rode the app's loopback tunnel: every app
reconnect stopped that tunnel and closed Phone use with it (each Phone use
`1006` on 11-19 landed in the same second as an app drop), every relay→LAN move
re-pointed it (a `1000` close and a reconnect), and after a reboot the saved
loopback port pointed at nothing until the app was opened.

Route presence is in memory. A relay restart deliberately disconnects routes;
connectors re-register. A single-region MVP therefore runs one relay process
(or one active replica). Horizontal scale requires a later minimal route-owner
directory or deterministic connection sharding so a client reaches the same
process as its connector. This repository does not pretend that a load
balancer alone solves that state placement.

## Region model

The shipped unit is region-neutral. Each candidate declares:

- connector control address and certificate name
- client wildcard domain and port
- stable operator name

A production operator can place one active relay in each selected region and
use GeoDNS/Anycast only to steer a region-specific hostname to that region.
The candidate hostname remains explicit in Pairing V2, so failover does not
depend on hidden DNS substitution. Health checks use `/healthz`; traffic
readiness uses `/readyz`. Connector registrations are not a readiness
requirement because an empty relay must still accept new routes.

Initial service objectives to validate before any production claim:

- relay process availability: 99.9% monthly per region
- successful registered-route connection setup: p95 ≤ 1 s in-region, p99 ≤ 3 s
- relay-added steady-state Terminal RTT: p95 ≤ 25 ms within the selected region
  (measured against a direct baseline)
- reconnect after process restart: p95 ≤ 10 s, p99 ≤ 35 s
- wrong pin, expired/replayed admission, and unknown route acceptance: zero
- metadata/content leakage in relay logs and metrics: zero

These are acceptance targets, not claims that a production network exists.

## Protocol choices intentionally deferred

| Candidate             | MVP decision                                                                          |
| --------------------- | ------------------------------------------------------------------------------------- |
| WebSocket over TLS    | Keep as the inner real-time application protocol                                      |
| HTTP/2 CONNECT        | Not needed; mobile and daemon already share a full HTTP/WSS origin                    |
| HTTP/3 / WebTransport | Prototype later only if cellular loss/hand-off data proves benefit                    |
| custom QUIC mux       | Not in MVP; would duplicate congestion, resume, and mobile work                       |
| WireGuard / DERP      | Not selected; would turn Mewla Relay into a device VPN/overlay and expand platform/ACL scope |
| ICE / STUN / TURN     | Future direct-path optimization only; NAT traversal must not block relay MVP          |
| P2P hole punching     | Explicitly out of scope for this slice                                                |

## Storage

Daemon state adds:

- `<state>/relay.json` — optional operator connector configuration; may name an
  environment variable instead of embedding its token
- `<state>/link-identity.json` — stable random route and Relay Ed25519 transport
  private key, mode `0600`

Existing identity, pairing token, trusted-device, upload, Work, Brain, Calendar,
and agent state remain owned by the daemon. The relay has no database and
persists none of them.

The app keeps its Ed25519 device seed in secure storage. The app's key-value
storage (`client/core/servers.ts`) keeps one
server record with daemon trust plus optional Relay route, SPKI pin, and
transport candidates.

## Capacity and cost drivers

Relay capacity is dominated by concurrent TCP/TLS sockets, file-transfer
egress, kernel buffers, and encryption for the outer connector TLS. Inner
encryption happens on phone and daemon. Metadata metrics expose only aggregate
active routes/streams, accepted/rejected connection counts, and total forwarded
bytes. Route IDs, SNI, daemon IDs, filenames, paths, request headers, tokens,
and content must never be metric labels or logs.

The current daemon upload policy is **2 GiB per file**, **8 GiB aggregate
stored uploads**, and seven-day retention. Tests use bounded readers and small
fixtures; no multi-GiB artifact belongs in the repository.
