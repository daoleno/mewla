# iOS CI and release automation

Mewla deliberately uses two different Apple artifacts because CI validation and end-user distribution have different signing and trust requirements.

| Path | Trigger | Signing | Artifact | Intended use |
| --- | --- | --- | --- | --- |
| iOS native CI | release tag push or manual `ci.yml` dispatch | none | `Mewla.app` for Apple Silicon iOS Simulator | Compile/link validation on macOS; not installable on an iPhone |
| iOS signed production | dispatched by `release-artifacts.yml` once a release is published and the repository variable `MEWLA_ASC_APP_ID` names the app's record, or manual `workflow_dispatch` with `app_identity=production` (default) | `apple-release` environment (Mewla's own Apple team, `79Z33YB7DZ`) | `Mewla` / `ai.mewla` App Store Connect IPA | TestFlight group `Mewla`, then the App Store |
| iOS signed Preview | dispatched by `release-artifacts.yml` once a release is published, or manual `workflow_dispatch` with `app_identity=preview` | `app-store-connect-preview` environment (the friend's team, `HD84J3DJ2B`) | `Mewla` / `com.daoleno.mewla.preview` App Store Connect IPA | TestFlight group `Mewla Preview`, kept until its testers have moved to `ai.mewla` |
| Android release | release tag push or the release workflow's dispatch; manual reviewed recovery/build | Android release keystore | arm64 signed APK | Direct sideload and automated GitHub Release attachment |

A Simulator `.app` is the correct CI product: it proves the xcodegen project, Swift/C++, the Ghostty XCFramework, and the final app link without granting CI access to Apple signing credentials. It only runs in a compatible Simulator.

An iPhone build must be signed and provisioned. App Store distribution IPAs are delivered through App Store Connect and TestFlight; attaching one to a GitHub Release would suggest it can be installed like the Android APK, which is not true. The signed workflow stores the verified IPA briefly as a GitHub Actions workflow artifact for diagnostics, but it never attaches the IPA to a GitHub Release.

## Unsigned macOS CI

The `ios` job in [`.github/workflows/client.yml`](../.github/workflows/client.yml) runs on the Apple Silicon `xcode-27` image on a push to `main` that touches `client/` and on manual dispatch. It:

1. validates the shared Android/iOS native contract, then restores, or builds when the cache misses, and verifies the pinned `native/terminal-vt/libs/ios/GhosttyVt.xcframework` device and Simulator slices through the shared `ios-native` action, whose caches only `native-cache.yml` on `main` saves;
2. installs NSH and its iOS framework and generates the Xcode project with xcodegen;
3. builds the unit tests, then boots an iPhone Simulator and runs them on it (the host and the terminal), ad hoc signed;
4. checks that every pet image the app names is in the app the tests ran in (its client/ui bundle is the same `nsh build --release` in every configuration).

The boot waits for the test build: a runner's first boot is minutes of CPU, and a compile beside it took 8 min instead of about 1. Until 11-16 the job also built the Release app and launched it for a first-run screenshot that nothing checked (3.5–9 min); the signed Release app is built by `ios-release.yml` on each release.

This job contains no Apple credentials. The Linux `client` and `client-ui` jobs of `ci.yml` keep core tests, `nsh check` and `nsh test` on every push; none of them is a substitute for this macOS compile/link job.

Because pushes to `main` do not compile iOS, an iOS compile break that skipped a pull request is caught at release time by the signed archive in [`ios-release.yml`](../.github/workflows/ios-release.yml), which runs on every release before any IPA is exported or uploaded.

The optional [`native-libs.yml`](../.github/workflows/native-libs.yml) workflow uses the same canonical iOS build script and artifact layout only when manually requested. Its redundant release tag trigger was removed; release workflows build and verify the required native outputs themselves.

## Signed release and TestFlight

The [`.github/workflows/ios-release.yml`](../.github/workflows/ios-release.yml) workflow is dispatched by `release-artifacts.yml` once a release is published (every check of the release passed), with `destination=testflight`: `app_identity=preview` always, and `app_identity=production` too once the repository variable `MEWLA_ASC_APP_ID` names the `ai.mewla` record; a bare tag push no longer starts it. Before Apple credentials are used, it checks out the immutable tag, requires strict `vX.Y.Z` or `vX.Y.Z-beta.N` syntax and an annotated tag object, proves the tag version equals the tracked version (`client/ui/nsh.json`), proves the tag resolves to checked-out HEAD, proves that commit is already on `origin/main`, and runs the tracked identity checks. It derives `CFBundleVersion` from that version (`scripts/lib/release_identity.py`) and enters the identity's Environment (`apple-release` for production, `app-store-connect-preview` for Preview). The run's title (`iOS signed release vX.Y.Z preview testflight`) is how `scripts/released.py` finds it. After Apple accepts the upload, export compliance is set on the build; while Apple's reads have not caught up and `PATCH /builds/<id>` answers 404 (v0.4.60, 12-08, run 48070515747) the uploader looks the build up again and retries until its deadline. The uploader helper is checked out separately at the immutable workflow revision so manual recovery of an older app ref still receives reviewed idempotency behavior. The workflow has `contents: read` and creates no tag or release.

Manual dispatch remains available for both Preview and Production and for both `artifact-only` and `testflight` destinations. It selects either the `apple-release` Environment (Mewla's own team) or the isolated `app-store-connect-preview` Environment (the friend's team) so repository maintainers can add required reviewers or deployment restrictions.

Required dispatch inputs:

| Input | Meaning |
| --- | --- |
| `ref` | Explicit branch, tag, or full commit SHA to check out |
| `build_number` | Optional manual positive `CFBundleVersion`, greater than the builds already uploaded for the selected app identity and marketing version; empty, and on automatic Preview release runs (which accept no free-form value), it is the number derived from the version |
| `app_identity` | Closed choice: `production` (default) or `preview`; it atomically selects the iOS identity contract, including the bundle ID, artifact name, manifest identity, and protected GitHub Environment |
| `destination` | `artifact-only` (default) or `testflight` |

The app is the NSH client's iOS host: `client/scripts/fetch-nsh.sh --ios` installs the pinned NativeShell framework, `client/scripts/ios-project.sh` generates `client/ios/Mewla.xcodeproj` with xcodegen, and `xcodebuild` archives the `Mewla` scheme. The identities are production `ai.mewla` (the same id as the Android package, on Mewla's own Apple team) and Preview `com.daoleno.mewla.preview` (the friend team's TestFlight app) (`scripts/lib/release_identity.py`), passed to `xcodebuild` as `MEWLA_APP_ID`, from which the extension (`<bundle>.live`) and App Group (`group.<bundle>`) follow. The workflow does not accept a free-form display name or bundle ID; the workflow default is canonical production, and both install as `Mewla`.

The version is `client/ui/nsh.json` `version`. The marketing version is that version without `-beta.N`, and `CFBundleVersion` follows from it by the rule in [CI release](ci-release.md): `X·1 000 000 + Y·10 000 + Z·100 + 99` for `X.Y.Z`, `+ N` for `X.Y.Z-beta.N` (0.3.2 is build 30299), above every build the Expo app uploaded (140 at 0.3.1). `client/ios/project.yml` carries both values for local builds, plus `MEWLA_APP_VERSION` (the version itself, `-beta.N` included); release preparation moves them with the version, and the release passes them to `xcodebuild` as `MARKETING_VERSION`, `CURRENT_PROJECT_VERSION` and `MEWLA_APP_VERSION`, which apply to the app and its extension alike.

**One TestFlight train that stays open.** A TestFlight build's marketing version is its train. Beta App Review fully reviews only a train's first build ([TestFlight overview](https://developer.apple.com/help/app-store-connect/test-a-beta-version/testflight-overview): "A review is required only for the first build. Subsequent builds may not require a full review."), and Apple refuses an upload at or below a version that has gone to App Store review (ITMS-90062 / ITMS-90186: "must contain a higher version than that of the previously approved version"). While both used one build, nearly every App Store submission closed the train and the next release waited for a full review. So each production run sends `ai.mewla` to Apple twice, with the same build number (Apple lets iOS repeat one in another version, [TN2420](https://developer.apple.com/library/archive/technotes/tn2420/_index.html)):

- **TestFlight's build**, under the next `X.9.0` above the release and above everything the App Store has: `0.9.0` for every release below 0.9.0, then `1.9.0`. No App Store version reaches it, so it stays open; later builds pass in minutes. Moving to the next one costs one full review.
- **The App Store's build**, under the release's own version, archived and uploaded last. It joins no beta group. A beta has none, and neither has an older release run again, which Apple would refuse. If Apple refuses the upload, the run ends red, TestFlight already has its build, and the store takes the next release instead.

**Choose the TestFlight train and the App Store version** ([`scripts/testflight-train.py`](../scripts/testflight-train.py)) asks App Store Connect before anything is built and prints both. A version in any state past `PREPARE_FOR_SUBMISSION` counts as gone to review, so an approval landing mid-run cannot refuse the upload. [`scripts/ios-archive.sh`](../scripts/ios-archive.sh) builds either one. An artifact-only build keeps the full `X.Y.Z`.

Up to 0.5.16 one build served both, so older builds sit on trains named after a release (0.5.16 is `0.5.13 (51699)`).

**The Preview's train.** `com.daoleno.mewla.preview` is never sold, so its train is one pinned line, `MEWLA_TESTFLIGHT_VERSION` in `client/ios/project.yml` (`release_identity.py testflight_version`): the `X.Y.Z` of the minor's first iOS release, `0.5.0` for 0.5.x. On a minor bump `scripts/prepare-release.py` opens the next one with that release, and `verify-release-identity.sh` fails a train of another minor.

What a tester sees: TestFlight and iOS Settings › General › About show only Apple's fields, so 0.5.17 reads `0.9.0 (51799)` there. The App Store shows `0.5.17`. Inside Mewla the version is always the release, `0.5.17`: About, What's New and the computer's devices list read the bundled `client/ui/nsh.json`; the update hint and crash logs read Info.plist `MewlaVersion` (`MEWLA_APP_VERSION`), never `CFBundleShortVersionString`. The archive step checks `MewlaVersion` equals the version. TestFlight tooling (`testflight-available-build.py`, `testflight-review-queue.py`, `testflight-review-state.py`) names a build by its build number (`release_identity.version_of_code`: 51799 is 0.5.17), so its summaries read `0.5.17 (51799, TestFlight 0.9.0)`. TestFlight shows the highest marketing version as the newest, so a train must never sort below a build still live under an older scheme: the queue's summary lists any such build ("Listed above the newest build in TestFlight"). A manual `build_number` overrides the build number for recovery/testing. IPA verification and the release manifest use the resolved packaged iOS value. Preview TestFlight runs also pass `MEWLA_IOS_DISTRIBUTION=testflight` (Info.plist `MewlaDistribution`, checked in the archive); every other build is `none`.

The workflow fails before building if an input or required signing secret is absent, including the extension's profile: the client always embeds the Live Activity / widget extension. After the XCFramework and generated project, it imports signing material into a temporary keychain, validates both provisioning profiles' team, bundle identifier (`<bundle>` and `<bundle>.live`), App Group, expiration, distribution entitlements, and TestFlight eligibility, archives the app with each target on its own profile (`MEWLA_APP_PROFILE`, `MEWLA_LIVE_PROFILE`), exports exactly one IPA, verifies its display name, bundle ID, marketing version, build number, and code signature, and uploads it with a SHA-256 file and source/build manifest as a 14-day workflow artifact. The app's client/ui source map stays out of the IPA and is kept for 90 days as `<artifact name>-symbols-<build number>`, for `nsh symbolicate` on a minified JS stack the app reports.

When `destination=testflight`, the workflow uploads that same IPA through Apple's official App Store Connect Build Upload API. It creates a build-upload reservation, uploads every Apple-specified byte range to its temporary URL with the returned headers, commits the IPA's streamed MD5 file checksum, and waits for the build upload to become `COMPLETE` or `FAILED`. Preview first looks up both the exact processed build and its marketing-version/build-number upload reservation; if either has completed, a rerun resumes post-processing instead of creating a duplicate upload. An ambiguous identity or an existing incomplete/failed reservation stops for recovery rather than risking another upload. It then waits for the build resource to become `VALID`, records that Mewla uses no non-exempt encryption, requires and attaches the identity's exact public beta group (`Mewla` for `ai.mewla`, `Mewla Preview` for the Preview; `release_identity.py ios_beta_group` / `ios_preview_beta_group`), and hands the submission to the review queue below. Apple still controls review and tester availability; the workflow does not submit the app for App Review.

One build of each version is in Beta App Review at a time ([Apple](https://developer.apple.com/help/app-store-connect/test-a-beta-version/invite-external-testers): "You can only have one build of each version in review at a time."), and a build in review is never expired: a new submission would start Apple's review clock again, so releasing often would keep iPhones on an old build. The upload therefore leaves the build `VALID` and in its beta group but unsubmitted, and `scripts/testflight-review-queue.py` decides: while a build of the same version is `WAITING_FOR_REVIEW` / `IN_REVIEW` (external state `WAITING_FOR_BETA_REVIEW` / `IN_BETA_REVIEW`) it changes nothing and the new build waits; otherwise it submits the newest waiting build (`READY_FOR_BETA_SUBMISSION`, in the group, newer than every submitted build). Builds a newer one of the same version superseded before they were ever submitted are expired (`PATCH /v1/builds/{id}` with `expired: true`); approved, in-review and rejected builds, and everything at or below the newest approved build, are never touched. The release runs it right after the upload, and **iOS TestFlight review** ([`ios-testflight-review.yml`](../.github/workflows/ios-testflight-review.yml)) runs it again whenever App Store Connect reports a build event of either app (see [App Store Connect webhook](#app-store-connect-webhook)), so the newest waiting build is submitted as soon as the previous review ends; the same run then publishes the availability manifest. A daily run at 03:47 UTC is the safety sweep for a missed delivery; dispatching it by hand (`gh workflow run ios-testflight-review.yml`) does the same at once. Dispatch the workflow with `dry_run` to see what it would do. The job summary lists each action and Apple's HTTP status, and a refusal fails the step. The manual post-process workflow ends with the same step.

If a Beta App Review submission returns HTTP 5xx, the queue checks that exact build for a review. An accepted or approved submission needs no second POST. Otherwise it waits ten minutes and reads the queue again before each of at most three retries. Only the same build, still eligible, can be retried. A changed target or exhausted retries leaves the failure visible. This does not retry uploads or expiration requests.

The release runs the uploader and the queue from a sparse checkout of the workflow's own commit (`.release-automation`), so that checkout lists every file they load (`scripts/lib/release_identity.py` too: v0.4.9 uploaded and then failed here without it); `scripts/tests/test_sparse_checkout_scripts.py` runs each sparse-checked script from a tree holding only its list.

If upload succeeds but a later App Store operation fails, the manual `iOS TestFlight post-process` workflow resumes the existing Preview build by marketing/build number without rebuilding or uploading a duplicate IPA. It reads the same `MEWLA_ASC_PREVIEW_APP_ID` variable as the signed release workflow; neither workflow may fall back to Production or the old Zen record when that Preview variable is missing. Both workflows reject missing or nonnumeric app IDs before using Apple credentials. An export-compliance HTTP 409 is accepted only after a fresh exact-build query proves that `usesNonExemptEncryption` already equals the required `false`; every other 409 remains fatal.

The signed release job caches only checksum-pinned Zig/Ghostty sources and verified unsigned Ghostty XCFramework output. Keys include runner architecture, Xcode toolchain, native lock, and relevant build inputs; verification still runs after every native-output restore. It intentionally does not cache Xcode DerivedData: signed archive intermediates are large and identity-sensitive, and safe invalidation would erase most benefit. Certificates, profiles, keychains, API keys, archives, and signed IPAs are never cached.

Each identity authenticates with its own key. Mewla's own team uses a **Team API Key** (Admin; `MEWLA_ASC_KEY_ID`, `MEWLA_ASC_API_KEY_BASE64` and its issuer `MEWLA_ASC_ISSUER_ID`): the scripts take `--issuer-id` and sign short-lived ES256 JWTs with `iss`, `aud=appstoreconnect-v1` and no `sub`. The Preview keeps the friend team's **Individual API Key** (`ZEN_ASC_*`, no issuer): `sub=user` and no `iss`. A Team key is also what notarizes Mewla for Mac (Apple: Individual keys cannot use `notarytool`). Nothing invokes `altool`. The presigned binary-upload URLs do not receive the JWT. Every request is signed anew (10-minute token). App Store Connect sometimes answers a valid token with 401 `NOT_AUTHORIZED` (seen on the Preview's Individual key, often after holding the request for up to a minute), so a 401 is sent again with a new token after 2, 5 and 10 s before it fails the step. A 429 waits as long as its Retry-After says (5, 15, 30 s without one), up to three times, and fails at once when Apple asks for more than 120 s. A read (`GET`) that Apple answers with a server error (5xx), or whose connection breaks, is sent again after 5, 15 and 30 s before it fails the step; a submission, any other change and an upload are sent once, because Apple may have carried them out although the answer was lost. Each 401, 429 or 5xx, each request slower than 10 s and a closing request count with the key's last `X-Rate-Limit` go to the step log. The review queue reads each live build's external state and review in batches of 50 build ids (`filter[build]`) instead of once per build: a `/builds` list fills `buildBetaDetail` for only 50 builds (120 of the Preview's 170 came back `data: null` on 2026-12-14), so the rest are looked up together.

Apple Transporter 4.2 also supports uploading an `.ipa` with `-assetFile` and authenticating with the same JWT through `-jwt`. Mewla does not use Transporter in GitHub-hosted CI because the official [`macos-15` runner inventory](https://github.com/actions/runner-images/blob/main/images/macos/macos-15-Readme.md) does not guarantee `iTMSTransporter`, and GitHub's [runner-images request to add Transporter](https://github.com/actions/runner-images/issues/13389) was closed as not planned. A probe-only Transporter workflow would therefore fail on valid hosted runners, while noninteractive installation is not a stable runner contract. This is a runner-availability decision, not a claim that Apple lacks an official tool. See Apple's [Transporter User Guide 4.2](https://help.apple.com/itc/transporteruserguide/en.lproj/static.html) and [Upload builds](https://developer.apple.com/help/app-store-connect/manage-builds/upload-builds/).

## App Store Connect webhook

The TestFlight pipeline runs on App Store Connect's events: tag → release → upload (the queue submits it at once when no review is open) → App Store Connect webhook → **iOS TestFlight review** (queue, then the signed availability manifest) → the app's update hint.

- App Store Connect's webhook "Mewla TestFlight pipeline" on the `ai.mewla` app (6846463285, registered with the own team's key and `--issuer-id`; since 2026-12-13) sends `BUILD_UPLOAD_STATE_UPDATED`, `BUILD_BETA_DETAIL_EXTERNAL_BUILD_STATE_UPDATED` and `APP_STORE_VERSION_APP_VERSION_STATE_UPDATED` ([webhook events](https://developer.apple.com/documentation/appstoreconnectapi/webhook-events)) to the receiver, and so does the Preview's (app 6821246662, since 2026-12-25), signed `x-apple-signature: hmacsha256=<hex HMAC-SHA256 of the body>` with the webhook's secret.
- The receiver, [`scripts/asc-webhook/receiver.mjs`](../scripts/asc-webhook/receiver.mjs), served by the Cloudflare Worker `worker.mjs` (`mewla-asc-webhook` on the account that holds mewla.ai, `https://mewla-asc-webhook.daoleno.workers.dev/app-store-connect`). It verifies the signature over the raw body before reading it, then dispatches `ios-testflight-review.yml` on `main` (`workflow_dispatch`, input `asc_event`) for a beta-state change, an App Store version state change or an upload that reached `COMPLETE`. A ping or any other event is answered 200 and starts nothing; a refused dispatch is answered 502 so App Store Connect's delivery log shows it. `workflow_dispatch` rather than `repository_dispatch` keeps its GitHub token to **Actions: read and write** on `daoleno/mewla` alone (`repository_dispatch` needs Contents: write).
- Secrets live only in the Worker: `ASC_WEBHOOK_SECRET` and `ASC_WEBHOOK_SECRET_OWN` (random, each also given to App Store Connect; a delivery signed with either verifies, and both apps' webhooks use the second; the review workflow it dispatches covers both apps) and `GITHUB_TOKEN` (a fine-grained token: repository `daoleno/mewla`, permission Actions: read and write).
- [`scripts/asc-webhook/register.py`](../scripts/asc-webhook/register.py) creates or updates the webhook through the App Store Connect API (`/v1/webhooks`, with the app's API key; `--issuer-id` for a Team key), `--ping` sends a test event (`/v1/webhookPings`) and prints the newest deliveries with the receiver's HTTP answer.
- The Preview's key lives only in GitHub (environment `app-store-connect-preview`), so its webhook was registered by a one-off run of `register.py` there, from a branch of `ios-testflight-review.yml`, with the secret as an environment secret for that run only.
- [`scripts/asc-webhook/setup.sh`](../scripts/asc-webhook/setup.sh) does all of it in one go: deploys the Worker with wrangler, generates the webhook secret, stores it (with `GITHUB_TOKEN` when `GITHUB_DISPATCH_TOKEN` is set), registers the webhook and pings it. Run it once per app: with the Preview's API key, and with the own team's Team key and `--issuer-id` for `ai.mewla` (which stores `ASC_WEBHOOK_SECRET_OWN`). Run it on a machine with the key, with `CLOUDFLARE_API_TOKEN` for the account that holds mewla.ai (template "Edit Cloudflare Workers") and `GITHUB_DISPATCH_TOKEN` in the environment.
- Tests: `node --test scripts/asc-webhook/receiver.test.mjs` (Apple's documented signature vector, refusals, dispatch shape), run with the scripts suite by `scripts/tests/test_asc_webhook.py`.

If the receiver is down or a delivery is lost, the daily sweep still submits and publishes within a day; App Store Connect's delivery log (`register.py --ping` prints it) shows failed deliveries.

## App Store

Each stable release's production build becomes the next App Store version of `ai.mewla` by itself (`scripts/app-store-release.py`, the last App Store Connect step of **iOS TestFlight review**):

- **What goes.** The newest published stable release whose build App Store Connect has processed. "What's New" is the English text of `release-notes/<version>.json` for every release since the one on sale, newest first, without lines that name Android. Apple releases it on approval (`AFTER_APPROVAL`). The subtitle, promotional text, keywords, description and pictures are the repository's, from [`docs/internal/app-store-listing`](internal/app-store-listing/listing.md), written into the new version before it is sent; `--dry-run` checks them against Apple's limits. The review notes carry over from the version before, and the script uploads the demo video. A version that lacks one is not sent.
- **One in review.** Nothing with Apple is withdrawn or changed. Releases made meanwhile wait, and the newest goes when the review ends.
- **Version number.** The release's own version, from its own App Store build (above, "One TestFlight train that stays open"). TestFlight's build of the open train is never sold: Apple would then take no version below that train again. Releases up to 0.5.16 were sold under their train (0.5.11 as 0.5.9).
- **Rejection.** The version is held. Apple's API does not give the reason: read it in App Store Connect › Mewla AI › App Review. Once it is fixed (usually by a new release), run `scripts/app-store-release.py … --resubmit` with the team key; it puts the newest release into the rejected version and sends it back.
- **The reviewer's video.** Apple carries texts and screenshots over to a new version, not the review attachment: the script uploads [`scripts/app-store/mewla-review-demo.mp4`](../scripts/app-store/mewla-review-demo.mp4) each time. When the app's first run or the pages it shows change, record it again and commit it. The review note carries over and names the video's length ("Attached video (41 s"): the script writes the length of the video it uploads, and nothing else in the note.
- **To correct in the review note at the next submission.** Checked 2026-12-23, by hand in App Store Connect › App Review: step 3 names a button the first screen no longer has ("Mewla already running? Scan its code"; it is **Scan the code** now). The length must read 57 s, not 41 s: the script does that one. Delete this line once both are right.
- **Holding it.** `gh variable set MEWLA_APP_STORE_HOLD --body "why"` makes and fills the next version but does not send it (something needs the account holder first, such as an App Privacy answer, which only the App Store Connect web page changes). `gh variable delete MEWLA_APP_STORE_HOLD` and one run of the workflow send it.
- **No TestFlight hints.** Both of `ai.mewla`'s builds are built with `MEWLA_IOS_DISTRIBUTION=app-store`: they never offer a newer TestFlight build. Only the Preview does.
- **Status.** `scripts/released.py --tag vX.Y.Z` prints the App Store line from the run's `app-store-status` artifact, and never fails on it. `--dry-run` shows what would be sent; `--watch` prints what Brain's Trigger compares.

## GitHub Environments and secrets

Each identity has its own protected Environment; GitHub exposes only the one `app_identity` selects, so the two teams' material is never combined. Values must be base64-encoded without being committed or printed. The workflows read the own team's `MEWLA_*` name and fall back to the Preview's original `ZEN_*` name (`${{ secrets.MEWLA_X || secrets.ZEN_X }}`): inside one Environment only one of the two exists.

| `apple-release` (own team) | `app-store-connect-preview` (friend's team) | artifact-only | TestFlight | Purpose |
| --- | --- | --- | --- | --- |
| `MEWLA_APPLE_DISTRIBUTION_P12_BASE64` | `ZEN_APPLE_CERTIFICATE_BASE64` | yes | yes | PKCS#12 with the Apple Distribution certificate and its private key |
| `MEWLA_APPLE_DISTRIBUTION_P12_PASSWORD` | `ZEN_APPLE_CERTIFICATE_PASSWORD` | yes | yes | PKCS#12 password |
| `MEWLA_APPLE_APP_PROFILE_BASE64` | `ZEN_APPLE_PROVISIONING_PROFILE_BASE64` | yes | yes | App Store profile for the exact bundle ID (`ai.mewla`; `com.daoleno.mewla.preview`) |
| `MEWLA_APPLE_LIVE_PROFILE_BASE64` | `ZEN_APPLE_LIVE_PROVISIONING_PROFILE_BASE64` | yes | yes | App Store profile for `<bundle>.live` |
| `MEWLA_APPLE_TEAM_ID` (variable) | `ZEN_APPLE_TEAM_ID` | yes | yes | Team identifier, cross-checked against both profiles: production must not be `HD84J3DJ2B`, Preview must be |
| `MEWLA_ASC_KEY_ID` | `ZEN_ASC_KEY_ID` | no | yes | App Store Connect API key ID |
| `MEWLA_ASC_API_KEY_BASE64` | `ZEN_ASC_API_KEY_BASE64` | no | yes | Base64 of the key's `.p8` |
| `MEWLA_ASC_ISSUER_ID` | — | no | yes | The Team key's issuer ID (an Individual key has none) |
| `MEWLA_MAC_DEVELOPER_ID_P12_BASE64` / `_PASSWORD` | same names (the friend team's Developer ID, what Mewla for Mac ships with today) | — | — | Mewla for Mac's Developer ID Application identity (`macos-release.yml`) |

The App Store Connect app IDs are repository variables, so the release and the review workflow can tell whether an app is set up: `MEWLA_ASC_APP_ID` (the `ai.mewla` record; while it is empty nothing dispatches or reviews production) and `MEWLA_ASC_PREVIEW_APP_ID` (the `com.daoleno.mewla.preview` record; the pre-rename record `6790486708` belongs to `com.daoleno.zen.preview` and cannot receive Mewla builds). A missing ID never falls back to the other app's. Do not put the key, JWT, P12, or passwords in variables.

Apple secrets are scoped to the validation and specific signing/upload steps rather than the whole job. The workflow writes the decoded API key only to a mode-`0600` file under `runner.temp`. Its `always()` cleanup step deletes that exact file along with the temporary keychain, certificate, provisioning profile, and installed profile. GitHub still controls runner disposal and workflow-artifact retention.

## Mewla's own Apple team (79Z33YB7DZ)

The owner's Individual membership (seller "Zhang Yulong"), set up 2026-12-12 almost entirely through the App Store Connect API with the Admin Team key:

1. App IDs `ai.mewla` and `ai.mewla.live`, both with Push Notifications and App Groups (`POST /v1/bundleIds`, `/v1/bundleIdCapabilities`).
2. App Group `group.ai.mewla`, attached to both App IDs, and the App Store Connect app record for `ai.mewla` (SKU `mewla-ios`): the public API has neither (no app-group resource, no `POST /v1/apps`), so these were made in the developer portal and App Store Connect.
3. An Apple Distribution certificate from a new key (`POST /v1/certificates`), and an App Store profile per App ID made after the group was attached (`POST /v1/profiles`, type `IOS_APP_STORE`).
4. The `apple-release` Environment (table above), and `MEWLA_ASC_APP_ID` set to the record's numeric ID.
5. The public external TestFlight group `Mewla` on that app.

Certificate/profile rotation is a manual prerequisite. Expired or mismatched material fails with a named validation error before archive/export.

## Temporary friend-account Preview setup

The Preview App ID and app record belong to the friend's Apple team; they do not rename, transfer, or replace the canonical `Mewla` record. After the team invitation is accepted, an authorized person on that team must:

1. Confirm the Apple Developer Program membership and current agreements are active. Apple requires the latest agreement before an app record can be created.
2. Register the explicit App ID `com.daoleno.mewla.preview` in Certificates, Identifiers & Profiles.
3. In App Store Connect, create a new iOS app record for the exact bundle ID `com.daoleno.mewla.preview` (the existing `Zen — Coding Agents` record is bound to the old `com.daoleno.zen.preview` bundle), then store its app ID in `MEWLA_ASC_PREVIEW_APP_ID` and create the `Mewla Preview` TestFlight group. App Store Connect record naming is separate from the installed `CFBundleDisplayName`, which remains `Mewla`. Apple requires the app record before the first upload. Account Holder, Admin, or App Manager can create it when setup is necessary.
4. Create or supply an Apple Distribution certificate (including its private key in a password-protected `.p12`) and create an App Store distribution provisioning profile for `com.daoleno.mewla.preview`. Apple limits distribution-certificate creation to the Account Holder or Admin; another authorized team member may be given the resulting signing material through an approved secure channel.
5. For `destination=testflight`, create an Individual App Store Connect API key for a user on the same account who can upload this app. Store its key ID and the one-time `.p8` download; an Individual key has no issuer ID. For `artifact-only`, no API-key secrets are needed.
6. Create the protected GitHub Environment `app-store-connect-preview`, add the generic secrets from the table above using only friend-team values, and restrict deployment to trusted branches/reviewers as appropriate. Do not modify `app-store-connect`.
7. The normal first-party `Release reviewed version` workflow checks that `main` passed CI, prepares and verifies the explicit app version, Android `versionCode` and independent unused iOS build number, then atomically advances `main` and the annotated tag, and dispatches `release-artifacts.yml`. Once that run has sent Android out, its `ios-ahead` job (for a beta, `ios-testflight` after publication) dispatches `iOS signed release` at the tag with the derived build number, `app_identity=preview`, and `destination=testflight`. For manual testing or recovery, dispatch `iOS signed release` with the same exact annotated tag and tracked unused build number, or another reviewed unused positive build number when the tracked one cannot be reused. Production remains manual.

   The release notes are written from the commits when the release is published and carry no iOS identity or review status. See [Release notes](ci-release.md#release-notes).

Apple's current references are [Generating tokens for API requests](https://developer.apple.com/documentation/appstoreconnectapi/generating-tokens-for-api-requests), [Build uploads](https://developer.apple.com/documentation/appstoreconnectapi/build-uploads), [Add a new app](https://developer.apple.com/help/app-store-connect/create-an-app-record/add-a-new-app/), [Upload builds](https://developer.apple.com/help/app-store-connect/manage-builds/upload-builds/), [Roles and access](https://developer.apple.com/help/account/access/roles), and [Certificates overview](https://developer.apple.com/help/account/certificates/certificates-overview).

An invitation alone is not sufficient for CI: the exact role and Certificates, Identifiers & Profiles access must permit the assigned work. If the invited operator lacks certificate/App ID/profile or app-management permissions, the friend's Account Holder or Admin must perform those Apple-side steps. The repository workflow intentionally does not create Apple resources or testers.

## Live Activity and widget extension

The Dynamic Island, Lock Screen Live Activity and home-screen widgets are one WidgetKit extension, `MewlaLiveWidgets`, embedded in the app. It lives in `client/ios/LiveExtension` and is always built: every release archive has a second signed target and both targets are signed into the App Group, so every run needs the steps below for its identity.

Production (`ai.mewla`) has its extension App ID, group and both profiles from the start (above). For the Preview (production's equivalents are `ai.mewla.live` and `group.ai.mewla`), an authorized member of the owning team had to:

1. Register the explicit App ID `com.daoleno.mewla.preview.live` (the extension).
2. Register the App Group `group.com.daoleno.mewla.preview`.
3. Enable **App Groups** on both `com.daoleno.mewla.preview` and `com.daoleno.mewla.preview.live`, assigning that group to each.
4. **Regenerate** the existing App Store profile for `com.daoleno.mewla.preview` (it must now carry the App Group) and update `ZEN_APPLE_PROVISIONING_PROFILE_BASE64` in the Environment.
5. Create an App Store distribution profile for `com.daoleno.mewla.preview.live` with the same distribution certificate, and store it base64-encoded as the Environment secret `ZEN_APPLE_LIVE_PROVISIONING_PROFILE_BASE64`.

The workflow checks, before archiving, that the extension profile is for `<bundle>.live`, belongs to the team, is an App Store profile, is unexpired, and that **both** profiles contain the App Group. Each target then takes its own profile from a build setting (`client/ios/project.yml`: `PROVISIONING_PROFILE_SPECIFIER: $(MEWLA_APP_PROFILE)` on the app, `$(MEWLA_LIVE_PROFILE)` on the extension; a single command-line profile would be applied to the extension too), the export options list both, and `scripts/verify-ios-artifact.sh` checks the extension's identity, version, extension point and App Group entitlement.

Live Activities need no portal capability of their own; `NSSupportsLiveActivities` is in the app's Info.plist. The APNs key stays in Expo: it carries the ordinary and silent pushes, but cannot send an ActivityKit (`liveactivity`) push, see `docs/notifications.md`.

## Local verification boundary

Linux can validate configuration, YAML structure, JavaScript/TypeScript tests, shell syntax, native lock consistency, and Android/daemon compatibility. It cannot run Xcode, `security`, `codesign`, archive export, or App Store Connect upload.

The uploader's offline unit tests generate a disposable P-256 key and use only mocked HTTP responses. They verify `sub=user`, absence of `iss`, a 64-byte raw ES256 `R || S` signature that OpenSSL accepts, Build Upload API request bodies, Apple-reserved upload headers, full byte-range coverage, and the MD5 file-checksum commit. The test makes `Path.read_bytes()` fail during the upload flow to enforce streamed checksum calculation. Tests never contact App Store Connect:

```bash
python3 -m unittest discover -s scripts/tests -p 'test_*.py'
```

Both identity resolutions can be checked on Linux without generating native projects:

```bash
python3 scripts/lib/release_identity.py ios_bundle_id
python3 scripts/lib/release_identity.py ios_preview_bundle_id
python3 scripts/lib/release_identity.py marketing_version
python3 scripts/lib/release_identity.py ios_build_number
```

On a Mac, reproduce the unsigned portion with:

```bash
./scripts/verify-libghostty.sh --contract
./scripts/build-libghostty-ios.sh
client/scripts/fetch-nsh.sh --ios
client/scripts/ios-project.sh
cd client/ios
xcodebuild \
  -project Mewla.xcodeproj \
  -scheme Mewla \
  -configuration Debug \
  -sdk iphonesimulator \
  -destination 'generic/platform=iOS Simulator' \
  CODE_SIGNING_ALLOWED=NO \
  ONLY_ACTIVE_ARCH=YES \
  build
```

Do not test release signing by copying production secrets into a pull-request workflow or a developer `.env.local` file.

For the Live Activity extension (always built by the client's project), sign ad hoc (`CODE_SIGN_IDENTITY=- CODE_SIGNING_ALLOWED=YES`): Xcode then writes the Simulator's App Group entitlement into the Mach-O `__TEXT/__entitlements` section, which is where a Simulator build reads it. Do not add device entitlements (`aps-environment`, the App Group) to the host signature itself: macOS refuses to launch the app (`FBSOpenApplicationServiceErrorDomain` / POSIX 163). To confirm the entitlement, read the section out of the binary rather than trusting `codesign -d --entitlements`.

## Remaining release gates

### Mewla rename recovery (2026-10-10)

The earlier successful Zen TestFlight pipeline does not establish release readiness for the renamed Mewla bundle:

- [`v0.2.3`, build 41, run 38016963783](https://github.com/daoleno/mewla/actions/runs/38016963783) stopped before building because `MEWLA_ASC_PREVIEW_APP_ID` was not configured. The historical error incorrectly named `ZEN_ASC_APP_ID`; validation now names the actual variable for the selected identity and never substitutes the other app's ID.
- [`v0.2.0`, run 37609541307](https://github.com/daoleno/mewla/actions/runs/37609541307) reached signing setup and rejected the configured provisioning profile because it did not match `com.daoleno.mewla.preview`.
- The Mewla app record is now `6821246662`, with subtitle `One person. A whole team.` and bundle `com.daoleno.mewla.preview`. Repository variable `MEWLA_ASC_PREVIEW_APP_ID` points to that record. The Preview environment now has a matching `Mewla Preview App Store` profile using the existing distribution certificate; team, bundle, App Store eligibility, expiration, and production push entitlement were verified before storing it. The build supplies the current seal-cat icon from `app/assets/branding/mewla-icon.png`.
- Recovery run [38027369612](https://github.com/daoleno/mewla/actions/runs/38027369612) successfully archived, signed, exported, verified, and uploaded `v0.2.4`, build `42`, with `app_identity=preview` and `destination=testflight`. Apple accepted upload `a5c2d348-d31a-48cd-8b26-c35c6e305c93`. The initial run stopped afterward because the new app had no external beta group named `Mewla Preview`. That group and its public link are now configured. [Post-process recovery 38030080400](https://github.com/daoleno/mewla/actions/runs/38030080400) succeeded without rebuilding or uploading again: the existing build is VALID, export compliance is handled, the public group is attached, and Beta App Review is submitted. That App Store Connect “Waiting for Review” state is now history: the Preview build was approved, and iOS `v0.2.14`, build `52` is publicly installable from [the TestFlight link](https://testflight.apple.com/join/nMQheDCE).
- The downloaded signed IPA passed local artifact verification and SHA-256 validation. Its packaged identity is `Mewla` / `com.daoleno.mewla.preview`, version `0.2.4`, build `42`, from source commit `a23c3c18598e952c7e6a275c13320d79dd7395f4`. Its SHA-256 is `5623214ec33cab14ce5d85927b1788b57428c5968af0b7e4ec59d566160c4fdf`.

### Retired Zen configuration

On 2026-10-10, the old `Zen Preview` external group, `Zen Preview Internal` internal group, and `Zen Preview App Store` provisioning profile (`24BL4ST955`) were removed. The Mewla profile and reused distribution certificate remain active. Apple rejected removal of `com.daoleno.zen.preview` because it is still in use by the App Store; the current account exposes no Remove App action for the old record. That historical app record and reserved identifier remain, but current release workflows target only Mewla.

The existing `ZEN_*` GitHub secret names still carry the credentials actively used by Mewla. They are not stale credentials and must not be deleted without securely provisioning replacements and changing the workflows together.

### Verification still required

- Public installation via the [TestFlight link](https://testflight.apple.com/join/nMQheDCE); the real GitHub-hosted archive/export, signing, upload, and TestFlight post-processing gates passed in the runs above, and Apple approved the Preview build.
- Installation and terminal I/O testing on at least one physical device.
- App Store production submission needs its own metadata and screenshots; this recovery submitted only TestFlight Beta App Review.
- For Preview specifically: verify external tester installation after Apple approves the submitted build.
- Crash-symbol and native Ghostty attribution review in the exported app.
- Certificate, provisioning-profile, and API-key rotation practice before expiry.
