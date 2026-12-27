#!/usr/bin/env bash
# The App Store review video (30-60 s), on a Mac with Xcode: the real app (client/ui/fixture/AppStoreVideoApp.tsx, App.tsx
# with the device key in memory) in the iOS simulator pairs with a throwaway Mewla daemon on this Mac through "Paste a
# pairing link"-style tap of its link, asks Brain what is running, shows the Sessions tray, and opens the Session as a
# tapped notification does (a development host has no notification permission, so no system banner is drawn). The walk is
# client/ui/fixture/AppStoreVideo.test.tsx; this records the simulator around it into $PROOF/review-video.mov.
#
# The daemon is the installed Mewla's own binary (MEWLA, default /Applications/Mewla.app/Contents/Helpers/mewla) on
# loopback with a scratch HOME and state, and no agent of the person's: Brain and the Session are Codex whose model is a
# mock on loopback (canned replies, no sign-in, no network), as the release gate's BRAIN=reply. Everything it starts
# ends with it; the pairing link is served only to the simulator on loopback (the mock's /video-link, from a 0600 file in
# the run's scratch directory) and never reaches the log.
#   NSH=… PROOF=… IOS_DEVICE="iPhone 17 Pro Max" scripts/shots/appstore-video.sh
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
repo="$(cd "$here/../.." && pwd)"
nsh="${NSH:-${NSH_HOME:-$HOME/.nsh}/bin/nsh}"
mewla="${MEWLA:-/Applications/Mewla.app/Contents/Helpers/mewla}"
codex="${CODEX:-$(command -v codex || echo "$HOME/.local/bin/codex")}"
proof="${PROOF:-$(mktemp -d "${TMPDIR:-/tmp}/appstore-video.XXXXXX")}"
port=19893  # the mock answers on port+1, which AppStoreVideo.test.tsx names
log() { echo "[$(date +%T)] appstore-video: $*" >&2; }
die() { log "$*"; exit 1; }
[[ "$(uname -s)" == Darwin ]] || die "run it on a Mac with Xcode's iOS simulator"
[[ -x "$mewla" && -x "$codex" ]] || die "needs Mewla ($mewla) and codex ($codex)"
mkdir -p "$proof"; proof="$(cd "$proof" && pwd)"
# Not under /tmp: a Worker refuses a cwd on temporary storage, and /tmp is a symlink the daemon refuses.
mkdir -p "$HOME/Library/Caches"
s="$(cd "$(mktemp -d "$HOME/Library/Caches/appstore-video-run.XXXXXX")" && pwd -P)"
home="$s/home"; state="$s/state"; mkdir -p "$home/.codex" "$state" "$s/tmux" "$s/bin" "$home/projects/shop-web"
# The computer's name on the phone is "MacBook Pro", not this Mac's: the daemon reads it from scutil (computers/name_darwin.go).
printf '#!/bin/sh\n[ "$1 $2" = "--get ComputerName" ] && { echo "MacBook Pro"; exit 0; }\nexec /usr/sbin/scutil "$@"\n' > "$s/bin/scutil"
chmod +x "$s/bin/scutil"

# The model: canned replies by what was asked (each differs from the one before: Codex's reader drops a repeat).
cat > "$s/mock.py" <<'PY'
import json, os, re, subprocess, sys, time, uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
ASK = ("One Session is running in shop-web: Fix the flaky checkout test. It found a race between the cart badge "
       "and the payment iframe and is proving the fix with five clean runs. I will tell you when it needs you.")
FIX = ("Found it: the cart badge re-renders while the payment iframe loads, so the test clicked too early. "
       "checkout.spec now waits for the iframe. 5 of 5 runs clean. Ready to push fix/checkout-race.")
REST = ["Brain is ready on this computer.", "A Session started in shop-web to fix the flaky checkout test.", "Standing by.", "Noted.", "Listening."]
def report(prompt):
    # The Worker's own report, as a real one sends before its turn ends. The Work's row may still say the turn ended without
    # one: the end of this instant turn can be read after it.
    turn_id = re.search(r"turn:[0-9a-f-]{36}", prompt)
    if not turn_id: return
    for _ in range(40):  # the spawn's answer names the Session, in a file the script writes
        if os.path.exists(sys.argv[3]) and os.path.getsize(sys.argv[3]): break
        time.sleep(0.5)
    worker = open(sys.argv[3]).read().rsplit("/", 1)[-1]
    done = subprocess.run([*sys.argv[5:], "worker", "progress", "-state-dir", sys.argv[4], "-id", worker, "--turn-id", turn_id.group(0), "--status", "running", "--phase", "verifying",
        "--attention", "none", "--lease", "3600", "--summary", "Proving the fix with five clean runs"], capture_output=True, timeout=20)
    if done.returncode: print("the Worker's report did not go", done.stderr[-300:], file=sys.stderr, flush=True)
turn = [0]
def texts(body, role):
    out = []
    for item in body.get("input") or []:
        if isinstance(item, dict) and item.get("role") == role:
            for part in item.get("content") or []:
                if isinstance(part, dict) and isinstance(part.get("text"), str):
                    out.append(part["text"])
    return out
class H(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    def log_message(self, *a): pass
    def do_GET(self):
        if self.path in ("/video-link", "/video-session"):
            try: data = open(sys.argv[2] if self.path == "/video-link" else sys.argv[3], "rb").read()
            except OSError: data = b""
            self.send_response(200); self.send_header("Content-Length", str(len(data))); self.end_headers(); self.wfile.write(data); return
        data = b'{"object":"list","data":[],"models":[]}'
        self.send_response(200); self.send_header("Content-Type", "application/json"); self.send_header("Content-Length", str(len(data))); self.end_headers(); self.wfile.write(data)
    def do_POST(self):
        raw = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        if not self.path.rstrip("/").endswith("/responses"):
            self.send_response(404); self.send_header("Content-Length", "0"); self.end_headers(); return
        try: body = json.loads(raw)
        except Exception: body = {}
        user = texts(body, "user")
        if user and "What is running" in user[-1]: text = ASK
        elif any("delegated Worker" in t for t in user):  # the Worker's own brief; Brain only hears of the Work
            text = FIX
            report("\n".join(user))
        else:
            text = REST[turn[0] % len(REST)]; turn[0] += 1
        said = texts(body, "assistant")  # by conversation: Brain and the Worker ask at the same time
        while text in said and turn[0] < 1000: text = REST[turn[0] % len(REST)] if len(set(REST) - set(said)) else "Noted (%d)." % turn[0]; turn[0] += 1
        mid, rid = "msg_" + uuid.uuid4().hex, "resp_" + uuid.uuid4().hex
        item = {"type": "message", "id": mid, "role": "assistant", "status": "completed", "content": [{"type": "output_text", "text": text, "annotations": []}]}
        usage = {"input_tokens": 10, "input_tokens_details": {"cached_tokens": 0}, "output_tokens": 10, "output_tokens_details": {"reasoning_tokens": 0}, "total_tokens": 20}
        events = [("response.created", {"type": "response.created", "response": {"id": rid, "status": "in_progress"}}),
                  ("response.output_item.added", {"type": "response.output_item.added", "output_index": 0, "item": dict(item, status="in_progress", content=[])}),
                  ("response.output_text.delta", {"type": "response.output_text.delta", "item_id": mid, "output_index": 0, "content_index": 0, "delta": text}),
                  ("response.output_item.done", {"type": "response.output_item.done", "output_index": 0, "item": item}),
                  ("response.completed", {"type": "response.completed", "response": {"id": rid, "status": "completed", "output": [item], "usage": usage}})]
        self.send_response(200); self.send_header("Content-Type", "text/event-stream"); self.send_header("Connection", "close"); self.end_headers()
        for name, data in events:
            self.wfile.write(("event: %s\ndata: %s\n\n" % (name, json.dumps(data))).encode()); self.wfile.flush()
        self.close_connection = True
ThreadingHTTPServer(("127.0.0.1", int(sys.argv[1])), H).serve_forever()
PY
mport=$((port + 1))
printf 'model = "mock-model"\nmodel_provider = "video"\n[model_providers.video]\nname = "video"\nbase_url = "http://127.0.0.1:%s/v1"\nwire_api = "responses"\nenv_key = "MEWLA_VIDEO_MODEL_KEY"\n' "$mport" > "$home/.codex/config.toml"
printf '[[executors]]\nname = "codex"\ncommand = "%s"\nkind = "codex"\n' "$codex" > "$state/executors.toml"
(cd "$home/projects/shop-web" && printf '# shop-web\n' > README.md && mkdir -p tests && printf "test('checkout', () => {})\n" > tests/checkout.spec.ts &&
  git init -q && git -c user.name=Demo -c user.email=demo@example.com add . && git -c user.name=Demo -c user.email=demo@example.com commit -qm "shop-web")

denv=(HOME="$home" USER="$USER" LANG=en_US.UTF-8 TERM=xterm-256color PATH="$s/bin:$(dirname "$codex"):/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin"
  TMUX_TMPDIR="$s/tmux" MEWLA_BRAIN_HOST_EXECUTOR=codex MEWLA_NO_CONFIG_TAKEOVER=1 MEWLA_NO_AUTOUPDATE=1 MEWLA_NO_COMPUTERS=1
  MEWLA_TELEMETRY=0 DO_NOT_TRACK=1 MEWLA_VIDEO_MODEL_KEY=video)
python3 -I "$s/mock.py" "$mport" "$s/link" "$s/session" "$state" env -i "${denv[@]}" "$mewla" & mock=$!
env -i "${denv[@]}" "$mewla" serve -addr "127.0.0.1:$port" -loopback-only -state-dir "$state" > "$s/daemon.log" 2>&1 & daemon=$!
rec=""; test_pid=""; udid=""
cleanup() {
  [[ -z "$rec" ]] || kill -INT "$rec" 2>/dev/null || true
  [[ -z "$test_pid" ]] || kill "$test_pid" 2>/dev/null || true
  [[ -z "${udid:-}" ]] || { xcrun simctl shutdown "$udid" 2>/dev/null; xcrun simctl delete "$udid" 2>/dev/null; } || true
  local host
  host=$(env -i "${denv[@]}" "$mewla" host status --state-dir "$state" --json 2>/dev/null || true)
  kill "$daemon" 2>/dev/null || true; wait "$daemon" 2>/dev/null || true
  if [[ -n "$host" ]]; then
    python3 -I -c 'import json,sys; d=json.loads(sys.argv[1]); print(*[x["pid"] for x in d.get("sessions") or [] if x.get("pid")], (d.get("host") or {}).get("pid",""))' "$host" |
      xargs kill 2>/dev/null || true
  fi
  pgrep -f -- "$s/" | grep -vx "$$" | xargs kill 2>/dev/null || true
  for p in $(pgrep -u "$(id -u)" codex 2>/dev/null); do ps eww -p "$p" 2>/dev/null | grep -q "HOME=$home" && kill "$p" 2>/dev/null; done
  kill "$mock" 2>/dev/null || true
  cp "$s/daemon.log" "$proof/daemon.log" 2>/dev/null || true
  rm -rf "$s"
}
trap cleanup EXIT
for _ in $(seq 1 60); do (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null && break; sleep 1; done
m() { env -i "${denv[@]}" "$mewla" "$@"; }
for _ in $(seq 1 60); do m brain work create -state-dir "$state" -id video -new-thing "Fix the flaky checkout test" -title "Fix the flaky checkout test" -objective "Fix the flaky checkout test" > /dev/null 2>&1 && break; sleep 2; done
# No computer use: this Mac's Screen recording grant is not the daemon's, and its card is not what the video shows.
m agent-use off -state-dir "$state" > /dev/null 2>&1 || log "agent use stays on"
m worker spawn -state-dir "$state" -work video -executor codex -name "Fix the flaky checkout test" -cwd "$home/projects/shop-web" \
  -prompt "checkout.spec fails about one run in six. Find the cause, fix it, and prove it with five clean runs." > "$s/spawn.json"
printf 'mewla://sessions/%s' "$(python3 -I -c 'import json,sys; d=json.load(open(sys.argv[1])); print((d.get("worker") or d).get("id",""))' "$s/spawn.json")" > "$s/session"
link=$(m pair -details -state-dir "$state" "http://127.0.0.1:$port" 2>&1 | grep -o 'mewla://settings?[^ ]*' | head -1)
[[ -n "$link" ]] || die "the daemon gave no pairing link"
(umask 077; printf '%s' "$link" > "$s/link")

# A simulator of its own (an English keyboard, none of the person's settings), deleted at the end.
runtime=$(xcrun simctl list runtimes -j | python3 -I -c 'import json,sys
r = [x for x in json.load(sys.stdin)["runtimes"] if x.get("isAvailable") and x.get("platform") == "iOS"]
print(sorted(r, key=lambda x: [int(p) for p in x["version"].split(".")])[-1]["identifier"])') || die "no iOS runtime"
udid=$(xcrun simctl create "Mewla review video" "com.apple.CoreSimulator.SimDeviceType.${IOS_DEVICE_TYPE:-iPhone-17-Pro-Max}" "$runtime") || die "cannot create a simulator"
xcrun simctl boot "$udid"
xcrun simctl bootstatus "$udid" -b > /dev/null
# English only (a new simulator takes this Mac's languages and keyboards), QuickPath's tip seen; they count after a restart.
sp() { xcrun simctl spawn "$udid" defaults write "$@"; }
sp -g AppleLanguages -array en-US; sp -g AppleLocale -string en_US
sp -g AppleKeyboards -array "en_US@sw=QWERTY;hw=Automatic"
sp com.apple.Preferences KeyboardsCurrentAndNext -array "en_US@sw=QWERTY;hw=Automatic"
sp com.apple.keyboard.preferences DidShowContinuousPathIntroduction -bool true
xcrun simctl shutdown "$udid"; xcrun simctl boot "$udid"
xcrun simctl bootstatus "$udid" -b > /dev/null
xcrun simctl status_bar "$udid" override --time 9:41 --dataNetwork wifi --wifiMode active --wifiBars 3 --cellularMode notSupported \
  --batteryState discharging --batteryLevel 100
xcrun simctl ui "$udid" appearance light
rm -f "$proof"/video-*.ready.png "$proof/review-video.mov"
(cd "$proof" && "$nsh" test --target ios --device "$udid" "$repo/client/ui/fixture/AppStoreVideo.test.tsx") > "$proof/video-test.log" 2>&1 & test_pid=$!
await() { local i; for i in $(seq 1 300); do [[ -f "$proof/video-$1.ready.png" ]] && return 0; kill -0 "$test_pid" 2>/dev/null || break; sleep 1; done
  tail -20 "$proof/video-test.log" >&2; die "the walk did not reach $1"; }
await 1-start
xcrun simctl io "$udid" recordVideo --codec=h264 --force "$proof/review-video.mov" > /dev/null 2>&1 & rec=$!
log "recording"
await 2-end
kill -INT "$rec"; wait "$rec" 2>/dev/null || true; rec=""
wait "$test_pid" || log "the walk ended with an error (see $proof/video-test.log)"; test_pid=""
log "done: $proof/review-video.mov"
