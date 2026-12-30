#!/usr/bin/env bash
# Settings › Permissions, there and back: the computer page's Permissions row opens the page of the computer in use,
# Android's Back returns to the computer page; Settings' Permissions row opens the same page, Back returns to Settings.
set -euo pipefail
dir="${FLOW_OUT:-$(mktemp -d "${TMPDIR:-/tmp}/flow-permissions.XXXXXX")}"
reach() { for _ in 1 2 3 4 5; do "$PHONE" tap "$1" 3 && return 0; "$PHONE" scroll; done; "$PHONE" tap "$1" 3; }
"$PHONE" tap 'home-cat|home-brain'
reach 'computer-permissions'
"$PHONE" shows 'permissions-page' 15
"$PHONE" shows 'Agents can use' 10
"$PHONE" shot "$dir/1-from-computer.png" > /dev/null
adb shell input keyevent 4
"$PHONE" shows 'computer-permissions' 10
if "$PHONE" shows 'permissions-page' 2; then echo "Back left the Permissions page open" >&2; exit 1; fi
reach '^Settings$'
reach 'settings-permissions'
"$PHONE" shows 'permissions-page' 15
"$PHONE" shot "$dir/2-from-settings.png" > /dev/null
adb shell input keyevent 4
"$PHONE" shows 'settings-permissions' 10
if "$PHONE" shows 'permissions-page' 2; then echo "Back left the Permissions page open" >&2; exit 1; fi
"$PHONE" shot "$dir/3-back-in-settings.png" > /dev/null
echo "shots: $dir"
