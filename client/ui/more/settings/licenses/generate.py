#!/usr/bin/env python3
"""Writes licenses.json: what the NSH client ships and under which license.

The list is kept by hand (the client has no package manager to read): the NSH
runtime, the code bundled into the app, and the native libraries of
client/android/app/build.gradle.kts and client/ios/project.yml. License texts
come from the files beside this script, so a change is a reviewed diff.

    python3 client/ui/more/settings/licenses/generate.py           # rewrite
    python3 client/ui/more/settings/licenses/generate.py --check   # fail if stale
"""
import hashlib, json, pathlib, sys

here = pathlib.Path(__file__).parent
texts = {}

def text(name):
    body = (here / "texts" / name).read_text()
    key = hashlib.sha256(body.encode()).hexdigest()[:12]
    texts[key] = body
    return key

APACHE = text("Apache-2.0.txt")

sections = [
    {"title": "Bundled code", "items": [
        {"name": "Native Shell (NSH)", "license": "Apache-2.0", "url": "https://nsh.dev", "text": APACHE,
         "note": "The native UI framework the app is built on."},
        {"name": "Ghostty (libghostty-vt)", "license": "MIT", "url": "https://github.com/ghostty-org/ghostty", "text": text("Ghostty-MIT.txt")},
        # Compiled into libghostty-vt (deps/libghostty-vt-third-party.json of the pinned release tarball).
        {"name": "Highway", "version": "1.2.0", "license": "Apache-2.0 OR BSD-3-Clause", "url": "https://github.com/google/highway", "platforms": ["android", "ios", "web"],
         "text": text("libghostty-highway.txt"), "note": "Compiled into libghostty-vt, the terminal core of the app."},
        {"name": "simdutf", "version": "9.0.0", "license": "Apache-2.0 OR MIT", "url": "https://github.com/simdutf/simdutf", "platforms": ["android", "ios", "web"],
         "text": text("libghostty-simdutf.txt"), "note": "Compiled into libghostty-vt, the terminal core of the app."},
        {"name": "uucode", "version": "0.2.0", "license": "MIT AND Unicode-3.0", "url": "https://github.com/jacobsandlund/uucode", "platforms": ["android", "ios", "web"],
         "text": text("libghostty-uucode.txt"), "note": "Compiled into libghostty-vt, the terminal core of the app."},
        {"name": "Wuffs", "version": "0.4.0-alpha.10", "license": "Apache-2.0 OR MIT", "url": "https://github.com/google/wuffs", "platforms": ["android", "ios", "web"],
         "text": text("libghostty-wuffs.txt"), "note": "Compiled into libghostty-vt, the terminal core of the app."},
        {"name": "translate-c", "version": "2.0.0", "license": "MIT", "url": "https://ziglang.org", "platforms": ["android", "ios", "web"],
         "text": text("libghostty-translate-c.txt"), "note": "Compiled into libghostty-vt, the terminal core of the app."},
        {"name": "Maple Mono NF", "version": "7.9", "license": "OFL-1.1", "url": "https://github.com/subframe7536/maple-font",
         "text": text("MapleMono-OFL.txt"), "note": "The terminal's font, with the Nerd Fonts icons Maple patches in, and the app's code, commands and diffs (without the icons); subset by scripts/subset-terminal-font.py."},
        {"name": "noVNC", "version": "1.7.0", "license": "MPL-2.0", "url": "https://github.com/novnc/noVNC", "text": text("noVNC-MPL-2.0.txt"),
         "note": "Draws a computer's screen in Screen. Its source is the published 1.7.0 release, unmodified apart from how it is bundled."},
        {"name": "Pele", "version": "1.13.0", "license": "MIT", "url": "https://github.com/obsidianmd/pele", "text": text("pele-MIT.txt"),
         "note": "Draws the diagrams of mermaid blocks in chats and Markdown files, offline in the app. Vendored unchanged as client/core/mermaid/pele.js; its notice includes Lucide's (ISC) for one icon.",
         "includes": [{"name": "Mermaid (grammars)", "version": "12.1.0", "license": "MIT", "url": "https://github.com/mermaid-js/mermaid", "text": text("mermaid-MIT.txt"),
                       "note": "Pele's parsers follow Mermaid's grammars and specs."}]},
        {"name": "TweetNaCl.js", "version": "1.0.3", "license": "Unlicense", "url": "https://github.com/dchest/tweetnacl-js", "text": text("Unlicense.txt")},
        # The agent marks in ui/icons/agents (AgentIcon.tsx says where each comes from).
        {"name": "Lobe Icons", "version": "2.21.0", "license": "MIT", "url": "https://github.com/lobehub/lobe-icons", "text": text("lobe-icons-MIT.txt"),
         "note": "The Claude, Codex, Grok, OpenCode and DeepSeek marks, and the Antigravity mark (from @lobehub/icons-static-svg 1.104.0; the mark stays Google's trademark)."},
        {"name": "Pi Coding Agent mark", "license": "MIT", "url": "https://pi.dev", "text": text("Pi-mark-MIT.txt")},
        # The named products' marks in ui/kit/marks.ts.
        {"name": "Simple Icons", "version": "16.31.0", "license": "CC0-1.0", "url": "https://simpleicons.org", "text": text("simple-icons-CC0.txt"),
         "note": "The marks of GitHub, Notion, Linear, Node.js, Go, Docker, Python, PostgreSQL, Sentry, Vercel, Cloudflare, Figma, Tailscale and Xiaomi. The marks stay their owners' trademarks."},
        # Multicolour marks drawn from each vendor's own SVG (ui/kit/marks.ts notes the file per mark).
        {"name": "Google product logos", "license": "Trademark", "url": "https://cloud.google.com/icons",
         "note": "The Google Chrome, Google (G) and Google Cloud marks from gstatic.com/images/branding/productlogos, and Vertex AI from the Google Cloud icons. Trademarks of Google LLC, drawn unchanged to name the product. Terms: https://about.google/brand-resource-center/"},
        {"name": "WeRead logo", "license": "Trademark", "url": "https://weread.qq.com",
         "note": "The WeRead mark, traced from the icon on https://weread.qq.com. A trademark of Tencent, shown only to name the plugin."},
        {"name": "Slack logo", "license": "Trademark", "url": "https://slack.com/media-kit",
         "note": "The Slack mark from slack.com's media kit. A trademark of Slack Technologies, LLC, drawn unchanged to name the product. Terms: https://slack.com/media-kit"},
        {"name": "AWS Architecture Icons", "version": "07312026", "license": "Trademark", "url": "https://aws.amazon.com/architecture/icons/",
         "note": "The Amazon Bedrock icon. A trademark of Amazon.com, Inc., drawn unchanged to name the product. Terms: https://aws.amazon.com/architecture/icons/"},
        {"name": "Azure Public Service Icons", "version": "V25", "license": "Microsoft Terms of Use", "url": "https://learn.microsoft.com/azure/architecture/icons/",
         "note": "The Azure mark. A trademark of Microsoft Corporation, drawn unchanged to name the product. Terms: https://learn.microsoft.com/azure/architecture/icons/"},
        {"name": "OpenAI logo", "license": "Trademark", "url": "https://openai.com/brand",
         "note": "The OpenAI blossom from openai.com, drawn in the text colour. A trademark of OpenAI. Terms: https://openai.com/brand"},
        {"name": "OpenRouter logo", "license": "Trademark", "url": "https://openrouter.ai",
         "note": "The OpenRouter glyph from openrouter.ai/brand (light and dark). A trademark of OpenRouter, Inc. Source: https://openrouter.ai/brand"},
    ]},
    {"title": "Native libraries", "items": [
        {"name": "AndroidX (Activity, Core, CameraX, Lifecycle, Health Connect)", "license": "Apache-2.0", "url": "https://developer.android.com/jetpack/androidx", "platforms": ["android"], "text": APACHE},
        {"name": "OkHttp", "version": "4.12.0", "license": "Apache-2.0", "url": "https://github.com/square/okhttp", "platforms": ["android"], "text": APACHE,
         "note": "Phone use's link to the computer (GitHub APK)."},
        {"name": "kotlinx.coroutines", "version": "1.10.2", "license": "Apache-2.0", "url": "https://github.com/Kotlin/kotlinx.coroutines", "platforms": ["android"], "text": APACHE},
        {"name": "Firebase Cloud Messaging", "license": "Apache-2.0", "url": "https://github.com/firebase/firebase-android-sdk", "platforms": ["android"], "text": APACHE},
        {"name": "ML Kit Barcode Scanning", "license": "Google terms", "url": "https://developers.google.com/ml-kit/terms", "platforms": ["android"],
         "note": "Reads the pairing code from the camera. Used under the ML Kit Terms of Service: https://developers.google.com/ml-kit/terms"},
    ]},
]
output = json.dumps({"sections": sections, "texts": texts}, indent=1, ensure_ascii=False) + "\n"
path = here / "licenses.json"
if "--check" in sys.argv:
    if not path.exists() or path.read_text() != output:
        sys.exit("stale: client/ui/more/settings/licenses/licenses.json (run generate.py)")
else:
    path.write_text(output)
    print(f"wrote {path.name}: {sum(len(s['items']) for s in sections)} items, {len(texts)} texts")
