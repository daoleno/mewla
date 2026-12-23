#!/usr/bin/env bash
# The homepage's short film for a visitor on a phone (site/film/): the real app, from the App Store reviewer's walk
# (scripts/app-store/mewla-review-demo.mp4, demo data). Connected, a question typed, Brain's answer, the Work it
# is about. The waits are cut; nothing is sped up. The first screen is left out (it changes, and the page above says those steps), and the Session at the end: it shows an agent's brief.
set -euo pipefail
cd "$(dirname "$0")/../.."
# The recording the times below were read from. The reviewer's video is taken again when the first screen changes: to cut
# from a newer one, name it here and read its times again.
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT; src="$work/walk.mp4"
git show 24ab13adb:scripts/app-store/mewla-review-demo.mp4 > "$src"
out=site/film
keep='between(t,5.2,7)+between(t,10.4,11.6)+between(t,12,26.3)+between(t,29.6,32)'
mkdir -p "$out"
ffmpeg -v error -y -i "$src" -an -vf "fps=30,select='$keep',setpts=N/30/TB,scale=540:-2:flags=lanczos,format=yuv420p" -r 30 \
  -c:v libx264 -preset veryslow -crf 27 -movflags +faststart -map_metadata -1 "$out/first-minute.mp4"
# The still before it plays: the answer.
ffmpeg -v error -y -ss 26 -i "$src" -frames:v 1 -vf "scale=540:-2:flags=lanczos" -c:v libwebp -quality 82 "$out/first-minute.webp"
