# CI release pipeline (signed Android + daemons)

Release preparation starts in the manual [`.github/workflows/release-next-beta.yml`](../.github/workflows/release-next-beta.yml) workflow. Verified artifact construction and public GitHub Release publication remain in [`.github/workflows/release-artifacts.yml`](../.github/workflows/release-artifacts.yml); the preparation workflow does not build or publish public assets itself.

The separate [`native-libs.yml`](../.github/workflows/native-libs.yml) workflow builds the same pinned `libghostty-vt` C ABI for Android on Linux and as an iOS device/simulator XCFramework on macOS. Ordinary `push` to `main` and pull requests run only fast checks in [`.github/workflows/ci.yml`](../.github/workflows/ci.yml). Signed iOS archive/export and optional TestFlight upload are isolated in [`ios-release.yml`](../.github/workflows/ios-release.yml); see [iOS CI and release automation](ios-ci-release.md). The Google Play App Bundle and its testing-track upload are isolated in [`android-play.yml`](../.github/workflows/android-play.yml); see [Google Play](#google-play).

## Two tracks: tests on main, releases from a green main

Testing and releasing are separate (adopted 11-16, after [Magpie](https://github.com/yetone/magpie)):

- **Tests run on main.** [`ci.yml`](../.github/workflows/ci.yml) runs every suite on each push to `main` and on pull requests. A run on `main` is never cancelled by the next push (a PR's is). A push that changes only `docs/**`, `site/**` or root `*.md` runs no checks. A red `main` is a bug to fix now, at its cause.
- **A release never runs a suite.** It ships a `main` commit whose CI run is green, or the version change on top of one. [`scripts/release-green.py`](../scripts/release-green.py) checks that in seconds. It walks back from the commit to the nearest CI run, and accepts the commits in between only if they are docs-only, the release workflow's `Prepare vX.Y.Z` or its `Merge vX.Y.Z into main`, or What's New only (`release-notes/*.json` and the two copies `scripts/release-notes.py` writes). A What's New commit's own run counts when it is green, whatever came before it; while it goes, or if it is red, the commit is passed on the way, because the release's identity check runs `release-notes.py --check`, which also refuses a scene the app does not draw. A run still going is waited for up to 15 min; a red, cancelled or missing run stops the release.
- **The release path** is build → sign → the exact artifacts used as a person uses them → publish → released check, all in one run that needs nobody:
  - each daemon runs on its own platform from a fresh home and state, with auto-update off, and answers `/health` with the release's version;
  - the signed APK, on three fresh emulators side by side (`android-launch`, one shard each, each booting while the APK builds):
    - `first-run`: it installs, reports the version, opens and keeps running, and its scanner opens (the camera prompt, then the camera looking for a code: a release build once lost it to R8) (`release-launch.sh`); then a fresh install pairs with the release's own Linux daemon by its link, the pipeline a scanned code takes too (`client/ui/pairing.ts`), and the first message typed into Brain gets Brain's reply on the screen, from a real Codex Brain host (Codex 0.172.0) whose model is a stand-in on loopback (`release-flows.sh BRAIN=reply`, `client/scripts/lib/mock-responses.py`: "ping-<word>" is answered "pong-<word>"); then send a message, share a picture in, open Calendar;
    - `flows-a` and `flows-b`: the rest of the phone lane's flows (`client/scripts/flows/`), `flows-b` taking every flow no other shard names (`FLOWS=rest`), so a new flow file runs on the next release without a workflow edit;
    - a shard whose emulator is lost goes on once on a fresh one, from the flow it was at (`client/scripts/lib/fresh-emulator.sh`): the phone no longer answers adb, adb's link to it dropped, or it gives no picture. In v0.5.36 and twice in v0.5.41 that happened in `copy-word` while the app was right. The run then carries the warning "Fresh emulator", and `fresh-emulator`, `lost-flow-*.log` and `adb-state.txt` in the shard's artifact say how it was lost. A flow that fails while the phone answers is a failure as before, and so is a second loss;
  - the previous stable release's own Android update reader (its `appUpdate.ts` and built-in key) runs on this release's staged, signed manifest, and the APK it would download is checked: sha256, size, package, a higher `versionCode`, the same certificate; for the first `ai.mewla` release over `com.daoleno.mewla` the old reader must instead read the manifest as no update, without a failure (`stage`, [`scripts/old-updater-reaches.sh`](../scripts/old-updater-reaches.sh));
  - Mewla for Mac: `latest.json` is signed by the key the previous stable release's apps carry (Ed25519 over `nsh-updater-manifest\0` and the file), names this version, and its zip's sha256 and size match ([`scripts/verify-mac-update.py`](../scripts/verify-mac-update.py)); and the notarized `.dmg`, quarantined as a download is, passes Gatekeeper, installs into `/Applications`, opens (the first-launch question answered with Open) and its daemon answers `/health` as this version (`client/macos/scripts/release-launch.sh`, on the signing runner).
- **A blocked release is loud.** A refused dispatch or a red run opens (or comments on) the issue "Release blocked: vX.Y.Z" with the run ([`scripts/release-blocked.sh`](../scripts/release-blocked.sh)); Brain's release watch reads open ones into Chat. The release of that version closes it, and so does a newer stable one that takes its place; a version older than Latest opens none.
- **Upgrade tests run on main's schedule.** [`upgrade.yml`](../.github/workflows/upgrade.yml) installs main's signed APK over the latest release's every day (over it when the two are one package; beside it, with the old app left as it was and the new one pairing once, while the latest release is still `com.daoleno.mewla` — [Android moved to ai.mewla](#android-moved-to-aimewla)); dispatched with `to` = a new tag it proves the previous release → that release instead (the tag's published APK). A failure opens an issue; it does not hold an unrelated release.
- **Release notes are written at release time** from the commits since the previous tag ([`scripts/release-body.py`](../scripts/release-body.py)). Nothing about them is committed, so a release needs no notes commit and no CI round before it. A failed generation falls back to a link to the commits and is reported in the run; it never blocks the release.
- **Every external wait has its own timeout**: each job, and the apt, emulator, download and CI-run waits inside them.

## Released

A release counts only when all of these hold. [`scripts/released.py`](../scripts/released.py) checks 1–4 as the release's last job. Run it again, with the channels, before telling anyone (`python3 scripts/released.py --tag vX.Y.Z`):

1. `vX.Y.Z` is an annotated tag on `main` (an ancestor of `origin/main`).
2. Its commit passed CI on `main`, or is the version change on top of a commit that did. A run cancelled by the next push is not a pass.
3. The GitHub release is public and carries every asset, none empty: the four daemon archives, the APK, `SHA256SUMS`, `release-manifest.json` and its `.sig` (8), and for a stable tag Mewla for Mac's five files: `Mewla-<version>-macos-aarch64.zip` (the app's update), `latest.json` and `latest.json.sig` (the update manifest the installed apps read from `releases/latest`), `Mewla-<version>-macos-arm64.dmg` (what people install from) and the same disk image as `Mewla-macos-arm64.dmg`, a name without a version that the site's download links to, and from v0.4.59 the APK again as `mewla-android-arm64.apk` (the site's Android page links to `releases/latest/download/mewla-android-arm64.apk`; it is not in `SHA256SUMS`, like the `.dmg` alias) (14). A beta carries no Mac file and no alias: the apps look at the Latest release.
4. A stable tag is marked Latest and is the highest stable version published, or a higher release has since taken the mark. A beta is a prerelease.
5. From 0.4.60 on, every store channel got this version (below): the newest `ios-release.yml` run for the tag (title `iOS signed release vX.Y.Z preview testflight`) succeeded, and for a stable tag so did the newest `android-play.yml` run (title `Android Google Play vX.Y.Z alpha`). A run still going, red or missing is **NOT released**. The release's own last job runs before it dispatches those, so it passes `--skip-channels`; the check Brain runs afterwards does not.

### Channels

Every distribution channel follows each release by itself; none needs a manual dispatch.

| Channel | Trigger | What proves it |
| --- | --- | --- |
| GitHub release (daemon archives, signed APK, update manifest) | `publish` in `release-artifacts.yml` | checks 3 and 4 |
| Mewla for Mac (signed, notarized, update zip, `.dmg`) | `mac-app` in `release-artifacts.yml` (stable tags), published in the same release | check 3: its five files |
| iPhone: TestFlight, group "Mewla Preview", submitted for beta review | `ios-ahead` dispatches `ios-release.yml` at the tag once Android is out; `ios-testflight` after publication for a beta, or when Android had to wait | check 5; the upload step waits for the build to be processed (`VALID`) and the review submission |
| Android: Google Play testing track `alpha` | `android-ahead` dispatches `android-play.yml` at the tag once the APK is walked (stable tags only) | check 5; the upload reads the track back and fails unless it shows the `versionCode` |
| Website (`mewla.ai`, its download links read `releases/latest`) | `pages.yml` on `main`; after publication `site` dispatches it, because the "Prepare vX.Y.Z" push (GITHUB_TOKEN) starts no workflow and the docs name the new version | not release-bound |

A failed release is reported as failed. It is never silently covered by the next tag.

## Ordinary CI triggers


| Event | Checks (`installer`, `daemon`, `daemon-engine`, `daemon-macos`, `client`, `client-ui`, `web-ui`, `windows`, `native-contract`, `release-identity`) | Daemon release binaries |
| --- | --- | --- |
| Push to `main` | yes | no |
| Pull request | yes | no |
| Push to `main` changing only `docs/**`, `site/**` or root `*.md` | no | no |
| Manual `workflow_dispatch` of `ci.yml` | yes | no |

The release binaries are built only by `release-artifacts.yml`.

The client's native hosts are not built by `ci.yml`: [`client.yml`](../.github/workflows/client.yml) builds the Android preview APK and the iOS Simulator app (with its unit tests) on a push to `main` that touches `client/` and on dispatch, and the Android host alone, debug-signed and with its unit tests, on a pull request that touches `client/android/` (on the test track: a red run is a bug to fix, and no release waits for it), [`native-cache.yml`](../.github/workflows/native-cache.yml) builds the Android release task graph on `main`, and the release workflows build the signed APK and IPA.

The `daemon` fast job runs `go test ./...` (which includes the scripted behavior contracts), `go vet`, and the publisher-config check. Beside it, the `daemon-engine` job tests the session host's terminal engine (`daemon/ghosttyvt`, build tag `ghosttyvt`) with libghostty-vt linked, through `scripts/test-ghosttyvt.sh -race`. That script builds the static library with `scripts/build-libghostty-desktop.sh` from the same signed, pinned release and Zig as the app, into `~/.cache/mewla/ghostty-desktop`, which the [`ghostty-desktop`](../.github/actions/ghostty-desktop/action.yml) action caches. It never writes `daemon/ghostty-libs`: that directory switches `mewla-dev` to the tagged build. Untagged builds (`go test ./...`, `mewla-dev` without `daemon/ghostty-libs`, `build-mewla-local.sh`) compile the engine's stub and stay `CGO_ENABLED=0`. Release binaries carry the engine: the release-shaped `build-daemon-linux.sh` binaries (linux amd64/arm64 static with `zig cc` and musl, with the embedded web UI) build only with the native/packaging checks; see [Daemon builds](internal/daemon-builds.md). The `client` fast job runs the core tests and `nsh check`, and checks that the open-source licenses (`client/ui/more/settings/licenses/licenses.json`) and the Screen viewer bundle (`client/ui/more/screen/viewerSource.ts`) match what their generators write. The `web-ui` job builds the web UI every daemon embeds as a release does (`scripts/build-web-ui.sh`, with the WebAssembly VT from `main`'s cache): NSH's web package, the splash, the browser terminal, and `scripts/web-page-root.py`, which checks that the page names every file from the site's root (`nsh.json` `web.base` `"/"`), so a reloaded deep link finds them. Until 11-18 that build ran only inside a release, and the NSH 0.6.0 bump broke it on every dev daemon while CI was green. The `client-ui` job runs the UI suite (`nsh test`) on four runners at once: [`client/scripts/ui-test-shard.py`](../client/scripts/ui-test-shard.py) gives each shard its files, every test file `nsh test` would run exactly once, balanced by the seconds each took on CI (`client/scripts/ui-test-seconds.json`; a new file counts as 10 s until the file is refreshed), and runs them one `nsh test <file>` at a time. In one process the suite took 14 min (856 s on 11-14); a shard takes about a quarter of that. Shards are separate runners, not processes side by side, because the tests wait on the clock. `ci.yml` cancels superseded runs for the same ref.

A `daemon-macos` job on `macos-latest` runs the daemon's `go test ./...` and `go vet ./...` built for darwin: every package, including the Mac's own code (Screen, the agent display, the keychain). The tests that need a person's screen, its permissions or real apps skip themselves unless asked for (`MEWLA_ACCEPT` and the like); The session host's tests that need the terminal engine (`ghosttyvt`) run in the Linux `daemon-engine` job's `scripts/test-ghosttyvt.sh`. Its tests get a short temporary directory on its real path (`/private/tmp/mg.*`): sockets in `t.TempDir()` under the Mac's `/var/folders` `TMPDIR` pass the 104-byte Unix socket limit, and `/tmp` is a symlink that tests comparing resolved paths see through.

A `windows` job on `windows-latest` builds every daemon package for Windows, vets and tests the Windows platform layer (`daemon/platform`: file locks, Job Objects, replacing a running executable, the per-user logon task; plus `control`, `sqlitedb` and `selfupdate`), builds `mewla.exe`, and runs `scripts/tests/install_ps1_test.ps1`, the offline tests of `install.ps1` under Windows PowerShell 5.1. The platform tests also cover reading the person's current environment from the registry, and the `launchsh` tests the Shell Session's shell (PowerShell 7 when installed). The job gates the run like the others.

The release flow does not depend on the `ci.yml` tag trigger. `release-next-beta.yml` pushes the tag with `GITHUB_TOKEN` (which does not recursively trigger workflows) and explicitly dispatches `release-artifacts.yml`. That workflow builds and checks everything, publishes the release when every check passed, and then dispatches `ios-release.yml`, which builds the signed iOS IPA and sends the Preview to TestFlight. An Android native break is caught by `release-artifacts.yml` before anything is published, and an iOS compile break by `ios-release.yml` before the IPA is exported or uploaded.

## What it does

| Step | Release tag push or manual rebuild | Publishing tag push / reviewed recovery only |
| --- | --- | --- |
| Checkout selected ref | yes | — |
| `verify-release-identity.sh` | yes | — |
| The daemons' inputs: the session host's terminal engine (`libghostty-vt`) per target and the browser terminal's WebAssembly VT from the caches `main`'s `native-cache.yml` saves (used only when their manifest matches the lock and their sha256, otherwise built in the job from the signed release), and the web UI every daemon embeds, built once (`web-ui`) | yes | — |
| Linux amd64/arm64 (static, musl) and Windows amd64 (static, MinGW) daemons with `zig cc` on Ubuntu, one runner each (`daemon-build`, collected into `mewla-daemon-binaries-linux-<tag>` by `daemon`); the macOS arm64 daemon is the Mac app's own (`mac-app` builds it with the release's web UI, and after notarization hands the signed app's `Contents/Helpers/mewla` over as `mewla-daemon-binaries-darwin-<tag>`, which `stage` waits for), so a release takes one `macos-latest` runner; a beta, which has no Mac app, builds it in `daemon-darwin`; all with the session host's terminal engine (`ghosttyvt`) | yes | — |
| Run each daemon on its own platform: Linux amd64, Linux arm64 (`ubuntu-24.04-arm`), macOS (`daemon/releasesmoke`, on the app's own daemon in `mac-app`), Windows (`windows-latest`: version, the host with the engine, `/health`, `install.ps1` from a release-shaped zip, `scripts/tests/release_smoke_windows.ps1`) | yes | — |
| Build release-grade `libghostty` arm64 | yes | — |
| Signed arm64 APK of the NSH client (`client/android`, `:app:assembleProductionRelease -Pmewla.channel=github`) | yes | — |
| Launch smoke of the signed APK on a fresh emulator (`android-launch`, `client/scripts/release-launch.sh`): it installs, reports the release's version, opens and is still running with nothing in the crash log after 10 s; the emulator boots while the APK builds | yes | — |
| Verify package / version / ABI / Ghostty native imports / notice / cert fingerprint | yes | — |
| Mewla for Mac (`mac-app`, [`macos-release.yml`](../.github/workflows/macos-release.yml) called from here; a stable tag or a candidate, not a beta): the app and its daemon built on `macos-latest` (GitHub's macOS 26 image, checked), signed with the Developer ID certificate (hardened runtime, secure timestamps, inside out), notarized and stapled, the `.dmg` signed, notarized and stapled, the update zip of the stapled app and the update manifest signed with `MEWLA_MAC_UPDATE_KEY` (a candidate makes no manifest). The files wait in the artifact `mewla-macos-release-<tag>`; `release-ready` needs the job, so a release whose Mac files were not made is not published | yes | — |
| Stage tree + checksums + signed updater manifest (tags only; a candidate is never signed) | yes | — |
| Upload workflow artifact | yes | — |
| `release-ready`: every job above succeeded | yes | — |
| Publish the complete set once: a stable tag as Latest, a beta tag as a prerelease | **no** | yes |
| Notes written from the commits (`scripts/release-body.py`) | **no** | yes |
| `released`: the definition above (`scripts/released.py`) | **no** | yes |
| Dispatch `ios-release.yml` (Preview to TestFlight, submitted for beta review) | **no** | yes |
| Dispatch `android-play.yml` (the Google Play testing track; a stable tag only) | **no** | yes |

The canonical normal flow is one **Release reviewed version** dispatch, with no input (`iphone_fix_only` is the one declaration a release can add, [OTA updates](#ota-updates)): `gh workflow run release-next-beta.yml --ref main` releases the next patch after the tracked version (`version` names another `X.Y.Z` or `X.Y.Z-beta.N`). It checks out current `main` with full tag history and checks that `main` passed CI (`scripts/release-green.py`). It then proves the target is newer than the tracked current version and the annotated current tag, increments the Android and iOS build identities, and runs the release identity verifier and the workflow contract tests. Only after every gate passes does it commit exactly those generated paths as daoleno ("Prepare vX.Y.Z", whose parent is the commit CI passed) and create the annotated target tag at that commit. Then one atomic push puts the tag and `main`: a fast-forward when `main` has not moved, else a merge commit "Merge vX.Y.Z into main" onto the new `main` (so the release is still the commit CI passed and nobody has to keep `main` quiet); a push that lost a race is tried again on the new `main`, five times. A red `main`, malformed identity, missing history, a version without its What's New (`release-notes/X.Y.Z.json`) or stale copies of it, nothing new since the last tag, dirty state, an existing tag, a version-file merge conflict, or a failed check stops before that push, and opens the version's "Release blocked" issue.

The version stays a tracked change rather than being stamped from the tag at build time: about thirty places read it from the tree (`client/ui/nsh.json`, `version.go`, `client/ios/project.yml`: the Gradle and Xcode builds, the iOS train and TestFlight scripts, `upgrade.yml`'s main APK over the latest release, the Mac proof's A and B builds), and the Prepare commit costs seconds and no CI round: a `GITHUB_TOKEN` push runs no workflow, and `release-green.py` passes it.

GitHub suppresses recursive workflow triggers for pushes made with `GITHUB_TOKEN`, so the workflow explicitly dispatches `release-artifacts.yml` with the exact new tag and `publish=true` after the atomic push. The artifact workflow checks out that immutable tag, proves strict syntax, version equality, annotated-tag identity, exact HEAD resolution, and ancestry on `origin/main`, then reruns the tracked identity verifier and `scripts/release-green.py` on the tagged commit. Everything after that is automatic; there is no hold and no manual promotion:

1. The daemons, the signed APK, the Mac app and the APK's three emulator shards run side by side. Each shard boots its emulator with the run and waits for this run's APK.
2. Once the daemons have run on their platforms and the APK is verified, a signing job stages the complete set: the four archives, the APK, `SHA256SUMS`, and the signed updater manifest; then the previous release's Android update reader is run on it.
3. `release-ready` passes only if every one of those jobs succeeded, `mac-app` among them (its update manifest checked against the previous release's key, its `.dmg` installed and opened). Cancelled or skipped counts as not passed; the skips allowed are the stage of a build-only candidate, which is never signed, and the Mac app of a beta tag, which has none.
4. A write-scoped job then writes the notes from the commits since the previous tag, creates the draft, waits up to a minute until GitHub shows it, uploads every asset (a stable tag's thirteen: the eight and Mewla for Mac's five, which it checks are there first), verifies the exact set, and makes it public: a stable tag as Latest, a beta tag as a prerelease. A rerun before publication uses the draft that is already there, never a second one. A rerun after publication passes only if the release already carries the same `SHA256SUMS`, and never replaces public bytes.
5. `released` checks the [definition](#released). The iPhone builds have gone by then: `ios-ahead` dispatched `ios-release.yml` at the tag once Android was out (`ios-testflight` does it now for a beta, or when Android had to wait; `app_identity=preview`, `destination=testflight`, the build number `release_identity.py` derives). That workflow uploads the Preview to TestFlight and submits it for beta review. It then expires the older Preview builds still waiting for beta review, so only the newest one waits ([iOS CI](ios-ci-release.md#signed-release-and-testflight)). A bare tag push no longer starts `ios-release.yml`. `ota` sends the package to the iPhone feed when Apple allows it ([OTA updates](#ota-updates)), and `play-testing` the Play build only if `android-ahead` had to leave it.

<a id="android-first"></a>**Android does not wait for the Macs.** Android needs the reviewed tag with its green CI, the signed APK, and the APK's first run and flows (`validate`, `android`, `android-launch`). When those passed, `android-ahead` sends a stable release out: `ota-release.yml` puts the package on the phones' feed (`platforms=android`, with this run's id, whose jobs `scripts/android-ahead.py` checks again), and `android-play.yml` puts the build on the Play testing track. The Mac app and the computers' daemons follow with the whole release.

**Nor do iPhones.** Once Android is out, `ios-ahead` dispatches `ios-release.yml`, so its wait for a Mac runs beside the Mac app's and not after it. The build is 6 to 8 minutes' work, yet from v0.5.13 to v0.5.15 it was on TestFlight only 1 h 9 min to 3 h 57 min after the tag: it waited for publication first and for its own Mac after that. The Mac app has asked for its machine minutes before, and by another label (`macos-latest`, the iPhone's is `xcode-27`); whether one can still cost the other a machine when GitHub is short of Macs is not measured. TestFlight still waits for Apple's beta review where a train's first build needs one, and the App Store takes published releases only.

In between:

- **GitHub release and site:** there is no release of this version yet. Latest, the site's buttons and the docs' links keep naming the version before, whose files are all there.
- **The APK** is public beside its package, at `releases/download/ota-android-<key>/mewla-android-arm64-vX.Y.Z.apk`. The app itself offers a whole new APK only from the Latest release, whose one signed manifest names every file. So a phone whose installed app has older native code gets no offer until the release is public.
- **Phones run a newer Mewla than computers are offered.** A release that raises `MIN_COMPUTER_VERSION` past Latest is the exception: its app would ask for a computer update nobody can install yet, so its Android waits for the whole release (`ota` and `play-testing` send it then).
- **A Mac job that fails or gets no machine** is reported as before, in "Release blocked: vX.Y.Z", which then says that Android was sent.

What Android got stays out even if the release is given up; the next version replaces it. To send a release's Android by hand, from a run whose Android jobs passed: `gh workflow run ota-release.yml --ref main -f ref=vX.Y.Z -f platforms=android -f run=<run id>`.

A red job publishes no release: no draft, no assets, and `report` opens or comments on "Release blocked: vX.Y.Z". Fix the cause and **Re-run failed jobs**; GitHub reruns the failed jobs and every job that depends on them, so `release-ready`, publish and the iPhone dispatch follow. An emulator lost twice in one `android-launch` shard is a reason for such a rerun (once, the shard replaces it itself). A job GitHub gave no machine is [rerun by itself](#a-job-that-got-no-machine).

Until v0.4.4 the desktop archives were public a few minutes before the APK, the release could be held as a prerelease (`MEWLA_RELEASE_HOLD`) while a Worker replayed the real APK on an emulator, and Brain promoted it by hand before dispatching TestFlight. The replay's upgrade from the previous release became `android-upgrade` in v0.4.5, and on 11-16 moved off the release path to [`upgrade.yml`](../.github/workflows/upgrade.yml) on main's schedule. The replay's other two checks are gone from releases:

- **30 computer switches with one computer frozen** were added for the v0.4.0 freeze, NSH's List leaking its `empty` cell. CI covers that cause. `client/core/listEmpty.test.ts` fails the moment an `empty=` comes back. `Sessions.test.tsx` ("a link for the other computer while All Sessions waits…") runs the same switch headless. With one `empty=` put back on NSH 0.5.0 that test hangs, which fails the run, and on the fixed tree it passes in about 2 s. The switches passed every release since (v0.4.1–v0.4.3) without catching anything.
- **Opening on the owner's dev daemon** needed the owner's machine, which a release must not depend on.

`client.yml`'s upgrade gate (Preview to Preview) remains a manual check for the client; releases do not wait for it. Nor does a release wait for any proof after it: there is no post-publish Linux, Windows, Mac or Android pass by hand. What CI cannot check yet is listed in the report of the change (Brain worklog `mewla-fast-release-1116`).

## A job that got no machine

GitHub sometimes gives a job no runner and cancels it after 15 min: "The job was not acquired by Runner of type hosted even after multiple attempts". On 2026-12-21/22 every cancelled Mac job here was this, on `macos-26`, `macos-latest` and `xcode-27` alike, with at most three of our Mac jobs running at once (the account's limit is [five](https://docs.github.com/en/actions/reference/limits)), so fewer jobs would not cure it.

`rerun-unacquired.yml` watches every workflow with a Mac job (the release and iPhone runs, which a workflow's token dispatches, also ask for it by name). When a run ends red, [`scripts/rerun-unacquired.py`](../scripts/rerun-unacquired.py) asks GitHub for **Re-run failed jobs**, waits for that attempt and looks again, if every red job of the run is one of:

- a job that got no machine (no runner, no step, that annotation);
- a job that only waited for such a job's artifact ("… ended without … (completed cancelled)");
- the release's gate, `Every check passed`.

Such a job ran nothing, and in a release everything that publishes comes after it; what Android sent ahead is a job that succeeded, which a rerun of failed jobs leaves alone. So nothing goes out twice. The run is left alone when any job failed for itself or was cancelled by a person or a newer push, and when a newer run has taken its place (a newer push on the branch, a newer release run, a newer iPhone release of the same app). It stops after six attempts of the run (an iPhone run: eleven, five of them short, see below); then the watching run fails and names it. A release still reports each blocked attempt in its "Release blocked" issue, which closes when a later attempt publishes.

**An iPhone run does not wait those 15 min.** A Mac comes at once or late: of 166 requests on 2026-12-24/25, 51 had one within 1 min, 6 more within 3, none between 3 and 5 min, 43 later, and 66 never. A new request made while another had already waited 2 min got a Mac within 3 min in 39 of 117 cases; the ones that had waited got one in the next 3 min in 1 of 110. So `ios-release.yml` starts the watcher beside its archive (`ask_again`): while the run waits for nothing but a Mac for 2 min, the watcher cancels it and asks for **Re-run failed jobs**, at most ten times, about 23 min in all. The request after that waits as long as any other. (Five until v0.5.17: its two iPhone runs got nothing in five; one then had a Mac 3 s after its sixth request, the other waited 15 min for nothing and had one at once with its seventh.) Only the iPhone runs do this: GitHub cancels a run, not a job, and theirs is one Mac job that has done nothing yet, while a release or CI run has other jobs at work.

To ask what it would do with a run, sending nothing: `gh workflow run rerun-unacquired.yml -f run_id=<id>`, or `GH_TOKEN=… python3 scripts/rerun-unacquired.py --run <id> --dry-run [--attempt N]`.

## Repository secrets (names only)

Configure under GitHub → Settings → Secrets and variables → Actions. Values are **not** documented and must never be committed or printed in logs. The secrets keep their original `ZEN_*` names because stored values cannot be read back to copy; each workflow step maps them once into the `MEWLA_*` names that scripts read.

| Secret name | Purpose |
| --- | --- |
| `ZEN_ANDROID_KEYSTORE_BASE64` | Base64 encoding of the PKCS#12 (or JKS) release keystore binary |
| `ZEN_ANDROID_KEYSTORE_PASSWORD` | Keystore password |
| `ZEN_ANDROID_KEY_ALIAS` | Key alias inside the keystore |
| `ZEN_ANDROID_KEY_PASSWORD` | Key password |
| `ZEN_UPDATE_SIGNING_KEY_BASE64` | Base64 encoding of the Ed25519 private PEM matching `release/mewla-update-public-key.pem` |
| `MEWLA_OTA_RELEASE_KEY`, `MEWLA_OTA_RELEASE_CERT`, `MEWLA_OTA_UPDATE_KEY`, `MEWLA_OTA_ROOT_KEY` | The phone apps' OTA packages and feed ([OTA updates](#ota-updates)) |

Runtime mapping (CI materializes the file, mode `0600`, then shreds it):

| CI env | Source |
| --- | --- |
| `MEWLA_ANDROID_KEYSTORE` | Temp path from `scripts/materialize-android-keystore.sh` |
| `MEWLA_ANDROID_KEYSTORE_PASSWORD` | secret `ZEN_ANDROID_KEYSTORE_PASSWORD` |
| `MEWLA_ANDROID_KEY_ALIAS` | secret `ZEN_ANDROID_KEY_ALIAS` |
| `MEWLA_ANDROID_KEY_PASSWORD` | secret `ZEN_ANDROID_KEY_PASSWORD` |

Local maintainer builds use a filesystem path via `MEWLA_ANDROID_KEYSTORE` (see [android.md](internal/android-development.md)); agents must not read `~/.mewla/release-keys`.

## Public certificate identity

Release APKs must match this fingerprint, which `scripts/verify-release-identity.sh` owns and release preparation copies into the notes' **Verify downloads** block (public metadata, not a secret):

```
C2:FC:5B:09:B3:86:92:EE:70:59:71:1F:E7:ED:B8:79:4C:E3:65:FE:1C:7A:06:AB:95:4E:5D:D1:BD:CD:A4:FD
```

`scripts/verify-apk-release.sh` enforces this after the build.

## Release identity

Release notes leave out maintainer identity. It lives in tracked files instead:

| Fact | Source |
| --- | --- |
| Version | `client/ui/nsh.json` `version`, mirrored in `daemon/cmd/mewla/version.go` |
| Android package | `ai.mewla` (`client/android/app/build.gradle.kts` `applicationId`; the Kotlin `namespace` stays `com.daoleno.mewla`). Until 0.4.58 it was `com.daoleno.mewla`: the old app points at the new one (see [Android moved to ai.mewla](#android-moved-to-aimewla)) |
| Mewla for Mac bundle id | `ai.mewla` on Mewla's own Apple team (`release_identity.py` `MAC_BUNDLE_ID`, `client/macos/package.sh`, launchd jobs `ai.mewla.daemon` and `ai.mewla.installed-daemon`). Until the move it was `com.daoleno.mewla` on the friend's team (see [Mewla for Mac moved to ai.mewla](#mewla-for-mac-moved-to-aimewla)) |
| NSH app id | `client/ui/nsh.json` `id` stays `com.daoleno.mewla` (`release_identity.py` `NSH_STORAGE_ID`): NSH keeps each app's data under it on Android and iOS, so the phones' data stays put. It is not any store's id |
| Android `versionCode` and iOS `CFBundleVersion` | Derived from the version (below); `client/ios/project.yml` carries the iOS values |
| Android ABI | `arm64-v8a` only (`scripts/android-release-apk.sh` `-Pmewla.abis=arm64-v8a`, `native/terminal-vt/native.lock.json`) |
| iOS Preview bundle, marketing version and build number | See [iOS CI](ios-ci-release.md#signed-release-and-testflight) |

One rule (`scripts/lib/release_identity.py`, the same in the client's Gradle build) gives every build number from the version `X.Y.Z` or `X.Y.Z-beta.N`: `X·1 000 000 + Y·10 000 + Z·100 + 99` for a release and `+ N` instead of `+ 99` for `beta.N` (Y and Z at most 99, N at most 98). 0.3.2 is 30299 and 0.3.2-beta.1 is 30201, so the numbers grow with the version and start above every Expo build (Android `versionCode` 142, iOS build 140 at 0.3.1). The iOS marketing version is `X.Y.Z` without `-beta.N`.

`scripts/verify-release-identity.sh` reads the version from `client/ui/nsh.json` and derives the build numbers, and checks that `version.go`, the client's Gradle and Xcode projects, the tag, the release notes and any stage agree with them. Preparation does not edit the verifier. The Android certificate fingerprint stays pinned in it.

## workflow_dispatch inputs

| Input | Type | Default | Meaning |
| --- | --- | --- | --- |
| `ref` | string | — | Exact annotated `vX.Y.Z` or `vX.Y.Z-beta.N` tag to rebuild, or a branch/commit for a build-only candidate |
| `publish` | boolean | `false` | Reviewed recovery authorization to reconcile and publish the matching draft/existing release |
| `candidate_version` | string | empty | Required for a build-only candidate: the `X.Y.Z` its binaries report, newer than the tracked version |

A **build-only candidate** (`ref` is not a tag, `publish=false`) builds and verifies every daemon and the signed APK exactly as a release would, runs each daemon on its platform, builds, signs and notarizes Mewla for Mac (without its update manifest), and stops: no updater-key signing, no stage, no publication. Its artifacts are kept for five days. Use it to test a release candidate before tagging:

```bash
gh workflow run release-artifacts.yml --ref main -f ref=main -f publish=false -f candidate_version=0.3.0
```

Permissions: validation, build and staging jobs have `contents: read`; only the two gated publication jobs have `contents: write`. The jobs that hold the updater signing key never hold a write token, and the reverse.

## Normal release and recovery paths

Prerequisites:

1. Current `main` contains commits after its tracked annotated release tag, and CI passed on it (or on the last commit before docs-only ones).
2. The four `ZEN_ANDROID_*` secrets above are configured on the repository.
3. `ZEN_UPDATE_SIGNING_KEY_BASE64` is configured with the updater manifest key.
4. `release/plugin-publishers.json` contains the public Client IDs of the approved `daoleno`-owned Mewla GitHub OAuth app with Device Flow enabled and of Mewla's Slack app in the Mewla workspace `T0CA7628ECC`. Run `python3 scripts/plugin-publisher-flags.py --require github --require slack` before preparation; the artifact workflow enforces the same requirement before building. Registration handoff is documented in [Publisher setup](internal/plugins-publisher-setup.md). A null ID is a missing publisher configuration, not a request for publication approval. Never supply a client secret or another application's identity to satisfy this gate.

The normal action is to dispatch **Release reviewed version** from the Actions UI or CLI; nothing else is done by hand, and no Worker session is needed for a routine release:

```bash
gh workflow run release-next-beta.yml --ref main            # the next patch
gh workflow run release-next-beta.yml --ref main -f version=0.5.0   # another version
gh workflow run release-next-beta.yml --ref main -f iphone_fix_only=true   # only fixes: iPhones need not wait for Apple ([OTA updates](#ota-updates))
```

Before it: the next version's What's New is on `main` (`release-notes/X.Y.Z.json`, written with the features; a What's New commit made last does not wait for a CI round). After it: the run is the gate, and `released.py` its verdict; a red run is in the "Release blocked" issue.

Review the requested machine-readable version/tag, identity checks, tests, atomic push, and downstream dispatch. The workflow uses only `GITHUB_TOKEN`; it has no PAT, release service, database, external action bot, or second publication engine.

### Release notes

The GitHub release notes need nothing written before a release (its What's New does, below). The publish job writes the notes from the subjects of the commits since the previous tag, newest first, leaving out merges and `Prepare vX.Y.Z` (`python3 scripts/release-body.py --tag vX.Y.Z` prints them). A subject that says, before its first colon, that something no longer happens, or starts with Fix, goes under **Fixed**; the rest under **Changes**. Then come **Get it** (the update command and one line per download), a compare link, and a collapsed **Verify downloads** block with `SHA256SUMS` usage and the Android certificate fingerprint. Commit subjects are the notes, so write them for someone deciding whether to update. Until v0.4.10 the notes were committed (`docs/releases/vX.Y.Z.md`, indexed in `CHANGELOG.md`), and the notes commit cost a full CI round before every release.

**What's New** (`release-notes/X.Y.Z.json`, the sheet the app shows once after the update, its chat line and About's What's new) is required for every release. Whoever lands a feature a person will feel adds it to the next version's file in the same commit; the release preparation is the backstop: `scripts/prepare-release.py` refuses a version without its file, saying what to write and where, and `scripts/verify-release-identity.sh` (CI on every push, the artifact workflow at the tag) refuses a tracked version without one, so a manual tag cannot ship one either. A release of fixes only is a file with empty `highlights` and its `fixes`; from 0.4.20 on those are at most three short lines (100 characters each), and a release with more to tell gives it a highlight with its scene, so no release reaches people as a wall of text (both backstops refuse it). Run `python3 scripts/release-notes.py` to write the copies the app and the daemon ship (`client/ui/whatsnew/notes.json`, `daemon/whatsnew/notes.json`); CI's `release-identity` job checks them on every push (`--check`). The shape and the rules are in [`release-notes/README.md`](../release-notes/README.md).

### Maintainer fallback: manual annotated tag

If the preparation workflow is unavailable, a maintainer may perform the same tracked identity updates manually (with the version's `release-notes/X.Y.Z.json` and `python3 scripts/release-notes.py`), run `./scripts/verify-release-identity.sh`, which refuses a version without its What's New, and the release tests, commit and push that exact change to `main`, then use the existing annotated-tag path:

```bash
git tag -a vX.Y.Z -m "Mewla vX.Y.Z"
git push origin vX.Y.Z
```

The manual tag remains a recovery/maintainer fallback, not a second release engine. Its tag push invokes the same existing artifact workflow.

### Recover artifact publication

If the atomic main/tag push succeeded but either explicit downstream dispatch failed, or a downstream run later failed, do not recreate or move the tag. Recover only the failed path at the exact existing tag.

Artifact publication recovery:

```bash
gh workflow run release-artifacts.yml \
  --ref vX.Y.Z \
  -f ref=vX.Y.Z \
  -f publish=true
```

The release's Mac jobs run on GitHub's `macos-latest` label, which has the very same image as `macos-26`
(`macos-26-arm64`) and gets a runner more often, not always: on 2026-12-24 from 08:00 to 14:00 UTC, 42 of 75 jobs against
0 of 5. The rest waited 15 minutes and more and got none, with at most four of our own Mac jobs running. A first step refuses any
runner that is not GitHub-hosted macOS 26 on arm64, so the day `macos-latest` names a newer macOS a release stops there
instead of changing its SDK unseen. Then, or when `macos-latest` has no runner ("The job was not acquired by Runner of
type hosted"), the same recovery from `main` adds `-f mac_macos_26=true`: `sign` and `verify` take the `macos-26` label.
The tag, its checkout, signing, notarization and every gate stay as they are. Before it, cancel the rerun watcher the
failed run started, or it queues that run again behind the recovery.

Preview TestFlight recovery derives the build number from that tag's version when `build_number` is left out; pass a larger one to upload again:

```bash
gh workflow run ios-release.yml \
  --ref vX.Y.Z \
  -f ref=vX.Y.Z \
  -f build_number=N \
  -f app_identity=preview \
  -f destination=testflight
```

Do not create a GitHub Release by hand. Recovery repeats every identity, SHA, main-ancestry, asset, checksum, and signature gate; it can safely resume a matching draft or reconcile an existing release with `--clobber`. It never creates or rewrites a tag and never force-pushes.

## Mewla for Mac moved to ai.mewla

Mewla for Mac moved from the friend's Apple team (`com.daoleno.mewla`, HD84J3DJ2B) to Mewla's own (`ai.mewla`, 79Z33YB7DZ), the id every platform has. An installed app takes an update only of its own id and team, so the move took two releases. The bridge, v0.4.72 (`daemon/macupdate/move.go`), teaches the old app's daemon exactly one successor, compiled in: a manifest of `ai.mewla` whose app satisfies a Developer ID requirement pinned to team 79Z33YB7DZ. Its guard boots out the old launchd job (launchd would refuse to start the new app under it: the launch constraint names the old app's id and team), opens the new app, and rolls everything back if the new app's daemon does not answer with the same daemon id. The move release is signed in the `apple-release` environment (`macos-release.yml`'s release track since then) and names `ai.mewla` in `latest.json`; `scripts/verify-mac-update.py` refuses it to apps older than the bridge. NSH's own window updater reads no app id, so an app older than the bridge that a person updates by hand moves too: the moved app boots out the old app's jobs and runs the same daemon under its own (`client/macos/src/agent.rs`). The moved app copies the old app's data directory (`~/Library/Application Support/com.daoleno.mewla` → `ai.mewla`) once; it cannot read the old app's Keychain items, so This Mac pairs again in place with a new device key, and the old device row stays inert until removed. The CLI's `mewla boot install` keeps its job `com.daoleno.mewla.daemon` and wrapper id: nothing of it is signed by a team.

## Google Play

[`.github/workflows/android-play.yml`](../.github/workflows/android-play.yml) builds the Play App Bundle. It is separate from the GitHub release: `release-artifacts.yml` and its sideload APK do not change.

**Every stable release reaches the Play testing track by itself.** Once the release's APK is signed and walked, the `android-ahead` job of `release-artifacts.yml` dispatches `android-play.yml` at the tag (`destination=alpha`, `release_status=completed`), before the release is public ([Android first](#android-first)); `play-testing` does it after `publish` for a release whose Android had to wait. It never runs for a beta (a beta tag skips the job) or a candidate (nothing is published). The testers' track is `alpha` (Closed testing – Alpha, the Google Group `mewla-testers`); Play delivers the build to them once it clears Play's review. The upload job:

- takes the AAB of that exact tag, built and verified in the build job (the only one that holds the upload key);
- checks `versionCode` is above every code on every track, so it only goes up; a code the track already carries is a finished upload and the run passes without uploading (a re-run, or `play-testing` re-run, is harmless);
- sends the `release-notes/<version>.json` text as the en-US "What's new" (`scripts/play-whats-new.py`: each Android highlight as "title: line", then the fixes, whole bullets dropped from the end to fit Play's 500 characters; a beta reads its stable version's file);
- commits the track release, then opens a second, read-only edit and fails unless the track shows the `versionCode` (the edit is deleted). The run's log prints every track's releases, so what Play holds is in the run.

The Play scripts of a run come from the workflow's own commit, not the built tag, so a tag cut before a script existed is still uploaded by today's. Recovery stays a manual dispatch (below). `scripts/google-play-upload.py --status --package ai.mewla --service-account KEY` prints every track's releases and testers' groups and changes nothing. The run's title names the tag and track (`Android Google Play vX.Y.Z alpha`): that is how [`released.py`](#released) finds it.

The bundle is built with `MEWLA_ANDROID_DISTRIBUTION=play-store` (`./scripts/android-release-apk.sh --aab`, Gradle `bundleRelease`, arm64-v8a). That channel leaves out `REQUEST_INSTALL_PACKAGES`, the self-update `FileProvider` and the in-app GitHub update check; Play delivers updates, and the app shows them: its `update.*` host (`client/android/app/src/play/.../update/UpdateHost.kt`) uses Google Play's In-App Updates (`com.google.android.play:app-update`, flexible flow), so the cat's hint and Settings' Update button appear when Play reports a newer build, the download runs in the background, and "Restart to update" (never automatic) completes it. A build Play does not own (sideloaded, preview, debug) shows nothing. Proof without a Play account: `-Pmewla.channel=play -Pmewla.playUpdateFake=true` plays Play's side with Google's `FakeAppUpdateManager` (never with the release keystore). The bundle is signed with the existing release key (`C2:FC:5B…:A4:FD`), which is also the Play upload key. With Play App Signing set to that same key, an install from Play and an install of the GitHub APK have the same signature and can update each other.

### Dispatch

| Input | Values |
| --- | --- |
| `ref` | Any ref that has the Play channel for `artifact-only`; an exact reviewed `vX.Y.Z` / `vX.Y.Z-beta.N` tag for an upload, so a `versionCode` is never spent on an unreleased commit |
| `destination` | `artifact-only` (default), `internal`, or `alpha` (the default closed testing track) |
| `release_status` | `draft` (default) or `completed`. Play accepts only `draft` until the app's first release has been rolled out in Console |

```bash
# Build and verify only; the AAB is a 14-day workflow artifact.
gh workflow run android-play.yml --ref main -f ref=main -f destination=artifact-only

# Recovery: upload a release tag to closed testing (what android-ahead dispatches for every stable release).
gh workflow run android-play.yml --ref main -f ref=vX.Y.Z -f destination=alpha -f release_status=completed
```

The store listing's words and pictures have their own workflow, [`android-play-listing.yml`](../.github/workflows/android-play-listing.yml): it replaces the en-US short and full description, phone screenshots, 7-inch and 10-inch tablet screenshots (16:9, 1920x1080) and feature graphic with `docs/internal/play-listing/` (rendered by `docs/internal/store-art/render.sh`) through the Play Developer API and google-api-python-client (`scripts/google-play-listing-images.py`), commits the edit (Play sends it for review; while Google still reviews earlier changes the commit is refused rather than restarting that review), then reads the words back and lists each image type to check its sha256. Nothing else in the listing changes, and no release writes to it. `mode=read` prints what Play has now, `mode=validate-only` uploads, validates and discards. The service account needs *Manage store presence* for this.

```sh
gh workflow run android-play-listing.yml --ref main -f mode=commit
```

Every run checks the built AAB with `scripts/verify-aab-play.py` and the pinned bundletool:

- package, `versionName` and `versionCode` match `client/ui/nsh.json` and the derived code; `targetSdkVersion` is 36;
- no `REQUEST_INSTALL_PACKAGES`, `SYSTEM_ALERT_WINDOW`, `USE_EXACT_ALARM` or `USE_FULL_SCREEN_INTENT`, and no app-update `FileProvider` in the merged manifest (`SCHEDULE_EXACT_ALARM` stays available without a `maxSdkVersion` cap so users can grant Alarms & reminders);
- nothing of the GitHub channel: no Phone use service, receiver, accessibility service or `WRITE_SECURE_SETTINGS`, and no in-app update (`-Pmewla.channel=play` links neither module);
- of the phone's data only the kinds in `PLAY_KINDS` ([below](#the-phones-data-on-play)): no permission, component or class of another kind;
- only arm64-v8a libraries, every `.so` has 16 KB ELF `LOAD` alignment, and every split APK bundletool generates passes `zipalign -c -P 16`;
- the universal APK carries the Ghostty notice and passes the native import check;
- the upload certificate SHA-256 is the Play upload key's (`EXPECTED_CERT` in `scripts/verify-aab-play.py`), not the release key's.

The build job then prints the planned Play API calls with `scripts/google-play-upload.py --dry-run`. The upload job runs only for `internal` or `alpha`, in the `google-play` environment, with the uploader from the workflow commit. It never holds the signing key. It opens one edit, uploads the bundle, checks the `versionCode` and SHA-256 Play reports, sets the track release and commits; on any failure it deletes the edit. `--validate-only` (local use) lets Play validate the edit and then discards it.

### Secrets

| Secret | Where | Purpose |
| --- | --- | --- |
| `ZEN_ANDROID_KEYSTORE_BASE64`, `ZEN_ANDROID_KEYSTORE_PASSWORD`, `ZEN_ANDROID_KEY_ALIAS`, `ZEN_ANDROID_KEY_PASSWORD` | repository (already set) | The release keystore: signs the GitHub APK, and is Play's app signing key (uploaded once, encrypted) |
| `MEWLA_PLAY_UPLOAD_KEYSTORE_BASE64`, `MEWLA_PLAY_UPLOAD_KEYSTORE_PASSWORD`, `MEWLA_PLAY_UPLOAD_KEY_ALIAS`, `MEWLA_PLAY_UPLOAD_KEY_PASSWORD` | repository | The Play upload key: signs every AAB `android-play.yml` builds. Made 2026-12-07 with no copy outside the secrets; if lost, Play Console can reset the upload key |
| `MEWLA_PLAY_SERVICE_ACCOUNT_JSON` | environment `google-play` | The full JSON key of the Play Developer API service account |

### The phone's data on Play

`PHONE_KINDS` in `scripts/verify-aab-play.py` lists what each kind of the phone's data puts into a build, and `PLAY_KINDS` the kinds the Play build has: those Google does not want to approve first. SMS, call log, health and photos each need a declaration in Play Console, and so does location with Mewla closed; files are not asked for there. Their code and manifest entries are in `client/android/phonedata/src/github` (SMS and the call log: `src/messages`), so the Play bundle holds nothing of them. The merged manifest is checked on every pull request that touches the Android host (`client.yml`), the bundle in `android-play.yml`.

- **A bundle with a permission whose declaration is missing or refused blocks every release of the app, on every track**, closed testing too. So a kind goes into the Play build only after Google approved its declaration: move its files from `src/github` to `src/main`, its manifest entries with them, and its name into `PLAY_KINDS`.
- **SMS and the call log are allowed on Play only while Mewla is the phone's default assistant** (`WhileAssistant` in `phonedata`): the role is looked at for every answer, and when another app takes it both are disconnected. `-Pmewla.channel=play -Pmewla.messages=true` builds the app that way, to show Google and film the declaration's video. `verify-aab-play.py` refuses such a bundle until `sms` and `call_log` are in `PLAY_KINDS`, and no workflow sets the property.
- **The Data safety form has to say what the bundle can read before the bundle is on any track.** What it says for the kinds of now is in `docs/internal/play-listing/listing.md`. Every stable release goes to `alpha` by itself, so a change of `PLAY_KINDS` waits for the form before it is merged.
- Before Android's own question the Play build shows what is read, whether also with Mewla closed, and where it goes (Google's prominent disclosure): the kind's sheet, `saysFirst` in `client/ui/more/extensions/PhoneData.tsx`.

### Play Console checklist

Do these once, in order. Steps 1–4 and 6 are in Play Console or Google Cloud; nothing here needs a code change.

1. **Create the app.** Play Console → *Create app*: name `Mewla`, default language, *App*, *Free*, accept the declarations. The package name `ai.mewla` is fixed by the first uploaded bundle.
2. **Prepare Play App Signing with the existing key.** You choose the signing key when you create the first release (step 6), but get the export ready now. In *Test and release → App integrity → Play app signing*, or in the first release's signing dialog, choose *Use existing app signing key from Java keystore* (wording varies: *Export and upload a key from Java keystore*). Download `pepk.jar` and the encryption public key it offers, then on the machine that holds the release keystore:

   The release keystore lives only in CI secrets, so the export is a workflow: dispatch `android-play-signing-export.yml` with `encryption_key_b64` (the base64 of that public PEM) and download the artifact `mewla-play-signing-key` (`mewla-signing-key.zip`, encrypted to Google, kept three days). It is the same command as `java -jar pepk.jar --keystore … --alias … --output=mewla-signing-key.zip --include-cert --rsa-aes-encryption --encryption-key-path=encryption_public_key.pem`.

   Do not accept the Google-generated key. That key is permanent, and GitHub APK installs could never update to Play builds, or back.
3. **Create the service account.** In Google Cloud Console, pick or create a project, enable *Google Play Android Developer API*, then *IAM & Admin → Service accounts → Create*. It needs no Cloud role. Under *Keys → Add key → JSON*, download the key. In Play Console *Users and permissions → Invite new users*, enter the service account email. Under *App permissions*, add Mewla with *View app information* and *Release apps to testing tracks*. Then in GitHub *Settings → Environments*, create `google-play`, optionally require a reviewer, and add the secret `MEWLA_PLAY_SERVICE_ACCOUNT_JSON` with the whole JSON file as its value. Delete the downloaded file afterwards.
4. **Set up the testing tracks.** *Test and release → Testing → Closed testing*: use the default *Closed testing – Alpha* track (API name `alpha`), add a tester email list with at least 12 testers (personal developer accounts need 12 testers opted in for 14 days in a row before production), and pick the countries. Under *Internal testing*, add yourself as a tester.
5. **Build the first AAB.** Dispatch `android-play.yml` with the release tag and `destination=artifact-only`, then download the `mewla-android-play-v<version>-<versionCode>` artifact.
6. **Upload the first release by hand.** The Play API can only address an app after a bundle has fixed its package name, so the first upload goes through Console. In *Internal testing → Create new release*, pick the signing key from step 2 and upload `mewla-signing-key.zip`. Upload the AAB, then save and roll out. Check *App integrity*: the app signing certificate SHA-256 must be `C2:FC:5B:09:…:BD:CD:A4:FD` (the release key, so the GitHub APK and Play installs update each other) and the upload certificate `11:2F:41:F7:…:7C:D9:D9`.
7. **Later releases go through the workflow by themselves** (above): every stable release is uploaded to `alpha` as `completed`. A manual dispatch with `destination=internal` or `alpha` is for recovery; use `release_status=draft` only while the first rollout is not done. Each upload needs a new `versionCode`; release tags already increase it.

### Android moved to ai.mewla

Mewla's Android package changed from `com.daoleno.mewla` to `ai.mewla` for Google Play (owner, 2026-12-07; permanent once published). Another package installs beside the old one, so nothing updates across. The last `com.daoleno.mewla` release (0.4.58, the bridge) carries the old app's pointer to the new one (`client/core/update/moved.ts`): a one-time card and a permanent row in Settings → About, on Android and on iOS, that open `https://mewla.ai/get/android` or `/get/ios`. Those pages (`site/get/`) are the one stable address per platform: change where they lead (Play, the GitHub APK, the App Store) and the old app never needs another update. Both are dormant until `site/get/moved.json` says `{"android": true}` or `{"ios": true}`: flip it once the new app's download is real. The Android page offers three channels as tabs, each a guided path (`#play`, `#beta`, `#apk` open one): Google Play, the Play beta (the default while Play is not public: join the Google Group `mewla-testers`, become a tester at `https://play.google.com/apps/testing/ai.mewla`, install from Play) and the APK (download, allow the install); pairing and removing the old app close every path. Its APK button links `releases/latest/download/mewla-android-arm64.apk` (the alias above), with no GitHub API call. Put the Play link in `moved.json` as `"play": "https://play.google.com/store/apps/details?id=ai.mewla"` the day Play is public: the Google Play tab then becomes the default, with the install button, and the beta and APK stay. The site's Get Mewla Android button leads to the page. Its two app pictures are the app's own screens on the lane phone (`scripts/shots/product-shots.sh android`). The old update check reads an `ai.mewla` release as no update at all, not as a failure, so the old package's row stays quiet. The release after the bridge is the first `ai.mewla` one; people still on 0.4.57 or older keep "Retry" on their update row until they move by hand.

## iOS update notice (TestFlight)

A Preview build archived for TestFlight carries the build-time channel `testflight` (`MEWLA_IOS_DISTRIBUTION`, set by `ios-release.yml` for tag pushes and for Preview `destination=testflight` dispatches; any other iOS build, including local and Production, stays silent). It shows the same About "Update available" row and drawer dot as Android, and the button opens TestFlight on Mewla's page (`itms-beta://beta.itunes.apple.com/v1/app/<app id>`, falling back to the public link, then testflight.apple.com).

An uploaded, `VALID` build is not installable: the app's public group (`Mewla` for `ai.mewla`, `Mewla Preview` for the friend team's Preview) gets it only after Beta App Review. [`ios-testflight-available.yml`](../.github/workflows/ios-testflight-available.yml), the last job of **iOS TestFlight review** (started by App Store Connect's webhook, plus a daily sweep; one run per app), therefore asks App Store Connect (`scripts/testflight-available-build.py`) for the highest-numbered non-expired, processed build in the group whose external beta state is `BETA_APPROVED` (what App Store Connect reports for every reviewed Mewla build) or `IN_BETA_TESTING`, and publishes the app's manifest (the Preview's `testflight-manifest.json`, which its shipped builds read; `ai.mewla`'s `testflight-manifest-ai.mewla.json`) plus its Ed25519 signature (the same updater key as the release manifest) to a rolling prerelease tagged `ios-testflight`. That release is never Latest and is outside the versioned releases' exact asset sets. The manifest carries the bundle ID, the build's release as `marketing_version` (X.Y.Z, named from the build number: a Preview build's own marketing version is its train, `0.4.9` for every 0.4.x, see [iOS CI release](ios-ci-release.md)), build number, the app's ID (the `MEWLA_ASC_APP_ID` or `MEWLA_ASC_PREVIEW_APP_ID` variable) and the public link. The app verifies the signature, rejects another bundle ID, and announces the build only when its build number is higher than its own, which every newer release's is; the version it shows is the release, so testers read "v0.4.10", not "0.4.9". The manifest only moves forward. The ASC key, the signing key and the write token live in three separate jobs.

[`ios-testflight-review.yml`](../.github/workflows/ios-testflight-review.yml) (**iOS TestFlight review**, on each App Store Connect build event through the webhook receiver, daily at 03:47 UTC as a safety sweep, and on dispatch) writes where the newest Preview builds stand into its job summary: each build's number, its Beta App Review state, TestFlight's external state and whether it is in `Mewla Preview` (`scripts/testflight-review-state.py`). Once a build in the group has passed review, it turns the group's public TestFlight link on if it is off, and prints the link; if App Store Connect refuses, the summary says what to click. It then runs the Beta App Review queue (`scripts/testflight-review-queue.py`, see [iOS CI release](ios-ci-release.md)): once the build in review is approved or rejected, it submits the newest build waiting behind it and expires builds superseded before they were submitted; `dry_run` only reads. Its review job holds only the Preview ASC key and writes nothing to the repository; the availability job it calls last publishes the manifest.

## Build-time baseline and optimization

Android SDK setup explicitly requests `platform-tools` because the action's default also requests the removed SDK package `tools`. The following install step retains the pinned Android platform, build-tools, NDK, and CMake packages.

Until v0.4.3 one job built the Linux and Windows daemons one after the other: the engine for three targets (675 s), the web UI (176 s, most of it the browser terminal's WebAssembly VT), then three Go builds (357 s), 1217 s in all, and the macOS job built its own engine and web UI again (438 s). From v0.4.4 to v0.4.12 the engine for each of the four targets and the one web UI built at the same time, each on its own runner and fresh, and were handed to the daemon builds as artifacts of the same run: the engines took 3:30–5:42, the WebAssembly VT about 2:50, a pinned Zig download once 2:01, and each Go cross build 2–4:46 with no cache for its target, so v0.4.12's daemons were ready 10:34 into the run. Since then the engines, the WebAssembly VT, the pinned Zig tarball and each target's Go build cache come from `main` like the Android Ghostty library (below), and each daemon build restores its own engine instead of waiting for an engine job. `build-daemon-linux.sh` takes the engine when its manifest matches `native.lock.json` and the library its recorded sha256 (otherwise it builds it), and `--web-ui prebuilt` takes the staged `daemon/webui/dist` after `scripts/web-page-root.py` finds that its page loads every file from the site's root. So the macOS daemon embeds the same web UI as the others, built on Linux. The per-target intermediates (`daemon-part-*`) are kept one day; the published artifact names did not change. The Android APK helper verifies pinned Ghostty terminal libraries before the client's Gradle build. CI on release tag pushes and manual `ci.yml` dispatch builds the release-shaped daemon binaries; official certificate verification remains in the release workflow, and `release-artifacts.yml` rebuilds the daemon archives before publishing.

GitHub scopes a cache to the ref that saved it: a tag run can read `main`'s caches, but no later run can read a tag's. Until v0.2.5 every release saved a 2.2 GB Gradle cache under its own tag, keyed on the app's version file, so the next release always missed it. In v0.2.5 the Android Gradle step took 642 s with 131 of 996 tasks from cache, and the release was public 13 min 33 s after the tag; the daemon archives had been ready after 2 min 38 s.

Now [`native-cache.yml`](../.github/workflows/native-cache.yml) is the only writer of the Android caches. On `main` it runs the client's release APK build with debug signing and no secrets whenever its Gradle files, the terminal bridge, `native/terminal-vt` or the Ghostty scripts change, every five days so the entries are not evicted, and on dispatch. It saves the Gradle home (keyed on dependencies, not the app version), the verified arm64 Ghostty output, and the pinned Zig and Ghostty source. CI and the release only restore them, through the shared [`android-native`](../.github/actions/android-native/action.yml) action, so their cache keys cannot drift. v0.2.6 was the first release on this setup. Its desktop archives were public 3 min 26 s after the run started, and the APK was attached at 8 min 13 s. The Gradle step took 331 s, with 386 of 996 tasks from the restored cache. The rest is mostly CMake, which Gradle cannot cache, plus the app module, which changes with every release. `build-libghostty.sh` and `build-libghostty-ios.sh` bootstrap the pinned Zig themselves through `scripts/lib/zig.sh`, so no workflow installs Zig.

The same action installs a pinned ccache and points CMake at it through `CMAKE_C_COMPILER_LAUNCHER`/`CMAKE_CXX_COMPILER_LAUNCHER`, so the terminal bridge's C++ objects come from the warmer's cache. The NDK is reinstalled on every runner, so ccache checks the compiler by content. The warmer, CI and the release each print `ccache --show-stats` after the build.

`native-cache.yml` is also the only writer of the desktop release caches in the shared [`desktop-release-cache`](../.github/actions/desktop-release-cache/action.yml) action. Its `desktop` jobs build each Linux and Windows daemon as a release does (against a stand-in web UI), saving the pinned Zig tarball, the target's `libghostty-vt` and its Go and `zig cc` caches; `web` builds the WebAssembly VT and `darwin` the macOS engine on `macos-latest`. The engine and VT keys hash only what derives them (the lock, the build scripts, the packer sources), so an ordinary merge leaves them warm; the Go cache is keyed on `daemon/go.sum` and restored by prefix, so a release recompiles only the packages that changed. The trust boundary is the one the Android cache already had: a release uses an output `main`'s own workflow built, and only after `build-libghostty-desktop.sh` or `build-libghostty-web.sh` finds its manifest equal to the current derivation and its sha256 intact.

The Gradle home was 4.1 GB compressed (9.6 GB on disk) by v0.4.12 and took 56 s to restore: 3.3 GB of it belonged to Gradle 9.3.1, carried along by the prefix restore after the wrapper moved to 9.4.1, and 3.4 GB were artifact transforms. On the same runner an APK build took 146 s with all of it, 138 s without 9.3.1 and 147 s without the transforms too. The warmer now prunes both before saving (`android-gradle-v2-`). The release APK also skips `lintVitalProductionRelease`: `client.yml` runs lint on `main` in its `assemblePreviewRelease` build of the same sources.

`native-cache.yml` also has an `xcode-27` job that is the only writer of the iOS caches in the shared [`ios-native`](../.github/actions/ios-native/action.yml) action: the verified iOS Ghostty XCFramework, the pinned Zig and the signed Ghostty release tarballs (no secrets). `ios-release.yml` and `client.yml` only restore them. Before this, the iOS release saved those caches under the tag and rebuilt the XCFramework (about 4 minutes) on every release. Xcode DerivedData remains uncached because signed, identity-sensitive intermediates are large and the observed evidence does not justify that risk and complexity.

The iOS Ghostty build carries one workaround for an Xcode and Zig mismatch: Xcode's macOS SDK lists `libSystem` as arm64e only while Zig wants an exact arm64 match, so `scripts/build-libghostty-ios.sh` builds against a patched SDK clone and `scripts/zig-xcode-compat/xcrun` points Zig at it. (There used to be a second one, a patch to Zig 0.15.2's bundled libcxx for an undeclared `INFINITY` under the Xcode 27 SDK. Zig 0.17.0, which the pinned libghostty-vt release requires, builds libcxx against that SDK unpatched, so the patch, the private Zig lib dir and the `zig_lib_patches` manifest field are gone.) A separate `xcode-27` job in `native-cache.yml` (so that a red result never blocks the iOS cache refresh) runs [`scripts/check-zig-xcode-compat.sh`](../scripts/check-zig-xcode-compat.sh), which reads the SDK's libSystem stub. It passes while the workaround is still needed and fails, naming what to delete, once it is not. The job runs every five days, so the workaround cannot outlive its reason unnoticed.

The generated Screen viewer bundle (`client/ui/more/screen/viewerSource.ts`, noVNC 1.7.0 pinned in the root `package.json`) stays in the repository because the app's WebView loads no remote scripts. The `client` job in `ci.yml` runs `bun client/ui/more/screen/runtime/generate.mjs --check`, which fails when the bundle no longer matches what the pinned noVNC regenerates.

The vendored diagram renderer (`client/core/mermaid/pele.js`, Pele 1.13.0 pinned in the root `package.json`) is checked the same way: the `client` job runs `bun client/core/mermaid/vendor-pele.mjs --check`, which fails when the file no longer matches the pinned package.

Watch:

```bash
gh run list --workflow=release-artifacts.yml --limit 5
gh run watch
```

### v0.4.49: one dispatch to Latest

v0.4.46 to v0.4.48 took 1 h 11 min to 2 h 23 min from the release Worker's start to Latest; their tag runs took 12 to 49 min of that, and the rest was a candidate run, gates by hand on an emulator and a Mac, and a Prepare commit waiting for its own CI round. v0.4.49 was the first release of the path above: its What's New was pushed and the dispatch made at 12:32:21 UTC, the preparation took 19 s, and the release run's jobs on a warm cache took: the APK 3:50, the Android shards 6:30 (`first-run` with Brain's reply included), the Mac job 5:56 (thin LTO off: the app's compile went from 273 s to 25 s, its zip from 60.85 to 61.17 MB; notarization 103 s, the `.dmg` launch smoke 17 s). The build and gate work is therefore about 7 to 8 min from the dispatch to Latest, and 8 to 11 min in practice: a release takes two macOS runners (`mac-app` and `daemon-darwin`, which `stage` waits for), and other Mac workflows compete for them, so the floor is macOS runner availability, then the Mac job itself (cache restore 69 s, daemon 65 s, notarization 103 s). v0.4.49 itself took 20 min 15 s, because its first attempt was blocked by two nondeterministic failures (an emulator's "Pixel Launcher isn't responding" over the pairing prompt, answered Wait since; and launchd refusing the app's daemon agent once with EX_CONFIG, which the same step had passed an hour before), reported in "Release blocked: v0.4.49", and a re-run of the failed jobs at the same tag published it 6 min 35 s later. macOS runners are shared by every Mac workflow, so a queue for one adds minutes: v0.4.49's macOS daemon waited 5 min for its runner and finished at 8:31, which in a clean pass would have held `stage`, and so the release, until about 9:30. Since v0.4.50 the darwin archive is the Mac app's own daemon, so a release takes one macOS runner.

### v0.4.50: one macOS runner

Since v0.4.50 `mac-app` builds the daemon with the release's web UI (fetched from `web-ui` while the job runs), checks the app's own `Contents/Helpers/mewla` (arm64, macOS 12.0, Developer ID, `--version`, `daemon/releasesmoke`, 6 s) and hands that file to `stage` as `mewla-daemon-binaries-darwin-<tag>`; the published `mewla-darwin-arm64` has the helper's sha256. `daemon-darwin` builds only a beta's. The first run of v0.4.50 built and gated everything (`release-ready` at 8:22, the Mac job 0:26–8:20) and published nothing: `daemon-darwin`, now skipped, was still a need of `release-ready`, and a job skipped anywhere upstream of a job skips it unless its `if:` uses a status function, so `publish` was skipped. With that need removed the run at the same tag published in 11:44, 3:49 of it the macOS runner's three `dial tcp … i/o timeout`s to api.github.com while it waited for the web UI (4 s in the candidate before it). A release is therefore 8 to 10 min from the dispatch to Released on one macOS runner: the first run, without a stall, was ready 8:49 after the dispatch (Released about 45 s later), and the Mac job is the floor, 6:40 to 7:54 depending on the runner (cache 71–92 s, daemon 52–68 s, app 40–49 s, notarization 101–105 s, launch smoke 14–24 s). The Mac job now waits on the artifacts API for the web UI: a stall costs minutes, and an outage blocks the release at that step's 15 min timeout. A beta tag still skips `mac-app`, and so its `publish`, the same way.

## OTA updates

The phone apps take a release's client/ui without a new app: each stable release also ships it as a signed NSH package (`.nshpkg`), which an installed Android or iPhone app downloads in the background and runs soon after, without waiting for a cold start (On the phone, below). A whole-app release still goes through the release watch and the stores as before; OTA only adds a faster path for the code.

**Store policy: an iPhone gets no new feature before Apple has reviewed it.** The two sentences with the rule, as Apple words them (read 2026-12-24):

- App Review Guideline 2.5.2 (guidelines last updated 2026-10-16): "Apps should be self-contained in their bundles, and may not read or write data outside the designated container area, nor may they download, install, or execute code which introduces or changes features or functionality of the app, including other apps."
- Developer Program License Agreement 3.3.1(B) (last updated 2026-10-29): "Interpreted code may be downloaded to an Application but only so long as such code: (a) does not change the primary purpose of the Application by providing features or functionality that are inconsistent with the intended and advertised purpose of the Application (b) does not bypass signing, sandbox, or other security features of the OS; and (c) for Applications distributed on the App Store, does not create a store or storefront for other Applications."

A package is NSH bytecode and its JavaScript source, both interpreted, and can call only the native parts the reviewed app already has. The licence allows that; 2.5.2 refuses one that brings or changes a feature. So a stable release's package goes into the iPhone feed (`scripts/ios-ota.py`):

- **once Apple has approved that release's build** for the App Store (matched by build number, never by the store's version string: 0.5.3 may be on sale as "0.5.0"), or
- **at once when the release only fixes things**, declared at its dispatch: `gh workflow run release-next-beta.yml --ref main -f iphone_fix_only=true`. It is off by default, nothing guesses it, and it is written into the release's annotated tag (`iPhone-update: fix-only`), its release notes and the dispatch run's summary. It means: no new feature since the version on the App Store. A package carries everything since then, so it goes at once only when every release back to an approved one was fix-only too; on top of an ordinary release that is still waiting, the fix waits with it and follows as soon as Apple approves that one.
- **Never** for a release Apple has rejected, nor for a fix on top of it. A fix-only release already sent is not pulled back by a later rejection: that is what the declaration answers for. A release the App Store skipped (a newer one took its turn while another was in review) reaches iPhones inside the next approved one.

The iPhone feed only moves forward: a package older than the newest one the feed was given is left out. Android takes every stable release at publication, as before: an OTA release carries UI and logic fixes only, never a new major feature.

What a package can change: client/ui and client/core (screens, logic, styles, imported images and fonts). What it cannot: anything native, the NSH runtime, capabilities, URL schemes, the keys. Those take a new app build.

| Piece | Where |
| --- | --- |
| Feed (manifest + package) | A rolling prerelease per platform and native key, `ota-android-<key>` and `ota-ios-<key>` on this repository's GitHub Releases, never Latest: `https://github.com/daoleno/mewla/releases/download/ota-<platform>-<key>/latest.json`, its `latest.json.sig` and `com.daoleno.mewla-<build>.nshpkg` (this one and the one before are kept). The same host as the Mac's `latest.json`, in a directory of its own, because NSH reads the signature beside the manifest. |
| Native key | `scripts/lib/ota.py key android` or `key ios`: a hash of everything a package cannot change (`client/android` or `client/ios`, `client/native`, `native/terminal-vt`, the NSH pin in `client/scripts/fetch-nsh.sh`, `client/ota/keys.json`, `client/ui/nsh.json` without its version; the hosts' tests, `client/ios/Tests`, `client/ios/UITests` and Android's `src/test`, are in no app and do not count). A release that changes any of them starts a new feed, so a package only ever reaches apps built from the same native code: an app never asks for another key's feed. The release checks the feed and keys inside its own APK (`ota-release.yml`) and IPA (`scripts/verify-ios-artifact.sh`) with `ota.py check`. The version bump of a "Prepare" commit does not change it. The native code of 0.5.21 and 0.5.22 keeps the key it was released with, when tests still counted (`RELEASED` in the script), until the next native change. |
| Gates on the phone | The feed URL of the app's own key (baked in at build); the manifest's signature (`publicKey`); the package's signature by a release key the pinned root certified for `com.daoleno.mewla`; a build newer than the app's and than any it accepted; `minRuntime` no newer than the app's NSH. Checked at download and again by NSH's launcher at every start. |
| Build numbers | The package's build and the app's are both the release identity's version code (`scripts/lib/release_identity.py version_code`), so a newer app build replaces an older package and a package of the same release never runs. |
| App config | Release builds only: Android writes `assets/nsh/assets/nsh-updater.json` (`client/android/app/build.gradle.kts`, `otaConfig*`), iOS `nsh/assets/nsh-updater.json` (`client/ios/project.yml`). Debug and Dev builds carry none and run their own code. |
| Public keys | `client/ota/keys.json`: the package root (`roots`) and the manifest key (`publicKey`). |
| Private keys | Repository secrets only: `MEWLA_OTA_RELEASE_KEY` and `MEWLA_OTA_RELEASE_CERT` (sign packages), `MEWLA_OTA_UPDATE_KEY` (signs the manifest), `MEWLA_OTA_ROOT_KEY` (certifies release keys; used only by `ota-certify.yml`). No file of any of them is kept. |

**Pipeline.** Once a stable release is published, `release-artifacts.yml`'s `ota` job dispatches [`ota-release.yml`](../.github/workflows/ota-release.yml) at the tag. `validate` checks that the tag is a published stable release on main. `ios-gate` (environment `apple-release`: the App Store Connect key, no OTA key, no write token) asks what Apple has approved and says whether iPhones may take this release; its answer and reason are in the run summary. `ota-package` holds the OTA keys and no write token: it runs `nsh publish` with the release's version and build, `nsh verify` against the pinned roots and `nsh update-manifest` once per feed (both phones get the same package). A gate that says no, or fails, stops the iPhone feed only. `ota-publish` holds the write token and no key, one job per feed so that one's failure leaves the other alone: it uploads the package first, then the manifest and its signature, then reads all three back from GitHub. A failure here never holds the app release, which is already public. Betas publish no OTA package.

**Job outputs.** GitHub drops a job output that holds part of a secret, and each line of a multi-line secret counts on its own: the release certificate is JSON, so a `{` is enough (v0.5.9: the list of feeds was JSON, so no publish job was made). So these jobs hand on plain words only (the tag, `true`, `android ios`), the publish job reads each feed's name and package from the signed manifest, and an output that does not arrive fails a job with a sentence saying so. `-f dry_run=true` builds and signs for both phones, whatever Apple says, and writes to no feed: it is how a change to this workflow is proven on GitHub.

**When Apple approves.** Nobody starts anything. [`ios-testflight-review.yml`](../.github/workflows/ios-testflight-review.yml) already runs on App Store Connect's webhook (an App Store version changed state) and daily; its `iphone-update` job compares what may go with what each iPhone feed holds, and `iphone-update-send` dispatches `ota-release.yml` on main with `platforms=ios` for what is missing. A run that finds the feed up to date dispatches nothing, a publish that failed is sent again by the next one, and `dry_run` only says what it would send. A hand dispatch of `ota-release.yml` at a published stable tag sends it again; the iPhone feed takes it only if the gate agrees and nothing newer is there. The first release with an iPhone feed is 0.5.9.

**On the phone.** The app checks the feed at start, when it comes back to the foreground and while it stays there, at most every ten minutes, and sooner (two minutes) when the computer it is on runs a newer Mewla (`client/core/update/packageUpdate.ts`). It downloads in the background, a newer package in place of one that still waits (NSH resumes a partial download and refuses a file whose size or SHA-256 differs from the manifest's). The package runs from the next start of the app's code: a cold start, **Restart** in Settings → About, or the app's own when it comes back after at least a minute elsewhere and a restart costs nothing. NSH cannot restart a phone app into a package, so the hosts do it in place, in the same process (`update.restart`, `OtaLaunch.restart`), never while the running package is on its own trial. "Costs nothing" is no typed text, attachment, terminal, screen, open sheet, keyboard, pairing or browser sign-in (each says so through `client/ui/shell/held.ts`), a page that comes back whole by its route, and nobody returning through a notification, a link or a shared file (`client/core/shell/keptPlace.ts`); the open pages and where each chat was read to come back. While a package waits, About says "0.5.46 → 0.5.47" with **Restart**, never "Up to date", and home's cat carries the update dot. A whole-app update is offered only when it is newer than the code running or waiting. NSH's launcher runs a new package on trial. If its code fails to load, NSH deletes it, and the app starts again at once on the code before it (`OtaLaunch.kt`, `OtaLaunch.swift`). After 10 s it is installed. The app remembers the build that failed and does not fetch it again; the next release's is fetched as usual. A trial that ends without a verdict (the app was closed or crashed within the 10 s, which look the same) gets the build one more try. Anything wrong with a package is logged and the app runs the code before it. Settings → About shows the running build: `Build 49199, over the air on app 0.4.90`, or the app's own `Build 49099`.

**How it starts.** Mewla's phone apps embed NSH rather than run as `nsh package` apps: `NshView.loadAssetBundle(dir)` and `NshAppView.loadBundle(at:)` run a newer downloaded package when the bundle carries `assets/nsh-updater.json`.

**Proof.** `client/scripts/ota-proof.sh` walks it on the Android emulator or the iOS Simulator with throwaway keys and a feed on loopback: a newer package, one that throws at load, another native key's feed, a trial cut short, two packages taken over in place on coming back from another app and one that throws there, a package signed by another root; on Android also that a screen reader finds no old screen after a restart in place, and on Android early updates turned on and off. Run it after a change to the update path or a new NSH; on CI, on both, it is `gh workflow run client.yml -f ota=true`.

**Keys.** The apps trust only the root, so a new release key needs no app: make one (`nsh keygen release`), dispatch `ota-certify.yml` on main with its public half (it prints the certificate), then `gh secret set MEWLA_OTA_RELEASE_KEY < release.secret` and `gh secret set MEWLA_OTA_RELEASE_CERT < release.cert`, and delete the files. The certificate made on 2026-12-18 runs 10 years, and an installed package stays valid after it ends. To rotate the root: add the new root's public half to `client/ota/keys.json` `roots`, next to the old one, and ship app builds. Certify the release key with the new root once those apps are out, and drop the old root later. A lost root key is recovered the same way: apps built before the new root take no further packages until they update. To withdraw a bad package, publish a fixed release (a higher build); NSH never runs an older build once a newer one was accepted.

### Early updates

**Settings → Labs → Early updates**, off by default and kept on the phone: an Android phone then takes the package of each change merged into main, not only the releases'. iPhones have no switch and no early feed, for the reason above (guideline 2.5.2).

- **Merge to feed.** [`ota-early.yml`](../.github/workflows/ota-early.yml) runs on each push to main that touches `client/ui`, `client/core` or the packages they import. It runs what can break in such a package, `ci.yml`'s `client` and `client-ui` jobs (a test keeps the lists the same; without the UI tests of Mewla for Mac's own screens, and on six machines), builds and signs the package beside them, and publishes when all pass. It is a workflow of its own because `ci.yml` takes one push of main at a time and waits for macOS and Windows machines. Of several pushes waiting, the newest runs, with the others' changes in it. The run's summary says how long after its commit the package was live. A red check publishes nothing.
- **Feed.** `ota-android-<key>-early`, a rolling prerelease beside the released one, signed by the same keys, for the same native key. The app may ask for it because its `nsh-updater.json` says `"packages": {"source": "runtime"}`; NSH holds it to the same roots and manifest key. The app asks both feeds and takes the newer build, so an early phone never misses a release.
- **Version.** `0.5.12-early.3` is the third change on main after 0.5.11, build 51203: above 0.5.11 (51199), below 0.5.12 (51299), which replaces it. At most 98 fit between two releases; past that there is none until the next (`scripts/lib/ota.py early` says why in the run's summary). It is no release: it leaves no "Updated to" line in Brain's chat.
- **Native changes.** After a change to native code main's packages cannot run on the released apps, so there are none until the next release's app is out; phones then need that app once, as for any release.
- **Off again.** When something would be lost (an attachment, an unsaved edit, a terminal in use) the app asks first, as Restart does. The host then drops every package (`update.release`) and the app's own code starts at once, on the same page, then takes the released package. The app's data is not touched. A release that already waits is simply started.

`ota-early.yml` on a branch (`ota-early/**`, or by hand) checks, builds and signs with keys it makes for the run, and writes to no feed: only main's code ever gets a signature the apps trust.

## Mewla for Mac

[`macos-release.yml`](../.github/workflows/macos-release.yml) makes the Mac app's release files; the release track calls it (`mac-app`) and `publish` uploads them. It needs, in the `app-store-connect-preview` environment, `MEWLA_MAC_DEVELOPER_ID_P12_BASE64` and `MEWLA_MAC_DEVELOPER_ID_P12_PASSWORD` (the Developer ID Application certificate with its private key), `ZEN_ASC_API_KEY_BASE64` and `ZEN_ASC_KEY_ID` (the App Store Connect key, which notarizes) and `MEWLA_MAC_UPDATE_KEY` (the update manifest's key; its public half is built into every app). The gate names any that is missing and stops the release before anything is published. The Developer ID certificate's intermediate (Apple's G2 CA) is fetched from apple.com into the job's temporary keychain; the keychain and the key files are deleted at the end of the step.

Run without a tag (`gh workflow run macos-release.yml --ref <branch>`) it is the proof: two builds of the commit (A at its version, B the next patch), both signed, notarized and stapled, with their update source on loopback, then a clean `macos-latest` runner holding no secret installs A from its `.dmg` as a person does (the download's quarantine kept; `spctl`, `stapler validate`), launches it through LaunchServices, checks the daemon, the Keychain item, launchd restarting the daemon with the Sessions kept, and updates A to B (same daemon id, paired device, login item, designated requirement). Nothing is tagged, attached or published.

What is not proven by any run before a first release: that `publish` uploads these files into a real draft (its list is checked against `scripts/released.py` by `scripts/tests/test_released.py`), and the site's `releases/latest/download/Mewla-macos-arm64.dmg` link.

## Staged asset names

Under `dist-download/v<version>/` (and the workflow artifact):

- `mewla-linux-amd64.tar.gz`
- `mewla-linux-arm64.tar.gz`
- `mewla-darwin-arm64.tar.gz`
- `mewla-windows-amd64.zip`
- `mewla-android-arm64-v<version>.apk`
- `SHA256SUMS`
- `release-manifest.json`
- `release-manifest.json.sig`

Not published, kept 90 days as the workflow artifact `mewla-android-symbols-v<version>`: R8's `mapping.txt` (`retrace`) and the client's JS source map `bundleUi.js.map` (`nsh symbolicate`), which turn a captured Android trace or a minified JS stack from that release back into names. `ios-release.yml` keeps the iOS build's map the same way, as `<artifact name>-symbols-<build number>`.

Mewla for Mac's five files are not in this tree or in `SHA256SUMS`: they come from `mac-app` (above) and have their own signed manifest, `latest.json`.

Daemon archives contain `mewla` (`mewla.exe` in the Windows zip), `LICENSE`, `NOTICE`, and `TRADEMARKS.md` at their root. The site serves `install.sh` and `install.ps1` from the repository byte for byte. Release notes stay in the GitHub Release body; Android third-party notices remain embedded in the APK. This keeps the download list focused without dropping required attribution.

## Local helper scripts

| Script | Role |
| --- | --- |
| `scripts/prepare-release.py` | Validate the current annotated release and the new version's What's New, and write the explicit newer identity |
| `scripts/materialize-android-keystore.sh` | Base64 → temp keystore file (0600); prints path only |
| `scripts/verify-apk-release.sh` | Package/version/ABI/notice/certificate checks |
| `scripts/lib/release_identity.py` | The version (`client/ui/nsh.json`) and the build numbers derived from it |
| `scripts/android-release-apk.sh` | The client's signed GitHub APK (`assembleProductionRelease`); `--aab` builds the Play bundle (`bundleProductionRelease -Pmewla.channel=play`) |
| `scripts/verify-aab-play.py` | Play AAB manifest/channel/16 KB/ABI/notice/certificate checks |
| `scripts/google-play-upload.py` | Play Developer API upload to a testing track: monotonic `versionCode`, release notes, read-back (`--dry-run`, `--validate-only`, `--status`) |
| `scripts/play-whats-new.py` | Play's en-US "What's new" (500 characters) from `release-notes/<version>.json` |
| `scripts/stage-release.sh` | Deterministic stage tree |
| `scripts/sign-release-manifest.sh` | Validate the updater key and sign the exact manifest bytes |
| `scripts/verify-release-identity.sh` | Tracked identity + stage layout |
| `scripts/model-picker-gate.sh` | Before a release that touches model switching: walks every agent × moment (new Session, after the first message, while working, after a daemon restart) against the real agents signed in on this computer, on an isolated daemon, and checks each pick in the agent's own record of its next turn; it fails a Claude menu whose names differ from Claude's own (versions included), an idle pick that answers after 15 s, a pick while Claude or Codex works that is not held for the turn's end, and a held pick not in force 15 s after its turn ended (`--routes` adds this computer's default Provider connections). Local only: hosted CI has no agent sign-ins |

## Safety

- Secrets never appear in docs, commits, or intentional log lines.
- The updater, both installers and the app follow GitHub's `releases/latest` (the newest non-prerelease release); there is no channel setting.
- The detached Ed25519 signature authenticates manifest version, platform mapping, archive size, and SHA-256 before download installation.
- CI does not read developer home directories (including `~/.mewla/release-keys`).
- `Release reviewed version` can change `main` and create a tag only in one atomic push after all preparation gates pass and only while `origin/main` still equals its starting SHA.
- Public assets remain build-gated in `release-artifacts.yml`; the preparation workflow dispatches it and the existing Preview TestFlight workflow with the same exact reviewed annotated tag.
- Manual artifact dispatch publishes only with the reviewed boolean; the strict annotated stable/beta tag path remains available for maintainer recovery.
- Gradle caches only dependency/build state under the runner's Gradle home, saved by a debug-signed `main` build with no secrets. Zig/Ghostty source and unsigned native-output keys include the native lock and build/verification inputs; every cache hit still runs release-grade manifest, checksum, ABI, and notice verification.
- No cache path includes a keystore, updater signing key, signed APK, or staged release output. Release tag runs never save a cache (`setup-go` on the arm64 runner, which has no `main` entry, runs with `cache: false`).
- Release desktop engines and the WebAssembly VT come from caches `main` wrote, used only when their manifest matches the current lock and their sha256; a release does not rebuild them from the signed tarballs unless that check fails.
- Pinned Zig archives are SHA-256 verified before extraction under `$MEWLA_TOOL_CACHE` (`$RUNNER_TEMP/tools` in CI; not `/usr/local`). No `sudo` or unverified installers.

### Cloud CLI bootstrap maintenance

Before a Mewla release, check the official Google Cloud SDK versioned archives
and refresh `gcpBootstrapVersion` and all four platform SHA256 values in
`daemon/connections/gcp_install.go` together when the bootstrap is superseded.
Verify the official archives and run the cloud installer failure/rollback tests.
These pins bootstrap Google's own updater; normal SDK updates do not depend on a
Mewla release. AWS uses signed current packages and needs no version pin.
