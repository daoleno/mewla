#!/usr/bin/env bash
# Hot reload on an Android phone or emulator: builds and installs the Dev app (preview debug) given this
# host's `nsh dev` server, then serves client/ from it. Open Mewla Dev from its icon and tap Load once:
# every save in client/ reloads it, on USB or over Wi-Fi. One device (adb devices).
# DEV_HOST overrides the address the phone reaches this host at (default: its private LAN address, from
# lan-address.sh; never a proxy's or VPN's tunnel, which the route to the internet may go through).
set -euo pipefail
client="$(cd "$(dirname "$0")/.." && pwd)"
port="${PORT:-8790}"
host="${DEV_HOST:-}"
if [ -n "$host" ]; then
  echo "LAN address: $host (DEV_HOST)" >&2
else
  host="$("$client/scripts/lan-address.sh")" || { echo "Not building: the Dev app would not reach this host." >&2; exit 1; }
fi
# The server lets another machine in only with the app's token (NSH 0.12), which stays the same from run to run: the Dev
# app is built with the whole address the server prints.
printed="$(mktemp)"
nsh dev --server-only --port "$port" "$client/ui" > >(tee "$printed") 2>&1 &
server=$!
trap 'kill "$server" 2>/dev/null || true; rm -f -- "$printed"' EXIT
until token="$(grep -oEm1 '/ws\?token=[0-9a-f]+' "$printed")"; do
  kill -0 "$server" || exit 1
  sleep 0.2
done
(cd "$client/android" && ./gradlew -q installPreviewDebug "-Pmewla.devServer=ws://$host:$port$token")
adb shell monkey -p ai.mewla.preview.debug -c android.intent.category.LAUNCHER 1 >/dev/null
echo "Mewla Dev opens on ws://$host:$port/ws: tap Load on the device the first time."
wait "$server"
