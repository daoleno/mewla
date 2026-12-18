# Publisher setup for Plugins

**Revised 2026-10-02 after checking current public-client support.** Ordinary users install Mewla and connect accounts. They never run `oauth-configure`, register an app, choose callbacks or receive Mewla's shared client secret. Existing local operator configuration remains supported for that operator's own registrations; it is not the distributed product solution.

The committed GitHub publisher client is configured. Slack registration remains pending. GitHub repository ownership is not proof of ownership of other vendor accounts. No publisher-owned application registration or deployment is claimed; automatic protocol DCR is distinguished below.

## Smallest recommended product arrangement

| Service | End-user journey / public client capability | Publisher prerequisite | Return and credential ownership | Evidence and remaining dependency |
| --- | --- | --- | --- | --- |
| Linear | Connect → official account/workspace consent; automatic DCR, PKCE S256 | No manual app registration; daemon registers Mewla as public client | Fixed `mewla://plugins`; matching state/code goes through authenticated original-server channel; verifier/token remain daemon-side | Live metadata and a DCR probe accepted this URI. Real account consent remains unverified. |
| Notion | Connect → official MCP OAuth consent; advertised public DCR/PKCE | Automatic registration supported by current metadata; no manual publisher registration established as necessary | Fixed native URI accepted by real DCR; exact MCP resource binding | Official metadata now returns200; unauthenticated Streamable HTTP returns401 with the correct resource metadata challenge. Prior403 is not evidence of redirect incompatibility. Actual Mewla DCR accepted `mewla://plugins`, S256 and the exact MCP resource; official browser login loaded. Account grant/read/native return remain unverified. |
| GitHub | Connect → official device page; code entered on GitHub, no Mewla text input. Existing signed-in identity is a secondary explicitly consented import | Mewla-owned OAuth app, device flow enabled; **public client ID only** shipped in official release | No redirect/hosting. Daemon polls respecting interval/slow_down; token remains in daemon vault | Device flow docs verified. The public client ID is committed in `release/plugin-publishers.json`. Existing gh API can verify/import identity but is not first-time signup proof. |
| Slack | Connect → official workspace authorization with user scopes | Mewla-owned app with **PKCE enabled**, `https://connect.mewla.ai/plugins/return` and `mewla://plugins` registered, public distribution; **public client ID only** shipped | Relay URI + S256. The account service calls `oauth.v2.access` with the verifier and the app's client secret, for the exchange and every refresh; the daemon stores and rotates tokens. Public-client refresh tokens expire after 30 days | Current official PKCE guide and 2026-03-30 GA announcement confirm standard and directory apps can enable it. Registered 2026-10-18: app `A0CA39R2DS6` in workspace `T0CA7628ECC` (Mewla, owned by daodaoonline@gmail.com), Public distribution activated 2026-10-18. Consent page reached from a release-built daemon. |
| Custom MCP / OpenAPI | Separate advanced path with service endpoint and real service-specific prerequisites | Service owner | Explicit network trust and individual grants; automatic MCP registration when supported | Existing custom functionality retained. It is not a fallback for failed built-in onboarding. |

### Notion discovery diagnosis

Rechecked2026-10-02 against the official recommended `https://mcp.notion.com/mcp` transport. Both `/.well-known/oauth-protected-resource/mcp` and the root resource metadata return200, as does `/.well-known/oauth-authorization-server`. The path-specific resource is exactly the configured MCP URL; issuer is `https://mcp.notion.com`. Metadata advertises `/register`, token authentication `none`, and PKCE `S256`. An unauthenticated MCP initialize POST returns401 and a `WWW-Authenticate` resource-metadata URL matching the path-specific document. HTTP/1.1 requests with the daemon's JSON header and Go User-Agent also succeed. A separate read-only Go probe using the same direct checked-DNS dialing, HTTP/1.1, timeout and no-redirect transport settings reproduces200/200/401, without cookies, bearer credentials, proxies or alternate service endpoints.

The earlier403 is therefore a prior discovery/transport denial that is not reproducible in this recheck. Its original cause is unproven; discovery occurs before a client or redirect is submitted, so it cannot demonstrate rejection of `mewla://plugins`. The official [custom-client guide](https://developers.notion.com/guides/mcp/build-mcp-client) documents public dynamic registration and PKCE, but recommends HTTPS redirects in production and does not explicitly promise custom native schemes. Registration acceptance, official browser return and a granted read still need a later authorized check. No registration POST, consent request, credential reuse or vendor record was created during diagnosis. Do not assume another application's registered client is reusable or turn this uncertainty into an end-user callback form.

### GitHub: approved owner and concrete registration handoff

Approved owner is **daoleno**, not whichever other CLI identity is signed in on the machine. Never switch that production identity or register under it as a shortcut. If an accessible signed-in publisher browser is unavailable, the owner can complete the following in their own browser; no password/session/secret transfer is needed:

1. Check [existing OAuth apps](https://github.com/settings/developers) while signed in as daoleno. Reuse an appropriate Mewla registration if one exists.
2. Otherwise open [Register a new OAuth application](https://github.com/settings/applications/new):

| Field | Truthful value |
| --- | --- |
| Application name | Mewla |
| Homepage URL | `https://github.com/daoleno/mewla` |
| Description | Mobile-native control plane for coding agents. Connect GitHub accounts with user authorization. |
| Authorization callback URL | `http://127.0.0.1/` |
| Enable Device Flow | Enabled |
| Expire user access tokens | Keep enabled |
| Owner | daoleno |

The form's loopback callback is unused by device flow. GitHub supports literal loopback callbacks; this does not require a daemon listener or hosted callback. Do not invent a Mewla domain/privacy policy to fill a new requirement. Return **only the public Client ID**, never a client secret or token.

Product release engineering stores it in `release/plugin-publishers.json`. `scripts/plugin-publisher-flags.py` validates public-only fields and the approved owner, and emits Go linker flags consumed by both `build-mewla-local.sh` and all three `build-daemon-linux.sh` targets. `go run ./cmd/mewla-dev` runs the same validator on every daemon rebuild; missing/invalid configuration fails the rebuild. Restart the dev runner after updating its own source. Pending IDs may remain null and appear unavailable in the app. The release workflow requires a real configured GitHub ID before building/publishing release artifacts; no public release/tag is created by this preparation. Unknown/secret fields and unsafe linker characters are rejected. End users do not run `oauth-configure`.

GitHub now defaults new OAuth apps to expiring tokens. Device-issued refresh uses the public Client ID without a secret, as documented by GitHub. The daemon must retain expiry and rotating refresh tokens in its vault and show reconnect when the grant expires. GitHub `repo` is a broad vendor scope; daemon read/write capability enforcement remains separate. Existing signed-in import is a secondary flow and does not prove first-time device authorization.

### Slack release artifact

Import/review `docs/internal/plugins-slack-manifest.json` in the confirmed Slack publisher account. Enabling PKCE marks the app public and is a one-way setting except via Slack support. Register `https://connect.mewla.ai/plugins/return`, which daemons after 0.2.26 use and which forwards the result to `mewla://plugins`, and keep `mewla://plugins` for daemons from 0.2.26 and earlier. Request user scopes `channels:read`, `channels:history`, `groups:read`, `groups:history`, `im:read`, `im:history`, `mpim:read`, `mpim:history`, `search:read` and `files:read` (added to the app 2026-11-19), `users:read` (names people; add it to the app before releasing a daemon that asks for it: without it every new Slack connect fails at consent), with `chat:write` and `files:write` (to send files; add it to the app before releasing a daemon that asks for it) requested only for the changes group. No bot scopes. Ship only `connections.SlackPublicClientID` in daemons. The client secret lives only in the account service (`MEWLA_ACCOUNT_SLACK_CLIENT_SECRET`, from `~/.config/mewla-remote/slack-client-secret`): Slack renews a rotating token issued to an https redirect only with it. Keep token rotation on: a custom-scheme redirect forces it, an https redirect doesn't. Refresh tokens for PKCE apps expire after 30 days. Mewla's adapter handles rotation and surfaces reconnect on expired authorization.

This removes the earlier proposed Slack HTTPS/static handoff. The earlier advice to disable Slack token rotation was incorrect and is superseded by this document.

## Decisive flow changes

| Before | After | Why |
| --- | --- | --- |
| Add plugin → Connect account → nickname/token/client/callback form | Select service → meaningful permission groups → official Connect | Service is the plugin; app registration belongs to product. |
| Pending account rows created before consent | Expiring connection separate from account catalog | Cancel, deny and retry do not accumulate unusable accounts. |
| Raw methods, schemas, switches/history lead detail | Useful capabilities first; accounts, permissions and diagnostics in separate detail | Users can understand what they connected. |
| Browser return needs refresh/reachable private daemon | Fixed native callback with original-flow/current-server binding, automatic status checks | No daemon exposure or callback typing. |
| GitHub token entry | Preview verified existing identity and explicitly consent to import; official device flow for first-time accounts | Existing reuse is separate from first-time signup. |

Sources checked 2026-10-02: [Slack PKCE](https://docs.slack.dev/authentication/using-pkce), [Slack PKCE GA](https://docs.slack.dev/changelog/2026/03/30/pkce), [Slack token API](https://docs.slack.dev/reference/methods/oauth.v2.access), [Google Android authorization](https://developer.android.com/identity/authorization), [Google installed-app constraints](https://developers.google.com/identity/protocols/oauth2/native-app), [GitHub device flow](https://docs.github.com/en/apps/oauth-apps/building-oauth-apps/authorizing-oauth-apps#device-flow), [Linear MCP](https://linear.app/docs/mcp), [Notion MCP](https://developers.notion.com/guides/mcp/get-started-with-mcp), [Claude connector journey](https://support.claude.com/en/articles/11175166-getting-started-with-custom-connectors-using-remote-mcp).

## Registration handoff (2026-10-05)

### Slack: five steps

1. Open <https://api.slack.com/apps>, **Create New App → From a manifest**.
2. Select the publisher workspace, then **Next**.
3. Select **JSON**, paste [plugins-slack-manifest.json](plugins-slack-manifest.json), then **Next**.
4. Review and **Create**. In **OAuth & Permissions**, verify PKCE, `mewla://plugins`, and user scopes `channels:read`, `channels:history`, `groups:read`, `groups:history`, `im:read`, `im:history`, `mpim:read`, `mpim:history`, `search:read`, `files:read`, `users:read`, `chat:write`, `files:write`. A daemon asking for a scope the app lacks fails every new Slack connect at consent, so add a scope here before releasing a daemon that asks for it. No bot scopes. The app requests `chat:write` only when the user enables changes. PKCE is a one-way setting; native tokens rotate and refresh authorization expires after 30 days.
5. Copy **Basic Information → App Credentials → Client ID** and the selected workspace's `T…` ID. Set the `slack` object in `release/plugin-publishers.json` to `{"workspace_id":"T…","client_id":"…"}`. Rebuild/restart the daemon. Copy **Client Secret** into `~/.config/mewla-remote/slack-client-secret` (0600) on the deploying machine and deploy the account service; daemons never get it. Other workspaces can install it only after **Manage Distribution → Activate Public Distribution**, which needs the https redirect above.
