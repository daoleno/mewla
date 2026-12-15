# Third-party assets

Inclusion does not imply endorsement. Prefer verifiable upstream license text over guesswork. Assets without defensible provenance are listed in [release-blockers.md](release-blockers.md).

## Fonts

NSH draws the UI with the platform's faces, except its monospaced text (inline code, code blocks, commands, diffs: the theme's `font-mono`). That text is set in the terminal's face, from `client/ui/assets/fonts/` with its `OFL.txt`: Regular without the icons and SemiBold as is, about 280 KB, made by `scripts/subset-terminal-font.py --ui` and registered before the first frame (`client/ui/kit/monoFont.ts`). A phone's own `monospace` can be a proportional face (a OnePlus draws a sans). The terminal bundles **Maple Mono NF 7.9** ([subframe7536/maple-font](https://github.com/subframe7536/maple-font), SIL OFL 1.1, no Reserved Font Name), Regular, SemiBold, Italic and SemiBold Italic, in `client/native/terminal/fonts/` with its `OFL.txt`. `scripts/subset-terminal-font.py` makes the four files from the sha256-pinned release zip (`MapleMono-NF.zip`): CJK, hinting, ligatures and alternates are removed; Regular keeps the Nerd Fonts icons Maple patches in, SemiBold is Latin only, and the italics keep only Latin, Latin-1, Latin Extended-A, Greek, Cyrillic, combining marks, punctuation, currency and arrows (about 70 KB each; other characters in italic text are the upright face slanted). The OFL text is also in the in-app license list (`texts/MapleMono-OFL.txt`). The phones and Mewla for Mac (`client/macos/src/terminal/fonts.rs`, embedded in the binary) draw with it natively; the web terminal loads the same four files, which `scripts/build-web-ui.sh` copies beside its page (`/terminal/*.ttf`).

## Images / branding

| Path                                                                          | Provenance                              | License notes                                                              |
| ----------------------------------------------------------------------------- | --------------------------------------- | -------------------------------------------------------------------------- |
| `client/ui/assets/pets/*`, `site/pets/dango/*` | First-party Mewla pets: six characters and their state clips and stills (the site carries only Dango's), generated for Mewla with OpenAI image models, then sliced, matted and encoded by our own scripts | Product assets; not third-party. See [Pet and brand art](#pet-and-brand-art). |
| `client/ios/Assets.xcassets/AppIcon.appiconset/*`, the client's Android launcher icons, `site/mark.png`, `site/favicon*`, `site/apple-touch-icon.png`, `site/og-card.png` | First-party Mewla mark: the default pet (`p05`) in the vermilion seal, generated the same way | Product assets; not third-party. See [TRADEMARKS.md](../TRADEMARKS.md). |
| `site/landing/flight.webp`, `site/landing/felt/*` and their sizes in `site/img/`, `site/mewla-card.jpg` | The felt cats on the homepage and the link-preview card (paper airplane, Brain, helpers, the five everyday scenes, moon, phone, switchboard, take-over, laptop): stickers generated with Onlora (project "Mewla · Five paper cats / Landing 1215"), the flat gray ground keyed out by our own script (`scripts/site-images.py` makes the sizes) | First-party Mewla art. |
| `site/mail/*` (mark, colour mark, icon, favicons, touch icon) and the `mail` mark in `client/core/extensions/serviceMarkPaths.ts` | First-party Agent Mail mark: the cat with a letter in its mouth, chosen from directions generated with Onlora's image models, then drawn by hand as vector (one path in ink, a 16 to 24 px cut, the colour form in Mewla's vermilion and cream) | Product assets; not third-party. See [TRADEMARKS.md](../TRADEMARKS.md). |
| `docs/assets/*`, `site/shots/*`, `docs/internal/play-listing/*.png`, `docs/internal/play-listing/store-art/captures/*` | Screenshots of the Mewla app with made-up sample content (the Play graphics frame them with drawn night sky and a drawn phone body) | Product assets; not third-party.                                     |
| Agent logos in `client/ui/icons/agents/` (`AgentIcon.tsx` names each source) | [LobeHub Icons](https://github.com/lobehub/lobe-icons) (Claude, Codex, Grok, OpenCode, DeepSeek, Antigravity); the [Pi](https://pi.dev) mark | MIT; listed in Settings > Open-source licenses; the marks stay their owners' trademarks. |
| Product logos in `site/index.html` (the extensions wall, drawn in the text colour) and `client/core/extensions/serviceMarkPaths.ts` | [LobeHub Icons](https://github.com/lobehub/lobe-icons) (AI brands), [Simple Icons](https://simpleicons.org) (the rest, Tailscale included), Ionicons (GitHub and Slack as the app draws them); the generic Remote MCP and OpenAPI tiles are [Lucide](https://lucide.dev) glyphs | MIT, CC0 and ISC; the marks stay their owners' trademarks. |
| Hyperliquid mark in `client/core/extensions/serviceMarkPaths.ts` | The symbol (first path) of the logo SVG inlined on [hyperliquid.xyz](https://hyperliquid.xyz); Simple Icons has no Hyperliquid glyph | Hyperliquid's own mark, shown only to name its plugin; it stays Hyperliquid's trademark. |
| `site/fonts/inter-display-800.woff2` | [Inter](https://github.com/rsms/inter) 4.1, Inter Display ExtraBold, subset to Latin for the site's headlines and the Play listing's (`docs/internal/play-listing/store-art`, which loads it from `site/fonts`) | SIL Open Font License 1.1; the license is `site/fonts/OFL.txt`. |

Removed from the tree (unknown provenance): former `sky-meadow-ambient.webp` and `moonlit-meadow-ambient.webp`.

### Pet and brand art

- **Generated, not traced.** The six pets (2026-11-12) were cast and drawn on the Onlora canvas with its image models: every frame is one whole drawing by the model; our code cuts it out and applies one scale and one horizontal offset per clip (MewlaPetsSix, `worklog/mewla-pets-six-1112`). Dango (`p05`) keeps its earlier clips, drawn in Codex with `$imagegen` from a gpt-image-2 character sheet; its nap, waking, going_back and offline are redrawn ringless.
- **Processing.** The hatch-pet extraction keys out the background and cuts each row with one shared viewport, and removes the blue fringe. The four home rows and the empty seal are registered as whole frames, by one uniform scale and shift each, to one shared seal ring. Converting to our pack format (asset lab `build_codex_packs.py`) moves nothing inside a frame: each row is scaled and placed as whole frames, so its cat matches idle's size and its ground sits on the canvas ground line. The standing rows draw the cat at the size of the earlier packs; a row that would leave the canvas at that size is scaled down on its own. The home rows and the empty seal share one scale, the largest that keeps the ring on the canvas. The source draws the ring large next to the cat, so the hops zoom at their seam: over the three frames nearest it, each whole frame's scale ramps until the cat matches the standing cat, with its feet where the standing cat's are. The ring grows past the 256 px canvas there; the hops are also written whole on a padded canvas. The Brain states map to rows: idle asleep in the seal, offline the same desaturated, waking hopping out, going back hopping back, homeless the empty seal, delegating the idle row, working the in-place running (work) row, attention waiting, delivered jumping. Frame holds follow the skill's row timings. The landing carries Dango's idle clip and still as delivered (`site/pets/dango/`). No frame was redrawn by hand.
- **Pack format.** `pets/<id>/meta.json` (`id`, `name.en`/`name.zh`, `default`, and `actions` keyed by Brain state plus `going_back` and any play clips, each with `file`, `loop`, `frames`, per-frame `durations` in ms and `anchor`; plus the source `row`), one animated WebP per action on a shared 256 px canvas, the registered frames as PNGs in `frames/<action>/`, and a `portrait.png`. The two hops are also in `frames-wide/<action>/` on a canvas padded by the action's `wide` px on every side, so their zoom isn't cut. `pets/index.json` lists the pets in order.

## Native dependency: Ghostty VT

| Artifact                                                       | Upstream                                                      | License                                                         | Notes                                                                                                                                                                                                                                                              |
| -------------------------------------------------------------- | ------------------------------------------------------------- | --------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `libghostty_vt.so` (Android) / `GhosttyVt.xcframework` (Apple) / `libghostty-vt.a` (daemon session host) / `mewla-vt.wasm` (web terminal) | [ghostty-org/ghostty](https://github.com/ghostty-org/ghostty) | [MIT](https://github.com/ghostty-org/ghostty/blob/main/LICENSE) | Built from the sha256-pinned, minisign-signed libghostty-vt `vt-1.0.1` release tarballs recorded in `native/terminal-vt/native.lock.json` via `scripts/build-libghostty.sh` (Android), `scripts/build-libghostty-ios.sh` (iOS) `scripts/build-libghostty-desktop.sh` (the daemon's session host, linked only with the `ghosttyvt` build tag, and Mewla for Mac's terminal view with the phones' packer, `client/macos/build.rs`) and `scripts/build-libghostty-web.sh` (the web terminal: libghostty-vt for `wasm32-freestanding` with the phones' packer and glyphs linked in; `scripts/build-web-ui.sh` serves it beside the terminal page, and the in-app license list names it for the web too). Binaries are gitignored; both mobile bridges link the generated artifacts.                 |
| Notice source                                                  | same                                                          | MIT                                                             | `client/ui/more/settings/licenses/texts/Ghostty-MIT.txt` embeds the pinned Ghostty `LICENSE` body (`license_sha256` in `native.lock.json`). Pointer: `native/terminal-vt/NOTICE.Ghostty`. The texts of the code libghostty-vt compiles in (Highway, simdutf, uucode, Wuffs, translate-c) are `texts/libghostty-*.txt` beside it. |
| Notice in APK                                                  | same                                                          | MIT                                                             | The `ghosttyNotice` task of `client/android/app/build.gradle.kts` adds the notice to the APK's assets → APK path `assets/notices/GHOSTTY-MIT.txt`. Verify: `./scripts/verify-apk-notice.sh <apk>`.                                                        |
| Notice in iOS app / IPA                                        | same                                                          | MIT                                                             | `client/ios/project.yml`'s "Bundle the Ghostty notice" step copies the notice to the app bundle root as `GHOSTTY-MIT.txt` (see `native.lock.json` `ios.notice_bundle_path`). Verify: `./scripts/verify-ios-artifact.sh simulator | ipa <artifact>`. |

**ABI contract:** only `arm64-v8a` (device/sideload) and `x86_64` (emulator). See [android.md](internal/android-development.md).

**Redistribution:** APKs and iOS app bundles/IPAs must embed the MIT notice (paths above). Prebuilt `.so` / XCFramework archives should include an adjacent `GHOSTTY-MIT.txt` (written by the platform build scripts).

## Bundled JavaScript: noVNC

| Artifact | Upstream | License | Notes |
| --- | --- | --- | --- |
| `client/ui/more/screen/viewerSource.ts` | [novnc/noVNC](https://github.com/novnc/noVNC) `1.7.0`, its keyboard module only | MPL-2.0 | The Screen viewer's desktop keyboard (browser keys as keysyms), bundled with `client/ui/more/screen/runtime/` by `bun client/ui/more/screen/runtime/generate.mjs` (`--check` reports stale output) from the `@novnc/novnc` package pinned in the root `package.json`. The only change to noVNC source is that script's rewrite of one top-level `await` in `core/util/browser.js`. SHA-256 in `viewerSource.ts`. Opens no connection of its own. |
| Notice source | same | MPL-2.0 | `client/ui/more/settings/licenses/texts/noVNC-MPL-2.0.txt`. |

## Bundled JavaScript: Pele

| Artifact | Upstream | License | Notes |
| --- | --- | --- | --- |
| `client/core/mermaid/pele.js` | [obsidianmd/pele](https://github.com/obsidianmd/pele) `1.13.0` (`dist/pele.js`; no dependencies; its parsers follow Mermaid 12.1's grammars) | MIT (one Lucide icon: ISC; Mermaid's grammars: MIT) | Draws mermaid diagrams in chats and Markdown files to SVG, in the app itself (no DOM, no network). Written by `bun client/core/mermaid/vendor-pele.mjs` (`--check` reports stale output) from the `pele` package pinned in the root `package.json`, unchanged but for a header line with its SHA-256. |
| Notice source | same | as above | `client/ui/more/settings/licenses/texts/pele-MIT.txt` (with Lucide's) and `mermaid-MIT.txt`. |

## In-app license list

Settings → Open-source licenses shows `client/ui/more/settings/licenses/licenses.json`,
written by `python3 client/ui/more/settings/licenses/generate.py` from the list
kept in that script (the NSH runtime, the code bundled into the app, and the
native libraries of `client/android/app/build.gradle.kts` and
`client/ios/project.yml`) and the license texts in `texts/` beside it. CI's
`client` job runs it with `--check`, which fails when `licenses.json` is stale.
After adding a dependency, add it to `generate.py` and regenerate.

## npm / Go dependencies

Daemon library licenses are those of their packages (`daemon/go.mod`). The root `package.json` / `bun.lock` hold only noVNC and Pele, which the Screen viewer and the diagrams bundle. This document focuses on **bundled code and vendored native binaries**, which are easy to miss in automated SCA.

## Code derived from other projects

| In the repository | Upstream | License |
| --- | --- | --- |
| `client/android/phone/src/main/java/com/daoleno/mewla/phone/adb/` (Wireless debugging pairing with SPAKE2, the adb TLS connection, mDNS port discovery) | [wangzan101/mika](https://github.com/wangzan101/mika) `core/adb` and `cap/phone/shell/adb`, commit `7171a707`. Translated comments, renamed package and identity strings; the Android key storage and mDNS finder are adapted. | Apache License 2.0; the notice is in `NOTICE` |
