#!/usr/bin/env bash
# With the lane phone up and the current Dev APK installed. Scripted provider, real Chrome and native receiver.
set -euo pipefail
cd "$(dirname "$0")/../.."
out=${1:?output directory}
mkdir -p "$out"
out=$(cd "$out" && pwd)
export ANDROID_SERIAL=emulator-5584
phone=client/scripts/phone.sh
port=8916
(cd client/ui && exec "$HOME/.nsh/bin/nsh" dev --release --server-only --port "$port" fixture/GoogleConnectApp.tsx) > "$out/dev.log" 2>&1 &
dev=$!
python3 -I -u - <<'PY' > "$out/redirect.log" 2>&1 &
import http.server, urllib.parse, uuid
class Browser(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args): pass
    def do_GET(self):
        url=urllib.parse.urlsplit(self.path)
        if url.path=="/create":
            title, href="Desktop client created (fixture)", "mewla://google-finished"
        elif url.path=="/consent":
            nonce=uuid.UUID(urllib.parse.parse_qs(url.query)["state"][0])
            title, href="Approve test sign-in", f"/approve?state={nonce}"
            print("Auth Tab opened with fresh state")
        elif url.path=="/approve":
            nonce=uuid.UUID(urllib.parse.parse_qs(url.query)["state"][0])
            self.send_response(302)
            self.send_header("Location", f"http://localhost:42503/?code=4%2Ffixture-code&state={nonce}")
            self.end_headers()
            return
        else: return self.send_error(404)
        self.send_response(200)
        self.send_header("Content-Type", "text/html")
        self.end_headers()
        self.wfile.write(f'<meta name="viewport" content="width=device-width"><h2>Local OAuth test</h2><p>No Google account or real credentials.</p><a href="{href}">{title}</a>'.encode())
http.server.HTTPServer(("127.0.0.1",19456), Browser).serve_forever()
PY
provider=$!
trap 'kill "$dev" "$provider" 2>/dev/null || true; adb reverse --remove tcp:19456 >/dev/null' EXIT
adb reverse tcp:19456 tcp:19456
adb shell cmd uimode night yes
sleep 3
adb shell am force-stop ai.mewla.preview.debug
adb shell am start -a android.intent.action.VIEW -d "mewla-dev://start?server=ws://10.0.2.2:$port/ws" ai.mewla.preview.debug
if "$phone" shows 'Load Mewla Dev' 3; then "$phone" tap '^Load$'; fi
capture() { sleep .7; "$phone" shot "$out/$1.png"; }
"$phone" tap '^connect-gws$'
if "$phone" shows 'Use without an account|Use Chrome without an account|Accept &amp; continue' 5; then "$phone" tap 'without an account|Accept & continue'; fi
if "$phone" shows "No thanks" 2; then "$phone" tap "^No thanks$"; fi
"$phone" tap 'Desktop client created' 4 || adb shell input tap 300 470
if "$phone" shows 'Open with' 2; then "$phone" tap 'Mewla Dev'; fi
"$phone" shows 'google-client-id'
capture create
"$phone" tap 'google-client-json'
capture filled
"$phone" tap 'sign-in-code-continue'
for i in {1..20}; do grep -q 'Auth Tab opened' "$out/redirect.log" && break; sleep 1; done
grep -q 'Auth Tab opened' "$out/redirect.log"
capture consent
"$phone" tap 'Approve test sign-in' 4 || adb shell input tap 260 470
"$phone" shows 'connected-card' 12
capture connected
"$phone" tap '^connect-done$'
"$phone" tap '^connect-aws$'
"$phone" shows 'sign-in-paste'
sleep 5
capture aws-empty
"$phone" tap '^sign-in-paste$'
capture aws-long
magick montage "$out"/{create,filled,consent,connected,aws-empty,aws-long}.png -tile 3x2 -geometry 460x1022+8+8 -background "#383838" "$out/google-connect.png"
