# Mewla Relay operations

This runbook describes a single-region MVP. Mewla operates one hosted relay
and account service for remote access (`connect.mewla.ai`, computers under
`*.m.mewla.ai`), deployed from this repository with Kamal; see
[Hosted remote access](#hosted-remote-access). There is no global SLO or
backbone. Self-hosted Relay examples stay inert until an operator supplies
configuration, credentials, certificates and DNS.

The relay runs in two modes, and one relay may accept both:

- **Hosted remote access** (`mewla login`): the account service
  (`cmd/mewla-account`) signs a short-lived route grant per machine; the relay
  verifies it with `-grant-public-key-file`. See
  [Hosted remote access](#hosted-remote-access).
- **Self-hosted**: daemons share one connector token
  (`MEWLA_LINK_CONNECTOR_TOKEN`) and a `relay.json`, described below.

## Ports and prerequisites

The relay has three listeners:

| Listener                   |          Default | Exposure                                    |
| -------------------------- | ---------------: | ------------------------------------------- |
| opaque mobile L4           |           `:443` | public TCP; wildcard client DNS points here |
| connector control/data TLS |          `:8443` | reachable from daemon hosts                 |
| operator health/metrics    | `127.0.0.1:8080` | private monitoring only                     |

The control listener needs a normal CA-valid TLS certificate/key. Each client
candidate needs a wildcard DNS record such as `*.us1.link.example` reaching the
raw L4 listener. The wildcard name is routing only: the certificate inside that
connection is daemon-generated and Pairing V2 pinned, not a relay wildcard
certificate.

Generate a high-entropy operator connector token using your normal secret
manager. Do not put it in source control, shell history, images, logs, pairing
links, or mobile config.

## Build and run

From the repository root:

```bash
docker build -f daemon/Dockerfile.relay -t mewla-relay:local .
```

Direct binary:

```bash
cd daemon
go build -o ../bin/mewla-relay ./cmd/mewla-relay

MEWLA_LINK_CONNECTOR_TOKEN='from-your-secret-manager' \
../bin/mewla-relay \
  -client-addr=:443 \
  -control-addr=:8443 \
  -operator-addr=127.0.0.1:8080 \
  -tls-cert=/secure/path/control.crt \
  -tls-key=/secure/path/control.key
```

The image runs as non-root, so map public TCP `443` to an unprivileged
container port (the hosted deployment uses `9443`). The direct binary defaults
to `:443`, so a bare-host operator should either set `-client-addr` behind a
load balancer or grant only the platform's narrow low-port binding capability.
Keep the control certificate and key out of the repository; mount them from a
secret manager.

## Daemon configuration

Create `<state-dir>/relay.json` (default `~/.mewla/relay.json`) with mode `0600`:

```json
{
  "version": 1,
  "connector_token_env": "MEWLA_LINK_CONNECTOR_TOKEN",
  "max_streams": 32,
  "relays": [
    {
      "name": "us-east",
      "control_address": "control.us-east.link.example:8443",
      "control_server_name": "control.us-east.link.example",
      "client_domain": "us-east.link.example",
      "client_port": 443
    },
    {
      "name": "eu-west",
      "control_address": "control.eu-west.link.example:8443",
      "control_server_name": "control.eu-west.link.example",
      "client_domain": "eu-west.link.example",
      "client_port": 443
    }
  ]
}
```

For a private/local CA, set `control_ca_file`; relative paths resolve against
the config directory. `connector_token` is supported for constrained local
testing, but `connector_token_env` is preferred. The two are mutually
exclusive.

Start the daemon with that environment:

```bash
MEWLA_LINK_CONNECTOR_TOKEN='from-your-secret-manager' mewla
```

An explicit config elsewhere uses `mewla -relay-config /path/relay.json` (also
`mewla pair -relay-config …`; the earlier `-link-config` still works, so a
daemon restarted by `mewla update` with its original arguments starts). A `link.json` from an earlier version in the state directory
is renamed to `relay.json` once, when `mewla` starts. The
daemon continues listening on loopback and opens only outbound Relay sockets.
After it connects:

```bash
MEWLA_LINK_CONNECTOR_TOKEN='from-your-secret-manager' mewla pair
```

If Relay is not configured, `mewla pair` uses the best address in
`mewla address list` (or `mewla pair <address>`); it remains Pairing V1.

## Health, readiness, and metrics

```bash
mewla-relay -check=http://127.0.0.1:8080/healthz
curl -fsS http://127.0.0.1:8080/readyz
curl -fsS http://127.0.0.1:8080/metrics
```

Only these aggregate series are exported:

- active routes
- active streams
- accepted streams total
- rejected connections total
- forwarded bytes total

Never add route/SNI/daemon/device/path/token/filename labels. Alert on
readiness failure, restart loop, sustained rejection growth, connection
capacity, file-egress growth, and connector reconnect SLO.

## Limits and cost model

Important flags:

- `-max-clients`
- `-max-clients-per-route`
- `-max-clients-per-route-ip` (default half of the route cap: one source IP
  never holds every slot of a computer, even with streams the daemon already
  closed but the client keeps half-open)
- `-max-client-handshakes`
- `-max-connector-handshakes`
- `-handshake-timeout`
- `-attach-timeout`
- `-idle-timeout` (fires only when neither stream direction makes progress;
  one-way transfers remain active and half-closed requests may drain responses)
- the computer closing its side ends the stream within a fixed 10 seconds if
  the client does not answer with its own close (a phone that lost its network
  never does), so a vanished client does not hold one of its address's
  `clients_per_route_ip` slots for the idle timeout. A client that half-closes
  its request first still drains the response.

A `capacity_rejected` line for a per-computer limit (`clients_per_route`,
`clients_per_route_ip`, `admissions_per_route`) carries `route=<tag>`, the same
hash tag as `route_registered`, never the route ID. Compare it with the tag of
the computer in question (the first 8 hex characters of the SHA-256 of its
lower-case route ID).

Cost is principally public egress bytes, concurrent client + connector sockets,
kernel memory, TLS CPU, and regional load-balancer/DDoS service. Large file
traffic can dominate cost: the daemon permits 2 GiB per upload, 8 GiB aggregate
retained storage, and seven-day retention. Relay copies are streaming and do
not store the body.

## Local black-box E2E

The automated test starts real TCP listeners, relay, connector, daemon-side
inner TLS, and full-origin handler:

```bash
cd daemon
go test -run TestOpaqueRelayConnectorHealthAndAdmissionReplay -v ./link
```

It proves:

- empty TLS preflight and a wrong HTTP path do not consume admission
- the actual `POST /pair` atomically consumes admission and replay fails
- wrong SPKI pin fails
- `/pair`, `/auth-check`, `/health`, `/upload`,
  `/session-file-capability`, `/session-file` Range, and `/ws` traverse opaque
  relay streams
- a blocked upload does not prevent a Terminal-like WebSocket round trip
- relay metrics contain aggregate metadata, not the payload sentinel

Security/unit coverage also includes expired/replayed connector auth, wrong
daemon binding, stream-ticket replay, unknown/expired route admissions,
slowloris deadline, and over-concurrency rejection:

```bash
cd daemon
go test ./relay ./link ./auth ./server
go test -race ./relay ./link
```

No multi-GiB fixtures are created.

## Single-region rollout and rollback

Rollout order:

1. Run one relay process in one region.
2. Validate health/readiness, metadata-only metrics, admission, pair, probe,
   WSS/Terminal, upload, and Range.
3. Distribute `relay.json` only to opt-in daemon hosts.
4. Keep explicit V1/LAN/Tailscale/Cloudflare paths unchanged.
5. Add a second region as a Pairing V2 candidate only after connector/mobile
   failover testing.

Upgrade one active single-region process with drain time. SIGTERM stops new
listeners, cancels active forwarding, and causes connectors to re-register.
The reconnect target is p95 ≤10 seconds and p99 ≤35 seconds, but that is an
acceptance target, not a deployed SLO claim.

The atomic pairing-admission commit is control protocol/ALPN version 2. Relay
and Connector deliberately reject a mixed v1/v2 control connection instead of
silently losing replay protection. Upgrade the single-region Relay and opted-in
daemons in the same maintenance window; self-managed transports do not depend
on that window.

Rollback:

1. Remove/rename `relay.json` and restart the daemon in the operator's normal
   maintenance window, or launch without `-relay-config`.
2. Existing self-managed server records and Pairing V1 links continue working.
3. Stop the relay after connectors drain.
4. Do not delete daemon identity, trusted-device, or Relay identity state merely
   to roll back transport. Preserving the Relay identity avoids needless pin
   rotation if Relay is re-enabled.

## Multi-region boundary

MVP route presence is process memory. One active process per region is the
honest deployment. Candidate failover works across separately named regions;
it does not make multiple replicas behind one uncoordinated load balancer safe.
A later route-owner directory or deterministic shard is required before
horizontal scale.

GeoDNS/Anycast may steer a region hostname to its regional process, with
`/healthz` and `/readyz` as probes. Keep each candidate hostname explicit in
Pairing V2. Do not build a custom backbone, SD-WAN, or P2P/NAT traversal layer
for this MVP.

## Asia region (Hong Kong)

Why: a phone and Mac in China reach the one relay in Quebec through two
trans-Pacific hops, so even a 3 KB Screen update takes 650 to 1000 ms to be
acknowledged (measured from the Mac's session logs). A relay in Hong Kong,
Tokyo or Singapore should bring that to roughly 100 to 200 ms; pick the region
by measuring (below), not by assumption.

**A second `-relay` alone breaks Asian users.** The daemon (`selectRelay`)
registers on only the relay with the lowest round trip from the computer, but a
phone dials `<label>.m.mewla.ai`, which the wildcard record sends to Quebec. The
route and the name have to agree. Per-region hostnames with a certificate per
region were rejected (a certificate per computer against the Let's Encrypt
budget, a new `ServerTLSConfig`, a re-pair for every phone). Built instead:

1. **The daemon says which relay it is on.** After each connection to a relay
   the daemon sends a signed `PUT /v1/machine/relay {relay}` (retried until the
   service accepts it, superseded by a newer connection; `remote/runtime.go`).
   It sends this only when the service offered it more than one relay.
2. **The service points the computer's hostname at that relay.** For any relay
   but the first it writes an A record for exactly `<label>.m.mewla.ai`
   (TTL 60) pointing at the relay's address; for the first relay it deletes
   it, so the wildcard covers the name. Browsers and phones paired before there
   were two relays follow without any change. The record moves with a rename
   and is removed on logout and account deletion. Reports are limited to 60 an
   hour per computer (each is a DNS write). Provider calls: `SetA`, `ClearA`
   (Cloudflare: one exact-name record, the wildcard is never touched).
3. **New pairings use the relay's own domain.** Each relay may have its own
   client domain (`client-domain=hk.m.mewla.ai`, with a static wildcard record
   `*.hk.m.mewla.ai` to that relay). Pairing admission aliases and the stable
   address a new phone stores are under it, so a new phone needs no per-computer
   record at all, and admission goes only through the relay the computer is on
   (the others answer "not registered" and are left out of the QR).
4. **The daemon goes back to the nearer relay.** `selectRelay` measures only
   when the computer connects. A relay that could not be measured then (down,
   restarting) is looked at again every 3 minutes (with jitter) while the
   computer is registered elsewhere (`link/relaymove.go`). Once it answers
   clearly nearer (under 70% of the current round trip and at least 20 ms
   less) twice, a minute apart, the computer registers there, reports it (its
   hostname follows), and keeps the old registration 6 minutes so clients
   holding the old address (the wildcard's TTL 300, an exact record's TTL 60)
   are still served. Streams already attached are their own connections and
   finish on their own. A relay that answers healthy and not clearly nearer
   ends the looking, so two relays about as near never trade the computer.
   It never registers twice with the relay it is on: that would replace the
   live route. Logged as `relay moved to a nearer one from=… to=…`. Until
   0.4.70 a computer that fell back stayed there until its next reconnect:
   12-11 23:52 a 15 s Hong Kong restart (adding TURN) left a Mac in Hong Kong
   on Quebec all night, its writes stalling across the Pacific.
5. **Capability gate.** A relay after the first carries `feature=relay-dns` and
   is offered only to daemons that say `X-Mewla-Features: relay-dns`. An older
   daemon that saw two relays would register in Hong Kong and never report it,
   leaving its hostname on Quebec and itself unreachable. The service refuses
   to start with a later relay that has no feature or no IPv4 address, or with
   a feature on the first.

Flags (`mewla-account`), the first `-relay` stays exactly as it is:

```
-relay name=hk,control=hk.connect.mewla.ai:8443,server-name=hk.connect.mewla.ai,ca-file=<hk relay.crt>,ip=<hk public IPv4>,client-domain=hk.m.mewla.ai,feature=relay-dns
-clear-relay-records     # delete every override record, then exit (rollback)
```

Tests: `go test ./account/... ./remote` (the service endpoint, gate, rename and
delete cleanup, rate limit, flags, the Cloudflare calls, the daemon's retry) and
an end-to-end test with two fake relays and the real service
(`remote/relays_e2e_test.go`): the daemon registers on the nearer relay only,
the hostname points at it, a new admission goes through it under its domain,
and when that relay stops the daemon moves to the default relay and the record
is deleted.

Deployed 2026-12-11: Aliyun (aliyun.com) Hong Kong Simple Application Server,
容量型 2 vCPU / 2 GiB, Ubuntu 26.04, `47.242.53.242`, BGP line, no traffic
fee, 200 Mbit/s peak. From China Telecom (Chengdu) at the evening peak:
90 ms and 1.3% loss, against Quebec's 310 ms and 16 to 21% loss. The cheaper
国际型 plans are "BGP (non-China-optimized)": an Aliyun Hong Kong address on
that kind of route leaves China Telecom over its ordinary international
backbone (one hop at 294 ms), so they are no nearer than Quebec. What differs
from the plan below:

- Kamal accepts an accessories-only config only with a role in `servers`
  (`primary_role: relay`, a host, `proxy: false`); nothing is deployed to it.
- The Aliyun image has `admin` as uid 1000, so `ubuntu` is 1001 and the
  accessory runs as `1001:1001`. The deploy user was created through the
  console's 命令助手 (no password login); Docker is Ubuntu's `docker.io`.
- The cloud firewall (console, not the host) allows 22, 80, 443, 8443, ICMP,
  TCP/UDP 3478 and UDP 49160-49671.
- The image is loaded by hand: `ssh <quebec> "docker save
  localhost:5555/daoleno/mewla-link:$V | zstd" | ssh ubuntu@47.242.53.242
  "zstd -d | sudo docker load"`, then the stop / remove_container / boot
  sequence with `-c config/deploy.asia.yml`.
- TURN runs here too (the `turn` accessory, `-turn-only`, UDP and TCP 3478,
  relayed UDP 49160-49671, no TLS, `turn.hk.connect.mewla.ai`, unproxied). It
  shares Quebec's `turn.secret`, so the relay's credentials work on both; the
  relay names this TURN for UDP and TCP and Quebec's `turns:...:443` for
  networks that pass only TLS. Aliyun gives the host only a private address,
  so it listens on 0.0.0.0 and advertises `-turn-public-ip`. From China
  Telecom an allocation takes 164 ms here against 582 ms in Quebec (UDP p50).
  Health: `curl -fsS http://127.0.0.1:9181/healthz` on the host.
- Its certificate is `.kamal/files/hk/relay.{crt,key}` (backup in
  `~/.config/mewla-remote/backup/hk/`). The account service reads it from
  `/home/ubuntu/mewla-link-asia/hk-relay.crt` on the Quebec host, copied there
  by hand; replace both together.
- Health: `ssh ubuntu@47.242.53.242 curl -fsS http://127.0.0.1:9180/readyz`.

Choosing the region: from the Mac, `scripts/screen-video-mac.sh` takes 20 TLS
handshakes to public endpoints in Hong Kong, Tokyo and Singapore, with and
without the Mac's proxy, against Quebec as the baseline. Repeat from the phone's
mobile network. The region must connect on `:443` and `:8443` from a mainland
carrier, not only from the Mac's office network.

Host and Kamal: a small VPS (1 vCPU, 2 GB) is enough for the relay, which only
forwards bytes; watch the provider's monthly traffic allowance, since a Screen
video stream is about 2 Mbit/s while it is watched. The host needs Docker, user
`ubuntu` with the deploy key, and inbound 22, 443 and 8443. It gets its own
control certificate (P-256, SAN `hk.connect.mewla.ai`) and the same `grant.pub`
as Quebec (one grant key signs for every relay). DNS, unproxied, in Cloudflare:
`A hk.connect.mewla.ai`, and `A *.hk.m.mewla.ai`, both to the host. Deploy only
the relay: a copy of the `relay` accessory in a second Kamal config
(`config/deploy.asia.yml`, own service name and host), booted with
`kamal accessory boot relay -c config/deploy.asia.yml`; no account role runs
there. Verify on the first deploy that Kamal accepts a config with accessories
only; if it does not, run the same image under a systemd unit. The relay must
also be told which names are its own: it routes by the first SNI label, so no
flag is needed.

Rollout, drain-safe, in this order (the order is the safety):

1. Boot the Asia relay and its DNS names. Nothing points at it; check
   `/healthz`, `/readyz` and the metrics.
2. Release the daemon (it reports its relay) and deploy the account service
   with the new code but **without** `-relay hk`. Nothing changes for anyone.
3. Add the `-relay hk ...` flag and redeploy the account service. Only daemons
   that declare `relay-dns` are offered it, and only when their grant refreshes
   (within an hour, or at the next restart). The service logs a report only at
   debug level (`machine relay recorded`), so watch the records instead: a
   computer that reports `hk` gets an exact `A <label>.m.mewla.ai` (TTL 60) to
   the relay's address in Cloudflare, the relay's `mewla_link_active_routes`
   rises, and a phone and a browser reach it over Hong Kong. A failed write is
   logged at warn (`relay record failed`).
4. Widen: nothing to do, every updated daemon picks the nearer relay itself.
   A restart of either relay later is safe the same way: its computers fall
   back to the other within seconds and come back within about 3 to 5 minutes
   of it answering again (0.4.70 and later; older daemons at their next
   reconnect).

Rollback, in this order:

1. `kamal accessory stop relay -c config/deploy.asia.yml`: its computers
   re-register in Quebec within seconds and report `main`, which deletes their
   records. While `-relay hk` is still offered, they try Hong Kong again every
   few minutes and stay in Quebec: harmless, one refused connection each.
2. Cleanup of anything left: `kamal app exec --reuse
   "/usr/local/bin/mewla-account -db=/var/lib/mewla-account/account.db
   -dns-provider=cloudflare -cloudflare-zone-id=... -public-url=... -client-domain=m.mewla.ai
   -relay ... -clear-relay-records"` (the same flags as the service, plus the
   last), which deletes every override record.
3. Remove `-relay hk` and redeploy the account service.

Quebec is untouched throughout, and Pairing V1, LAN and Tailscale paths do not
depend on any of this.

## Pictures in Hong Kong

`mewla-pictures` (`daemon/nearmedia`, the `pictures` accessory in
`config/deploy.asia.yml`) keeps a copy of Friends' pictures on the Hong Kong
host and serves them at `https://friends-media-hk.mewla.ai` (an unproxied A
record, certificate from Let's Encrypt by TLS-ALPN-01). From China Telecom
(Chengdu), new connections, 12 each: a 154 KB picture takes 0.46 s (median;
slowest 2.2 s) against 2.26 s (3.4 s) from `friends-media.mewla.ai`.

It is reached through the relay's one static SNI route,
`-sni-route=friends-media-hk.mewla.ai=mewla-pictures:8443`: the relay looks the
container's alias up for every connection, so **the pictures container is
stopped, upgraded and removed without touching the relay**. Never restart this
relay for it: a 9 s restart (12-22) sent all 11 of its computers to Quebec for
4 minutes and cut one computer's link to another for 79 s.

What it takes from the host is bounded, and what does not fit goes to
`friends-media.mewla.ai` by redirect: 1 GiB of disk (longest unread first), 192
MB of memory, half a CPU, 2 MiB/s for everyone together (16 Mbit/s: with TURN's
cap of 180 within the host's 200), 32 transfers (16 per address), 512
connections. It holds no credentials: it reads the public host.
It takes GET and HEAD of a picture's key and nothing else, no video.

- Upgrade: load the image on the host as for the relay, then
  `MEWLA_PICTURES_VERSION=<sha> MEWLA_LINK_VERSION=<the relay's sha> kamal
  accessory stop|remove_container|boot pictures -c config/deploy.asia.yml`.
  Its copies and certificate are in the volume `mewla-link-asia-pictures`.
- Off: remove the two `-friends-media-near-*` flags from `config/deploy.yml`
  and merge (or just stop the container: the service stops naming it within a
  minute). The relay's route may stay; without its container it only refuses.
- Health: `curl https://friends-media-hk.mewla.ai/healthz`; counts (hits,
  misses, redirects, bytes): `/stats` on the container's port 8080, from the
  host only, and in its log every 15 minutes.

## Hosted remote access

`config/deploy.yml` deploys the hosted service with Kamal on one host
(OVH `167.114.116.27`, shared with Onlora):

| Name and port | Served by |
| --- | --- |
| `connect.mewla.ai:443` | The relay passes the TLS stream, by SNI, to the account service (`-sni-route`), with a PROXY protocol v1 header carrying the client's address (`-sni-route-proxy-protocol`). The account service holds its own Let's Encrypt certificate (`-tls-addr`, TLS-ALPN-01 through the relay) and reads the header (`-proxy-protocol`). |
| `connect.mewla.ai:8443` | The relay's control plane for daemons. Self-signed certificate that the account service hands to each computer, which pins it. |
| `*.m.mewla.ai:443` | The relay, by SNI label, to that computer. The computer holds the certificate; the relay sees only encrypted bytes. |

The product is Mewla Relay. The deployed pieces below keep the names they were
created with (`mewla-link-*` services, volumes and images, `MEWLA_LINK_VERSION`,
the `mewla_link_*` metrics): renaming one means redeploying and re-pointing
dashboards, so they stay literal in this runbook.

| Kamal piece | Role |
| --- | --- |
| `account` role (`mewla-link-account-<version>`) | The Slack token exchange (`daemon/slacktoken`): `POST /plugins/slack/v1/exchange` and `/plugins/slack/v1/refresh`, signed by a computer signed in to an enabled account, 20 exchanges and 120 refreshes an hour per account. It adds Mewla's Slack client secret (`MEWLA_ACCOUNT_SLACK_CLIENT_SECRET`) in Basic auth, accepts only `https://connect.mewla.ai/plugins/return` as the return address, passes Slack's JSON back, and logs no token. Without the client ID and secret it answers `slack_unavailable` and the rest runs. The plugin sign-in return page `https://connect.mewla.ai/plugins/return` (HTTPS listener only; `daemon/pluginreturn`): for providers that refuse `mewla://`, it forwards only `code`, `state`, `error` and `iss` to `mewla://plugins`, or, for a web UI sign-in (state `web.<base64url origin>.<state>`), to `<origin>/plugins/oauth/callback` **only** when the origin is exactly `http://127.0.0.1:<port>`, `http://[::1]:<port>` or `http://localhost:<port>`. For any other origin it serves a script-free page showing the address (and "Only paste this into your own Mewla.") and forwards nothing: the origin comes from a crafted link, and forwarding there would let an attacker with their own PKCE verifier intercept a victim's approved code. It logs nothing and redirects nowhere else. The sign-in page `https://connect.mewla.ai/device?user_code=…` (`daemon/account/signin.go`; bare `/device` answers 302 to `/signin`, which the deploy check counts on): it shows the computer's code and offers Google (Web client `MEWLA_ACCOUNT_GOOGLE_CLIENT_ID` + secret `MEWLA_ACCOUNT_GOOGLE_CLIENT_SECRET`, return `/google/callback`), Sign in with Apple (`-apple-services-id`, `-apple-team-id`, `-apple-key-id`, the .p8 in secret `MEWLA_ACCOUNT_APPLE_PRIVATE_KEY`, return `/apple/callback`), GitHub's device code, and email codes (`-email-from` + secret `MEWLA_ACCOUNT_SMTP_URL`: Resend `smtps://resend:<API key>@smtp.resend.com:465` or Cloudflare Email Service `smtps://api_token:<token>@smtp.mx.cloudflare.net:465`, sending from `mail.mewla.ai`; the host reaches both on 465); each method is on only when all its parts are set. Identities and linking: `identities` table (rule in `daemon/account/identities.go`); funnel: `signin_funnel` (one row per sign-in: started, page, method, code sent, outcome; no account or email). Device-code login (GitHub), machine registry (SQLite), route grants, DNS-01 TXT records for each computer's certificate (answered only once the zone's authoritative nameservers serve the record, at most 20 s, because the daemon asks the CA to validate right away), quotas, 10 sign-in attempts per client address an hour. Not published; network alias `mewla-account` on the `kamal` network. |
| `relay` accessory (`mewla-link-relay`) | Publishes host `:443` and `:8443` (IPv4) and its operator listener on `127.0.0.1:9180`. |

Both run from one image (`daemon/Dockerfile.link`). Nothing uses kamal-proxy.

**Usage counts** (`-usage-db`, `daemon/usage/ingest`): the account role also
answers `POST /v1/events` (anonymous usage counts from computers) and
`POST /v1/visit` (mewla.ai page views from `site/visit.js`), writing
`usage.db` on the same volume. It checks every request against
`daemon/usage/schema.go` (anything outside it is refused whole), caps a body at
64 KiB (512 B for a visit), an install at 2,000 events a day and an address at
120 batches or 600 visits an hour, in memory. It logs only store failures,
never a request, and keeps no address, user agent or account. Per-install rows
go after 90 days; `rollups` keeps daily totals. Read it like the account
database (a read-only copy of the volume); the growth dashboard does.

Trust boundaries:

- A grant binds account, machine, route ID, hostname label and the daemon's
  Ed25519 key, and lives `-grant-ttl` (1h). The relay rejects a register,
  admission or renewal whose grant does not match the signing daemon key and
  route, and closes a route when its grant expires. Disabling an account or
  `mewla logout` stops new grants, so the computer drops off within one TTL.
- A computer's certificate key never leaves it. The account service only
  writes `_acme-challenge.<that computer's hostname>` TXT records, and only
  for requests signed by that computer's key.
- The operator controls DNS, so it could obtain a certificate for any
  hostname and intercept browser traffic. Phones pin the computer's key and
  are not exposed to that. Say so in user-facing docs; monitor CT logs.
- Hostnames appear in Certificate Transparency logs. They are addresses, not
  secrets; daemons limit unauthenticated streams per route and the relay
  limits handshakes and streams per source IP.
- The relay reports each client's IP in `open_stream` (`client_addr`). The
  daemon uses it only to share limits between clients: the enrollment rate
  limit (5 a minute per IPv4 address or IPv6 /64) and which unproven stream
  to close first (the oldest of the client holding the most). It never grants
  trust; loopback checks keep using the connection's own address. A relay
  that lies about it can only spend its own clients' allowance. Two or more
  addresses together can still fill the daemon's 32 pending enrollments for
  their 5-minute lifetime; the person approving sees the flood in the
  terminal. So a label never comes from
  the computer: without a name the service picks `adjective-noun-<4 hex>`;
  `mewla login -name <word>` (`PUT /v1/machine/name`) sets `<word>-<6 hex>`
  and keeps the machine and route, so phones are unaffected. A label is a
  browser origin, so labels released by a rename or logout are kept in
  `retired_labels` and never assigned again: the next holder could otherwise
  read an earlier browser's stored device key.

Relay flags for hosted mode: `-grant-public-key-file` (hex Ed25519 keys, one
per line), `-sni-route host=addr` (repeatable), `-sni-route-proxy-protocol`
(PROXY v1 header on static routes; the target must accept only the relay),
`-max-client-handshakes-per-ip`
(64), `-max-clients-per-ip` (64), `-max-connector-handshakes-per-ip` (32),
`-max-route-bindings` (65536, token mode). The relay logs route events with
an 8-hex hash prefix, never route IDs, labels, SNI or IP addresses.

### Certificate issuance budget

Let's Encrypt allows 50 new certificates per registered domain every 7 days,
counted across all accounts (refilling one every 202 minutes). Until the
client domain is on the Public Suffix List, every computer's hostname shares
that one budget. Renewals with the same hostname are exempt (they only count
against 5 per exact name per 7 days), so the budget is spent by new labels:
a first sign-in, a sign-in after `mewla logout`, and `mewla login -name`
(limited to 3 renames per account per day for this reason). That is about
50 new computers a week at launch.

In order of preference:

1. Submit the client domain to the Public Suffix List (private section) on
   day one. Once it lands, each label is its own registered domain with its
   own 50/week. Inclusion takes weeks to months and reaches clients slowly.
2. File the Let's Encrypt rate limit adjustment request
   (https://isrg.formstack.com/forms/rate_limit_adjustment_request) for the
   client domain. It also takes weeks.
3. While both are pending, count `account: machine created` and
   `account: machine renamed` log lines per 7 days (`kamal logs`); past ~40,
   pause new sign-ups before new computers start getting no browser
   certificate. Renewals keep working either way. There is no switch for
   that yet, and the GitHub OAuth app is shared with the GitHub plugin, so
   disabling it would break that too; add a flag to `mewla-account` first.

Not an option: a wildcard certificate. The operator would hold its key, which
ends "the certificate key never leaves the computer" and lets the operator
read browser traffic without leaving a CT trace per computer.

A second CA is not a flag flip. `-acme-directory` switches the CA, but
ZeroSSL and Google Trust Services, the free alternatives, require External
Account Binding (EAB): a key ID and HMAC from the operator's CA account
that binds each new ACME account to it. Every computer registers its own
ACME account, so each one would need a binding:

- Shared ZeroSSL EAB (reusable since March 2022): hand the same KID and HMAC
  to every computer in `MachineInfo.acme`. Small, but anyone who signs in
  gets the operator's credential and can open ACME accounts under the
  operator's ZeroSSL user until it is rotated. Not built; acceptable only as
  a short emergency measure, with the credential rotated afterwards.
- Service-computed binding (the right design): the computer sends its ACME
  account public key, the account service returns the EAB JWS (HMAC over
  that key and the newAccount URL), and the HMAC never leaves the service.
  `golang.org/x/crypto/acme` only computes EAB from the raw HMAC, so the
  daemon must send its own newAccount request. A few hundred lines with
  tests; build it if the PSL entry is still pending when sign-ups approach
  the budget. Configure it with `-acme-directory` plus an EAB KID flag and
  the HMAC from the environment.
- Google Trust Services EAB keys are single-use: each registers one ACME
  account. The service would mint one per computer through the Public CA
  API (`gcloud publicca external-account-keys create`); a leaked key is
  worth at most one account. More moving parts than ZeroSSL.

Before switching CA, publish CAA for the client domain that allows it:
`0 issue "letsencrypt.org"` plus `0 issue "sectigo.com"` (ZeroSSL) or
`0 issue "pki.goog"` (Google Trust Services), and `0 issuewild ";"`.

### Operations (Kamal)

Run everything from the repository root with Kamal 2.12
(`gem install kamal -v 2.12.0`, or `BUNDLE_GEMFILE=~/workspace/onlora/Gemfile
bundle exec kamal`). Local inputs, never committed:

| Path | Contents |
| --- | --- |
| `.kamal/secrets` | Copy of `.kamal/secrets.example`; reads the Cloudflare token from `~/.config/mewla-remote/cloudflare-dns-token` (0600) when Kamal loads secrets. The token is limited to DNS edit on the `mewla.ai` zone. It reads Mewla's Slack client secret from `~/.config/mewla-remote/slack-client-secret` (0600) the same way. |
| `.kamal/files/relay.crt`, `relay.key` | The relay's self-signed control certificate (P-256, `CN=connect.mewla.ai`). |
| `.kamal/files/grant.pub` | Hex grant public keys the relay accepts, one per line. |
| `.kamal/files/turn.secret`, `turn.crt`, `turn.key` | TURN's shared secret (hex, 0600) and the Let's Encrypt certificate for `turn.connect.mewla.ai` (see [TURN](#turn-for-screens-video)). |
| `~/.config/mewla-remote/turn-acme-account.pem` (0600) | The ACME account key that issued the first TURN certificate by hand. Renewals run on the host with their own account key (see [Renewal](#turn-for-screens-video)). |
| `~/.config/mewla-remote/backup/` (0700) | Copies of the files above and volume backups (0600). |

The `ssh ubuntu@167.114.116.27` lines below need Kamal's key
(`config/deploy.yml` `ssh.keys`): add `-i ~/.ssh/id_ed25519_lenscan -o
IdentitiesOnly=yes`, or use a `~/.ssh/config` host entry with that key. A plain
`ssh ubuntu@167.114.116.27` offers other keys and is refused.

The host limits SSH to six new connections per 30 seconds per address and
then drops it for minutes. Each Kamal command opens at least one; leave about
30 seconds between commands.

Images are tagged with the full commit SHA. Pass it explicitly, because a
dirty working tree makes Kamal append `_uncommitted_…`:

```sh
V=$(git rev-parse HEAD)
```

**First deploy** (already done; repeat only on a new host):

1. DNS, unproxied: `A connect.mewla.ai` and `A *.m.mewla.ai` to the host.
2. Control certificate:
   ```sh
   (umask 077; mkdir -p .kamal/files && cd .kamal/files &&
    openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 825 \
      -keyout relay.key -out relay.crt -subj /CN=connect.mewla.ai \
      -addext subjectAltName=DNS:connect.mewla.ai && chmod 644 relay.crt)
   ```
3. `kamal build deliver --version $V`
4. Grant key, created inside the account volume:
   ```sh
   ssh ubuntu@167.114.116.27 "docker run --rm -v mewla-link-account:/var/lib/mewla-account \
     localhost:5555/daoleno/mewla-link:$V /usr/local/bin/mewla-account \
     -grant-key-file=/var/lib/mewla-account/grant-key.pem -print-public-key" > .kamal/files/grant.pub
   ```
5. `MEWLA_LINK_VERSION=$V kamal accessory boot relay`
6. `kamal deploy --skip-push --version $V`. The account service obtains its
   certificate on the first HTTPS handshake.

The host's `DOCKER-USER` guard (`/etc/ufw/after.rules`, "SRT DOCKER GUARD")
matches container ports after DNAT and allows 22, 80, 443 and 8443, which is
why the relay listens on 443 and 8443 inside its container. Onlora's
kamal-proxy publishes only `:80` (`proxy.run` in Onlora's
`config/deploy*.yml`). A `kamal proxy reboot` from an Onlora checkout without
that setting would try to bind `:443`, fail, and take Onlora down; a normal
`kamal deploy` restarts the existing proxy container and is safe.

**Deploy the account service:** merge to main; see
[Deploys from CI](#deploys-from-ci). By hand, as the fallback, commit and run
`kamal deploy --version $V`.
The new container starts before the old one stops; both share the SQLite
volume for a few seconds.

**Upgrade the relay** (drops every stream; daemons reconnect within seconds):

```sh
export MEWLA_LINK_VERSION=$V   # an image already on the host
kamal accessory stop relay
kamal accessory remove_container relay
kamal accessory boot relay
```

`kamal accessory reboot relay` does not work: it pulls the image from the
local registry, which is only tunnelled to the host during builds.

**Roll back:** `kamal app containers` and
`ssh ubuntu@167.114.116.27 docker images localhost:5555/daoleno/mewla-link`
list the retained versions (the last five). The account service:
`kamal rollback <version>`. The relay: the upgrade sequence with the old
version.

**Logs and metrics:**

```sh
kamal logs                     # account service
kamal relay-logs               # relay
ssh ubuntu@167.114.116.27 curl -fsS http://127.0.0.1:9180/readyz
ssh ubuntu@167.114.116.27 curl -fsS http://127.0.0.1:9180/metrics
kamal app exec --reuse "/usr/local/bin/mewla-account -check=http://127.0.0.1:8080/healthz"
```

The relay's operator listener is published only on the host's loopback; the
account service's `/healthz` is only on its internal `:8080` and returns 404
over HTTPS.

**Rotate the grant key** (no sign-out):

1. Create the new key next to the old one and add its public key:
   ```sh
   ssh ubuntu@167.114.116.27 "docker run --rm -v mewla-link-account:/var/lib/mewla-account \
     localhost:5555/daoleno/mewla-link:$V /usr/local/bin/mewla-account \
     -grant-key-file=/var/lib/mewla-account/grant-key-2.pem -print-public-key" >> .kamal/files/grant.pub
   ```
2. Upgrade the relay (same version) so it accepts both keys.
3. Point `-grant-key-file` in `config/deploy.yml` at `grant-key-2.pem`,
   commit and deploy the account service.
4. After one grant lifetime (1 hour), delete the old line from
   `.kamal/files/grant.pub`, upgrade the relay again, remove the old key file
   from the volume, and take a backup.

**Back up** the account volume (SQLite database, grant key, certificate
cache). The database is in WAL mode, so stop the service for a consistent
copy; computers keep working on their current grant meanwhile. Start the
running version again by name: a bare `kamal app start` starts the version
of your checkout's HEAD, which fails while that image is not on the host
(11-17: about two minutes down until the old container was started by hand).
The running version is the account container's name after
`mewla-link-account-`:

```sh
RUNNING=$(ssh ubuntu@167.114.116.27 "docker ps --filter name=mewla-link-account- --format '{{.Names}}'" | sed 's/^mewla-link-account-//')
echo "$RUNNING"   # one full commit SHA; stop here if it is empty or two lines
kamal app stop --version "$RUNNING"
ssh ubuntu@167.114.116.27 "docker run --rm -v mewla-link-account:/d:ro alpine:3.20 tar -C /d -cf - ." \
  > ~/.config/mewla-remote/backup/account-$(date +%Y%m%d-%H%M%S).tar
kamal app start --version "$RUNNING"
chmod 600 ~/.config/mewla-remote/backup/*.tar
```

If `kamal app start` fails anyway, `ssh ubuntu@167.114.116.27 docker start mewla-link-account-$RUNNING`
brings the same container back.

**Restore** onto an empty or damaged volume:

```sh
kamal app stop --version "$RUNNING"   # RUNNING as in the backup above
ssh ubuntu@167.114.116.27 "docker run --rm -i -v mewla-link-account:/d alpine:3.20 \
  sh -c 'find /d -mindepth 1 -delete && tar -C /d -xpf -'" < ~/.config/mewla-remote/backup/account-<stamp>.tar
kamal app start --version "$RUNNING"
```

If the grant key is lost, generate a new one (first deploy, step 4), replace
`grant.pub`, upgrade the relay and deploy; every computer must then sign in
again.

### Deploys from CI

A merge to main that changes what the account service runs deploys it
(`.github/workflows/account-deploy.yml`). No laptop is involved. Onlora, on the
same host, deploys the same way from its own repository. The relay, `turn` and
`turncert` accessories never deploy from CI.

**What counts as a change.** The workflow asks the host which version runs.
It deploys when any of these changed since that version:

- the packages `./cmd/mewla-account` builds from (`go list -deps`);
- `daemon/go.mod` or `daemon/go.sum`;
- `daemon/Dockerfile.link`;
- `config/deploy.yml`.

Any other change in `daemon/` deploys nothing. An older commit never replaces
a newer live one. *Run workflow* with `force` deploys main anyway.

**The CI side.**

1. It runs the tests of those packages.
2. `kamal build push` builds the image, as from a laptop.
3. `scripts/kamal-host/send` streams the config and `docker save` (zstd) over
   SSH.

The key is the `account-production` environment's `DEPLOY_SSH_KEY`, limited to
main. Its `authorized_keys` line is
`restrict,command="/home/ubuntu/deploy/bin/deploy mewla-link"`, so it can run
only `status`, `deploy <sha> <sha256>` and `wait <sha>`. Anything else, a
shell, a pty and port forwarding are refused. `DEPLOY_KNOWN_HOSTS` pins the
host keys.

**The host side** (`scripts/kamal-host/deploy`):

1. It accepts at most 300 MB in 10 minutes.
2. It checks the sha256 and the bundle's members, and that the config is
   `service: mewla-link`.
3. From there the run is detached, so a dropped CI connection cannot stop it
   halfway. `send` follows it again with `wait`.
4. It takes the host lock (`~/deploy/state/host.lock`). One Kamal run at a
   time, for this service and Onlora together; a second merge waits.
5. It loads the image.
6. It refuses to deploy (exit 10) if Kamal would write a different env file.
   Secrets are read, when Kamal loads them, from the env file the last deploy
   wrote (`~/.kamal/apps/mewla-link/env/roles/account.env`). No secret is
   stored a second time, and a laptop deploy that rotates one is followed.
   A deploy that adds a secret needs one laptop deploy first.
7. It runs `kamal app boot --version <sha>` from the pinned Kamal image
   (`~/deploy/etc/kamal-image`), over SSH to the host itself with a key that
   works only from the host (`~/deploy/kamal-ssh`).
8. The check: exactly one account container, at this version and healthy, and
   `https://connect.mewla.ai/device` answering 302 through the relay five
   times.
9. If the check fails, it runs `kamal rollback` to the version that ran before
   and checks that one (exit 20).
10. If Kamal cannot boot the new version, the old one keeps running (exit 10).

`kamal deploy --skip-push` is not used: its pull step deletes the loaded image
and pulls from a registry the host does not have.

**Exit codes and alerts.**

| Exit | Meaning |
| --- | --- |
| 0 | Live, or it already was. |
| 10 | Failed before any swap; the old version still runs. |
| 20 | The check failed and the host rolled back. |
| 30 | The rollback is not confirmed: look now. |

Any failure opens the issue **"Account service deploy failed"**, or comments
on it if it is already open; the next good deploy closes it.

On the host, `~/deploy/state/mewla-link.json` is the last outcome, with what
runs now. `~/deploy/state/events.log` has one line per run, and
`~/deploy/work/<version>.*/run.log` has each run's log (the last ten).

**Why the swap has no downtime.** The role has no kamal-proxy:

- The new container joins the network alias `mewla-account` before the old
  one stops. For a few seconds Docker's DNS returns both.
- The relay dials the alias for each connection (`-sni-route`, Go's dialer,
  no DNS cache) and falls through to the next address when one refuses.
- On SIGTERM the old process closes both listeners at once and finishes its
  requests, for up to 35 s (`shutdownGrace` in `cmd/mewla-account`). Docker
  waits 40 s (`drain_timeout`) before it kills it; a test keeps the second
  longer than the first.
- Both processes open the same SQLite files in WAL mode with a busy timeout;
  the grant key is only read.

The slowest request, a computer's ACME TXT wait (up to 20 s), therefore
finishes on the old container.

**Install or change the host side** (by hand; CI cannot change it).
`scripts/kamal-host/install.sh` copies `deploy` and the service configs
(`mewla-link.conf`, `onlora.conf`), pulls the pinned Kamal image and creates
Kamal's own key, in one SSH connection.
`install.sh mewla-link <key>.pub` authorizes a new CI key. Put its private
half in the environment secret and delete the file.

**Test without deploying.** On the host, `deploy mewla-link check-secrets <dir
with config/deploy.yml>` runs the secrets check alone.

**Force one failure.** To prove the rollback,
`touch ~/deploy/state/mewla-link.fail-next-check` on the host: the next deploy
fails its check on purpose and rolls back (the file is removed).

### TURN for Screen's video

Screen's video goes peer to peer when ICE finds a path and through TURN
otherwise. `mewla-relay` carries both halves.

**Deployed 2026-11-20** (03:18 to 03:22 UTC+8, 2026-11-19 19:18 to 19:22 UTC) from the v0.4.17 tag's image
(`0b6d059c3`): the `turn` accessory and the relay with the TURN flags, as
`config/deploy.yml` has them, with UDP, TCP and `turns:` on 443. Before it, a
v0.4.17 or later computer and app with no direct path got "The connection to
the screen was lost" after about 14 s: Screen is pushed only as WebRTC video
since v0.4.17, and the relay's byte tunnel carries only the signalling. The
certificate renews itself on the host, in a process that is not the one
facing the internet (see Renewal below).

**What it is.** The relay (`-turn-url`, `-turn-secret-file`) answers a
computer's signed `turn_request` with a credential `<expiry>:<route>:<nonce>`
(12 h). The computer asks for a fresh one for each side of each view: a peer
takes one allocation per TURN URL, so with the recipe's three URLs a view holds
six, three per credential.
A separate process (`mewla-relay -turn-only`, the same image) serves TURN with
the same secret file, so credentials survive either one restarting and TURN's
sockets, file descriptors and CPU never take the relay's. What a credential can
do (`daemon/relay/turn.go`, proven by `TestTURNOneCredentialReachesLittle`):

- UDP allocations only: an RFC 6062 TCP allocation is refused, so it is no TCP
  proxy.
- Peers: public unicast addresses, and this relay's own address only at the
  relayed port range (the other side's allocation). Packets to and from every
  other peer are dropped by the allocation's socket: loopback, RFC 1918,
  100.64.0.0/10, link-local and metadata, 0/8, 192.0.0/24, the test and
  benchmark nets, multicast, 240/4, and the IPv6 equivalents (ULA, link-local,
  NAT64, 6to4, Teredo, documentation). A permission for one is granted all the
  same (`TestTURNPrivatePeerGetsNothing`). A refused permission is asked for
  again on every write (pion/turn), each write waiting a round trip to the
  relay. A computer's ICE writes to the phone's LAN addresses through its
  relay candidates every second, and until 12-01 those waits held every view's
  ICE: a second or more of round trip on a LAN, 2 fps, taps bunched.
- Quotas: `-turn-allocations-per-credential` 4, `-turn-allocations-per-route`
  32 (five views at six each, or fewer with a phone's stale ones after a
  network switch, which live up to 10 minutes), `-turn-allocations` 512, each taken when the
  request is checked (one the server then fails to make comes back at the
  client's next request or after a second; `TestTURNQuotaHoldsUnderConcurrentAllocations`);
  `-turn-kbps` 8000 per allocation each way (told
  to computers, which keep video at 85 % of it while relayed),
  `-turn-total-kbps` for all of them. Past a rate, packets are dropped.
- TCP and TLS connections to TURN: `-turn-conns` 512, `-turn-conns-per-ip` 16,
  closed after 30 s without a byte.

**Who gets credentials.** The relay can check only that the asker is a
registered computer (any signed-in `mewla login`). The computer asks only when a
device it trusts and allows has opened a view; a modified computer could ask
anyway, which the quotas above bound. Credentials reach the viewer in the
signed offer; on `mewla --lan` they cross the LAN in cleartext only with an app
that does not know the computer's transport key yet.

**What must ship first.** Nothing breaks without TURN: views go direct when
ICE finds a path and say "connection lost" when it does not. To deploy (all
met on 2026-11-20):
- The relay image must be built from main at or after the merge of
  `screen-webrtc`. That merge brings quotas taken when checked (an older image
  lets concurrent allocations past every cap) and the per-computer cap of 32.
- Only computers on the Mewla release with the WebRTC Screen ask for
  credentials. Older computers never send `turn_request`, so the order against
  the app and daemon release does not matter.
- Approval needs the owner's yes, the Let's Encrypt certificate (step 3) or a
  decision to go without `turns:`, and the total bit rate (Cost, below).

**Deploy recipe** (the host, as `config/deploy.yml` and the guard are today):

0. Build and deliver the image from that main: `kamal build deliver --version $V`.
1. DNS: `turn.connect.mewla.ai` A to the host's address, unproxied (Cloudflare).
2. Secret: `openssl rand -hex 32 > .kamal/files/turn.secret` (mode 0600, never
   committed), uploaded to both accessories as `/run/mewla-link/turn.secret`.
3. Certificate for `turn.connect.mewla.ai`: browsers and the app's WebView check
   a `turns:` server's certificate, so the relay's self-signed control
   certificate does not do. The `turncert` accessory issues and renews it
   (Renewal below); a first certificate uploaded with the deploy is served
   while its directory holds none, and is optional. That first one was a Let's Encrypt certificate by DNS-01 with the
   Cloudflare token in `.kamal/files/turn.crt` (chain) and `turn.key`, issued
   with `golang.org/x/crypto/acme` the way `daemon/remote/cert.go` does it,
   writing the challenge with `daemon/account/dns.Cloudflare` and the ACME
   account key in `~/.config/mewla-remote/turn-acme-account.pem`. After
   publishing the TXT record, wait about 30 s and let the CA ask the
   authoritative servers: a public resolver asked before the record existed
   (or before the A record existed) caches the empty answer for minutes, so
   polling 1.1.1.1 or 8.8.8.8 gives a false "not visible". Without the
   certificate, deploy UDP and TCP 3478 only and leave out the `turns:` URL;
   mobile networks that block UDP and port 3478 then get no relay path.
4. A `turn` accessory beside `relay`, same image, **host network** (publishing
   512 UDP ports through Docker would start a docker-proxy per port, and the
   relayed address must equal the host port). Kamal takes the network from the
   accessory's own `network:` key (default `kamal`); a `network` under
   `options:` would add a second `--network`. The image's healthcheck asks
   `127.0.0.1:8080`, which on the host network is the host's loopback and not
   this process, so it is off; the process's own health and metrics are on
   `-operator-addr` (a `-turn-only` process opens it only when the flag is
   given). It reads its certificate from the `turncert` accessory's
   directory, read only, and holds no DNS token:

   ```yaml
   turn:
     image: localhost:5555/daoleno/mewla-link:<%= ENV.fetch("MEWLA_TURN_VERSION") { ENV.fetch("MEWLA_LINK_VERSION", "latest") } %>
     host: <host address>
     network: host
     cmd: >-
       /usr/local/bin/mewla-relay -turn-only
       -turn-public-ip=<host address>
       -turn-udp-addr=<host address>:3478
       -turn-tcp-addr=<host address>:3478
       -turn-tls-addr=<kamal bridge gateway>:5349 -turn-tls-proxy-protocol
       -turn-tls-cert=/run/mewla-link/turn.crt -turn-tls-key=/run/mewla-link/turn.key
       -turn-secret-file=/run/mewla-link/turn.secret
       -turn-min-port=49160 -turn-max-port=49671
       -turn-kbps=8000 -turn-total-kbps=200000
       -turn-tls-cert-dir=/var/lib/mewla-turn
       -operator-addr=127.0.0.1:9181
     volumes: [/home/ubuntu/mewla-link-turncert/acme/cert:/var/lib/mewla-turn:ro]
     files: [turn.secret, turn.crt, turn.key, as the relay's files are]
     options:
       user: "1000:1000"
       no-healthcheck: true

   turncert:
     image: (as turn)
     host: <host address>
     cmd: >-
       /usr/local/bin/mewla-relay -turn-cert-renew
       -turn-tls-acme-dir=/var/lib/mewla-turncert/cert
       -turn-tls-acme-account-key=/var/lib/mewla-turncert/account/account.pem
       -turn-tls-acme-domain=turn.connect.mewla.ai
       -turn-tls-acme-cloudflare-zone-id=<zone id>
     env:
       secret: [MEWLA_TURN_CLOUDFLARE_TOKEN:MEWLA_ACCOUNT_CLOUDFLARE_TOKEN]
     directories: [acme:/var/lib/mewla-turncert]
     options:
       user: "1000:1000"
       no-healthcheck: true
   ```

   Create `/home/ubuntu/mewla-link-turncert/acme/cert` and `…/account`
   (0700, owned by `ubuntu`) before booting `turn`: Docker would create a
   missing bind source as root, and `turncert` (uid 1000) could not write it.
   Boot `turncert` before `turn`.

   `<kamal bridge gateway>` is the gateway of the network the relay container
   is on (`docker network inspect kamal`), so the relay reaches it and the
   internet does not.
5. The relay accessory gains
   `-sni-route=turn.connect.mewla.ai=<kamal bridge gateway>:5349` (its
   `-sni-route-proxy-protocol` then sends the client's address in a PROXY
   header, which `-turn-tls-proxy-protocol` reads), `-turn-secret-file=...`,
   and `-turn-url=turn:turn.connect.mewla.ai:3478?transport=udp`,
   `...?transport=tcp`, `turns:turn.connect.mewla.ai:443?transport=tcp`.
6. Firewall: a host-network container is filtered by INPUT (ufw), not by the
   DOCKER-USER guard. `ufw allow 3478/udp`, `ufw allow 3478/tcp`,
   `ufw allow 49160:49671/udp`, and `ufw allow in on <kamal bridge> to <kamal
   bridge gateway> port 5349 proto tcp`. The guard stays as it is.

**Check after deploy**, in order; stop and roll back at the first failure:
1. `kamal accessory logs turn` shows `turn: serving udp=… tcp=… tls=…` with
   the port range; `ssh ubuntu@167.114.116.27 ss -lunt | grep -e 3478 -e 5349`
   lists the listeners. Prove reachability with a STUN or TURN answer, not a
   TCP connect: a local proxy such as a TUN-mode mihomo accepts any TCP
   connection itself (on 11-20 TCP 3478 "accepted" from the operator's machine
   while nothing listened on the host).
2. The relay's log has no `TURN` start error, and `/readyz` answers as before.
   `kamal accessory logs turncert` shows `acmecert: turn.connect.mewla.ai
   valid until …`, the turn process `acmecert: serving [turn.connect.mewla.ai]
   from /var/lib/mewla-turn …`, and `ssh ubuntu@167.114.116.27 curl -fsS
   http://127.0.0.1:9181/healthz` gives its `tls_certificate` with
   `days_left`, `renewer_checked` and `renewal_failures` 0.
3. From a computer on the new release, signed in to the hosted relay: open
   Screen from a phone on mobile data with Wi-Fi off. The Connection panel
   says route `relay` and a live picture comes. Open a second device's view
   at the same time; both get pictures.
4. From a network that blocks UDP (or a laptop with `iptables -A OUTPUT -p
   udp -j DROP`, removed afterwards), the web app's view still comes over
   `turns:` on 443.
5. Onlora still answers, and `kamal relay-logs` shows computers
   re-registered.

**Order and what people see.** Boot `turn` first (nothing uses it yet, no one
notices). Before the relay restart, a credential minted with the relay's own
issuer (`relay.NewTURNIssuer` with `.kamal/files/turn.secret`, a throwaway
route) proves UDP and TCP allocations against the running `turn`. Then the
relay with its new flags, by the stop / remove_container / boot sequence: on
2026-11-20 it was down 24 s (stopped 19:21:24 UTC, ready 19:21:47); six computers
re-registered within 10 s of ready, phones come back within their 30 s back-off
(at once when the app comes to the front). Every Mewla Relay connection drops
and comes back, as with any relay upgrade.

**Renewal.** Two processes share the certificate, so the one that parses
STUN, TURN and TLS from the whole internet never holds the DNS token:

- `turncert` (`mewla-relay -turn-cert-renew`, `daemon/acmecert` Keeper) holds
  the account service's Cloudflare token (`MEWLA_TURN_CLOUDFLARE_TOKEN`, the
  same secret) and opens no listener and publishes no port. 30 days before
  expiry (half the lifetime for a certificate that lives less than 60 days)
  it orders a new one from Let's Encrypt by DNS-01 and writes `cert.pem`,
  `key.pem` and `status.json` (its last look, failures, last error) into
  `/home/ubuntu/mewla-link-turncert/acme/cert`; the ACME account key stays in
  `…/acme/account`, which `turn` does not mount. A failed renewal is logged
  (`acmecert: … renewal failed (N in a row): …`) and retried every hour; the
  old certificate is served meanwhile.
- `turn` (`-turn-tls-cert-dir`, the Watcher) mounts only `acme/cert`, read
  only, looks at it every minute and serves a new pair to new TLS
  connections at once. TLS connections already open, and UDP and TCP TURN,
  are not touched, so no view drops. It serves the uploaded `turn.crt` only
  while that directory holds no unexpired pair; what `turncert` wrote last
  wins, whatever its lifetime.

Both run on the host; nothing on an operator's machine needs to be on.

- Health: `curl -fsS http://127.0.0.1:9181/healthz` on the host gives
  `tls_certificate`: the served certificate's `not_after` and `days_left`,
  and `turncert`'s report (`renewer_checked`, `renewed`, `renewal_failures`,
  `last_error`); it answers 503 once there is no valid certificate.
  `/metrics` has `mewla_turn_tls_certificate_days_left`,
  `mewla_turn_tls_certificate_not_after_seconds`,
  `mewla_turn_tls_renewal_failures`, `mewla_turn_tls_renewer_checked_seconds`
  (a renewer that stopped looks older than 12 hours) and
  `mewla_turn_allocations`.
- Watch from anywhere: `scripts/turn-cert-check.sh [host] [port] [days]`
  (default `turn.connect.mewla.ai 443 21`) reads the certificate served on
  `turns:` 443. It prints nothing while that verifies and has 21 days or more
  left; one line, the same for one certificate, when it has fewer or does not
  verify; and exits 1 when it reads no certificate. Brain runs it as a
  Trigger.
- Renew now: `ssh ubuntu@167.114.116.27 docker kill --signal HUP
  mewla-link-turncert` (its log says `SIGHUP: renewing now` and then
  `renewed, serial …`; `turn` serves it within a minute, or at once on its own
  SIGHUP, which only rereads the directory). Let's Encrypt allows 5
  certificates for the same name a week.
- Upgrade the `turn` process alone: `MEWLA_TURN_VERSION=<version> kamal
  accessory stop turn`, `remove_container turn`, `boot turn` (`kamal accessory
  reboot` cannot pull from the local registry). Views relayed at that moment
  end and are reopened; the relay and every other view are not touched.
  `turncert` upgrades the same way and nobody notices.

**Cost.** Only views with no direct path go through TURN (most LAN and home
Wi-Fi views do not). Each relayed byte crosses the host twice: in from one side
and out to the other.

| Relayed view | Each way | An hour, each way |
|---|---|---|
| At the ceiling (85 % of `-turn-kbps` 8000) | 6.8 Mbit/s | about 3 GB |
| An agent working in a browser (an estimate, not measured) | ~2 Mbit/s | about 0.9 GB |
| A still screen | a few kbit/s | negligible |

For example, one person watching agents through TURN for an hour a day at
about 2 Mbit/s is about 27 GB each way a month. `-turn-total-kbps=200000` caps
all of TURN at 200 Mbit/s each way, about 29 views at the ceiling. The host is
shared with Onlora, so set the total below what the OVH plan guarantees minus
Onlora's peak. Check the plan's bandwidth in the OVH manager; no doc here
records it. CPU is small (pion relays packets without decoding them). Each
allocation holds one UDP port of the 512 in the range.

**Rollback.**
- `kamal accessory stop turn` / `remove turn` ends TURN at once.
- Computers keep handing out credentials that no longer reach anything, so
  viewers fall back to direct paths only, with no relay restart. A view that
  was relayed ends with "connection lost", and the person reopens it.
- Removing the relay's TURN flags (the `-sni-route` for TURN, `-turn-url`,
  `-turn-secret-file`) is the usual relay upgrade sequence (about 30 to 80 s)
  and can wait. The relay image before TURN was
  `f3cd28850517bcfd9c4615542e5e355b1834ee80`; an image that old refuses the
  `-turn-*` flags, so roll back to it only with the `config/deploy.yml` from
  before the TURN commit (`kamal -c <that copy>`).
- Close the ufw rules from step 6 (`ufw delete allow …`).
- The DNS name and the certificate can stay.

### Mail for agents

`mewla-mail` gives agents email addresses of their own on **mewlamail.com**, a
domain bought for this alone so its reputation never touches mewla.ai. It only
receives. Product side: docs/extensions.md ("Mail"); design:
the Brain worklog `mewla-agent-mail-1130/DESIGN.md`.

| Piece | Where |
| --- | --- |
| `mail` accessory (`mewla-link-mail`) | Same image, `/usr/local/bin/mewla-mail`. Publishes host `:25` (IPv4, Docker DNAT). Serves its API on container `:8443` (TLS, PROXY header) and `/healthz` on `:8080`. Volume `mewla-link-mail` holds `mail.db` and its `acme/` certificate cache. |
| Relay SNI routes | `api.mewlamail.com` and `mx.mewlamail.com` to `mewla-mail:8443`. The second exists for the TLS-ALPN-01 challenge of the MX's STARTTLS certificate. |
| DNS (zone `mewlamail.com`, DNS only) | `A mx` and `A api` to the host. `MX @ 10 mx.mewlamail.com`. `TXT @ "v=spf1 -all"`. `TXT _dmarc "v=DMARC1; p=reject; adkim=s; aspf=s"`. Nothing sends as the domain yet. |
| Host firewall | The `DOCKER-USER` guard needs `-A SRT-DOCKER-GUARD -i eno1 -p tcp --dport 25 -j RETURN` before its final `DROP`, both live (`iptables -I SRT-DOCKER-GUARD <n> ...`) and in `/etc/ufw/after.rules`. |

Identity: a computer signs each request with its daemon key (`mewla-mail-v1`
domain) and sends the route grant the account service gives it at
`GET /v1/machine` in `X-Mewla-Grant`. The mail service checks the grant
against `grant.pub` and that its key signed the request. It never calls the
account service. A disabled account stops getting grants, so its mail stops
within the hour.

What it keeps: mailboxes (address, account and machine id, times), and each
received message until its computer fetches it, 24 hours at most. Released
addresses stay as tombstones so they are never given out again.

**postmaster@ and abuse@** (`-operator-account` in `config/deploy.yml`, the id
of the GitHub `daoleno` account, which owns this service): a site operator who
complains about a sign-up writes there, and RFC 5321 wants postmaster taken. They
are not mailboxes (no row, nothing to release or extend, the other role names
stay refused): mail to either, any case, is stored once with the operator's
account and no computer, under the ordinary size and daily limits (its unfetched
bytes count apart from the account's ordinary mailboxes, against the same cap).
Every computer of that account reads its own copy: an ack records that computer
and deletes nothing, so a throwaway daemon or a stranger's ack never takes it
from the rest, and a computer that signs in later still reads what is kept.
Unfetched standing mail is kept 30 days (`-standing-retention`), ordinary mail
24 hours. A computer with Agent Mail on learns the addresses from
`GET /v1/standing` (at start, after a sign-in or turning Mail on, then every 6
hours; nothing is asked while Mail is off or the computer is signed out), opens
them as local mailboxes and keeps fetching with no other mailbox open, so the
mail shows in Agent Mail. With no `-operator-account` all of these names are
refused. A bare `RCPT TO:<Postmaster>` (no domain) is refused by the SMTP
library.

**First boot** (from a work copy of the config on the host, with the host's
pinned Kamal; `.kamal/files/grant.pub` copied from
`/home/ubuntu/mewla-link-relay/run/mewla-link/`):

1. DNS records above.
2. Guard rule above (live, then `after.rules`).
3. `MEWLA_MAIL_VERSION=$V kamal accessory boot mail`, where `$V` is an image
   on the host that has `mewla-mail`.
4. The relay with the two SNI routes: the relay upgrade sequence (stop,
   remove_container, boot) with `MEWLA_LINK_VERSION` set to the relay's
   running version. It drops every stream for a few seconds.
5. `curl -fsS https://api.mewlamail.com/healthz` answers its domain once the
   certificate is issued (first handshake).

**Upgrade:** `kamal accessory stop mail`, `remove_container mail`,
`MEWLA_MAIL_VERSION=$V kamal accessory boot mail`. Senders retry while it is
down (SMTP 4xx or no answer); computers retry their fetch. The image for `$V`
exists only when the account deploy built it: a commit that changes only the
mail service needs Account service deploy dispatched with `force`. On the host,
`MAIL_VERSION=$V ~/deploy/bin/manual-kamal-mail.sh accessory stop|remove_container|boot mail --version $V`
runs those under the host lock (the script's image is Kamal itself); a rollback
is the same three steps with the previous version (2026-11-30: 08716fa61 →
ac89ec5ee, the 30-day owner forgetting).

**Logs:** `kamal mail-logs`. Lines carry the sender IP, recipient count,
size and refusal reason, never an address's mail, subject or body.

**Rollback**, in this order:
1. `kamal accessory stop mail`: mail is no longer received (senders queue and
   retry for days, then bounce); computers show the service unreachable.
2. The relay without the two routes (upgrade sequence).
3. Delete the guard rule (`iptables -D SRT-DOCKER-GUARD -i eno1 -p tcp --dport 25 -j RETURN`, and the line in `after.rules`).
4. Optionally delete the `MX` record so senders stop trying.

### Local end-to-end environment

Pebble and `pebble-challtestsrv` stand in for Let's Encrypt and DNS:

```sh
pebble-challtestsrv -dnsserver 127.0.0.1:8053 -management 127.0.0.1:8055 \
  -http01 "" -https01 "" -tlsalpn01 "" -doh ""
PEBBLE_VA_NOSLEEP=1 pebble -config pebble.json -dnsserver 127.0.0.1:8053
mewla-account -addr 127.0.0.1:18090 -db account.db -grant-key-file grant.pem \
  -public-url http://127.0.0.1:18090 -client-domain mewla.test -client-port 19443 \
  -relay name=local,control=127.0.0.1:18443,server-name=relay.mewla.test,ca-file=relay.crt \
  -acme-directory https://127.0.0.1:14000/dir -acme-ca-file pebble-ca.pem \
  -dev-fake-login -dns-provider challtestsrv -challtestsrv-url http://127.0.0.1:8055
mewla-relay -client-addr 127.0.0.1:19443 -control-addr 127.0.0.1:18443 \
  -operator-addr 127.0.0.1:18081 -tls-cert relay.crt -tls-key relay.key \
  -grant-public-key-file grant.pub
MEWLA_REMOTE_SERVICE_URL=http://127.0.0.1:18090 mewla
```

`-dev-fake-login` lets anyone sign in as anyone at `/device`; never use it on
a reachable host. Browsers need the Pebble root
(`https://127.0.0.1:15000/roots/0`) and a resolver rule for `*.mewla.test`.
