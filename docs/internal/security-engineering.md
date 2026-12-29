# Security engineering notes

Transport, relay, mobile-bridge and device-administration details behind
[Security and privacy](../security-and-privacy.md). Mewla Relay is optional.
Mewla operates one hosted relay for remote access (`mewla login`); see
[Mewla Relay operations](mewla-relay.md).

## Trust model with Mewla Relay

Mewla's normal self-managed path separates daemon identity and device
authorization from reachability. Optional Mewla Relay adds a distinct transport
identity. Across all configured paths, the boundaries are:

1. **Reachability** — Mewla Relay, LAN, Tailnet, tunnel, or reverse proxy.
2. **Daemon identity** — persistent Ed25519 key under the daemon state directory.
3. **Relay transport identity** — separate Ed25519 TLS key and X.509 certificate,
   whose SPKI pin is signed by the daemon identity in Pairing V2.
4. **Device authorization** — enrolled phone Ed25519 keys and purpose-bound
   `Device` request signatures.

The relay is not an application trust anchor. In hosted mode the phone opens
TLS 1.3 through the relay and verifies the Pairing V2 SPKI pin; only the daemon
possesses that inner TLS key. The relay terminates a separate outer connector
TLS session but sees only encrypted inner records.

A client that asks for the computer's own hosted hostname and verifies its WebPKI
certificate (a phone saved with a direct address, a browser) may also use TLS 1.2
with ECDHE AEAD suites only (`remote.ServerTLSConfig`). An iPhone's
WebSocket stack (CFStream/Secure Transport) cannot speak TLS 1.3 and failed with -9836
against a TLS 1.3-only computer. Any other server name, which is what pinned
phones and relays use, stays TLS 1.3 only.

An enrolled device that can control a live Terminal is trusted with the host
authority already exposed by that Session. Session File Preview is read-only
and bounded, but it is not a workspace sandbox: absolute paths and symlinks
resolve on the daemon host. Pair only devices you trust with Terminal access.

## Pairing and replay boundaries

- V1 manual pairing and V2 Relay pairing both use the existing one-time daemon
  enrollment token (15-minute default).
- V2 adds a random, short-lived relay admission alias. Relay routing reserves
  it for one stream, but only the Connector's daemon-signed confirmation of an
  actual `POST /pair` atomically consumes it. Empty TLS preflights and wrong
  paths release the reservation; expiry, replay, route, daemon, and stream
  binding remain enforced.
- V2 signs daemon ID/key, route, transport pin, all relay candidates,
  admission, enrollment token, and expiry with the daemon identity.
- Connector control requests use short timestamps, random nonces, an
  operator-provisioned service-admission token, and a daemon signature.
- Relay stream attachment tickets are random, short-lived, and single-use.
- Normal requests bind device, daemon, purpose, timestamp, and nonce.

The connector token is not a user password and is not sufficient to decrypt,
pair with, or impersonate a daemon. Keep it secret because it controls who may
consume relay route capacity.

## Relay-visible metadata

The MVP relay necessarily observes:

- connection source/destination IP and port
- connection timing, duration, direction, and byte counts
- aggregate active route/stream counts
- TLS ClientHello routing SNI (an unguessable route/admission label)
- daemon identity and route during authenticated connector registration
- selected protocol version and error class

It must not log or expose as metric labels:

- Pairing/enrollment tokens, connector tokens, stream tickets, or private keys
- Terminal, Chat, Brain, Calendar, Work, or agent messages
- HTTP methods, paths, query strings, headers, device signatures, or cookies
- filenames, host paths, MIME types, file bodies, upload names, or Range values
- daemon IDs, route IDs, admission aliases, SNI values, or device IDs

The shipped operator endpoints expose aggregate metadata only:
`/healthz`, `/readyz`, and `/metrics`.

## Bounds and abuse resistance

The relay enforces:

- bounded client and connector handshake concurrency
- bounded total streams and streams per route
- 64 KiB maximum routing ClientHello and 64 KiB maximum control frame
- TLS/auth, connector attach, and bidirectional idle deadlines
- fixed 32 KiB copy buffers and TCP backpressure
- one-time admissions/nonces/tickets and explicit route conflict rejection
- graceful listener shutdown and connector re-registration after restart

### TURN for Screen

The relay may also issue TURN credentials (`turn_request`, a signed request
from a registered computer) for Screen's video, served by a TURN process that
shares a secret file. The media is DTLS-SRTP between device and computer, with
both certificates bound to the paired keys over the signed socket, so TURN
sees only encrypted packets, their addresses and sizes. Because any signed-in
computer can ask, a credential is held to UDP allocations only, to public peers
or another allocation on the relay (never the relay host's own ports, private
or shared networks, or metadata), to a few allocations per credential and per
computer, and to a bit rate per allocation and in all; TCP and TLS connections
to it are capped and closed when idle. Credentials reach the viewer in the
signed offer, so on `mewla --lan` they cross the LAN in cleartext with an app
that does not know the computer's transport key yet (an older one).
`TestTURNOneCredentialReachesLittle` holds these limits. Deploying it is in
[Mewla Relay operations](mewla-relay.md).

The hosted TURN process never holds a DNS credential. Its `turns:`
certificate is renewed by DNS-01 (`daemon/acmecert`) in a separate process
(`turncert`) that holds the account service's Cloudflare token, which can edit
every record of the `mewla.ai` zone, and opens no listener and publishes no
port. TURN mounts only the certificate directory, read only (not the ACME
account key), and reloads it. A bug in TURN's STUN, TURN or TLS parsing can
therefore cost the relay's TURN key and the `turns:` certificate's key, not
the zone: with the token an attacker could re-point `connect.mewla.ai` and
`*.m.mewla.ai` and obtain certificates for them (phones pin each computer's
key and would not be exposed; browsers would). The token still sits in the
account service, which is reachable through the relay's SNI route.

The daemon independently enforces device authorization and route-specific size
limits. A public Relay operator still needs network DDoS controls, egress alerts,
per-admission rate policy, token rotation, and regional capacity alarms before
claiming production readiness. The MVP intentionally does not implement user
accounts, billing, or a global abuse database.

`0600`, never commit it, and never publish a pairing link.

## Mobile storage and pinned loopback bridge

The device Ed25519 seed is held in platform secure storage. Server identity,
transport candidates, route, and public SPKI pin are app metadata. The web UI
has no keychain and keeps the seed in the origin's local storage.

For Relay, the shared TypeScript owner asks the Android/iOS native module for a
loopback-only local L4 bridge. That bridge opens TLS 1.3 to the selected relay
hostname, sets SNI, verifies SHA-256 of the daemon certificate SPKI in constant
time, and streams bytes with bounded buffers/backpressure. The same bridge is
used by WSS, Pair/Probe HTTP, native streaming upload, and Session File/Range.
It is not a WebSocket-only pin. Pairing starts the bridge in on-demand mode so
creating the local listener cannot spend a one-time admission. Every
post-pairing HTTP/WSS owner accepts the canonical `StoredServer`, not a bare
Relay URL; missing route, pin, or candidate availability fails closed with a
Mewla Relay setup/offline error. Manual V1/self-managed servers continue to return
their original endpoint.

Native image/PDF loaders may issue HEAD, Range, and automatic retries. Mewla does
not place a replay-protected ordinary `Device` nonce in that reusable
resource URL. A fresh signed POST to `/session-file-capability` instead returns
separate two-minute GET and HEAD daemon signatures. Each signature is bound to
daemon, enrolled device, live Session/process/start, exact path, inspected file
generation, method, and expiry. Range may repeat within that exact file and
method scope; changed fields, expiry, or device revocation fail with 401.
