#!/usr/bin/env bash
# From Brain, the cat opens the computer page; Calendar opens from there (below the computer's devices, so scrolled to).
set -euo pipefail
"$PHONE" tap 'home-cat|home-brain'
"$PHONE" tap-scroll 'Calendar'
"$PHONE" shows 'calendar-page'
