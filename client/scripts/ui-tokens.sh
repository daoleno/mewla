#!/usr/bin/env bash
# The UI's token compliance (craft plan 12-06): how much of the type, radius, motion and colour in client/ui lands on
# the SPEC's tokens (nsh.json fontSize, theme.json radius-*, core/motion/tokens.ts). Seconds, no device. Prints one
# line per measure; `ui-tokens.test.ts` (bun test core) holds the line on the same patterns.
set -euo pipefail
ui="$(cd "$(dirname "$0")/../ui" && pwd)"
cd "$ui"
files="$(mktemp "${TMPDIR:-/tmp}/ui-tokens.XXXXXX")"
trap 'rm -f "$files"' EXIT
# Pages only: tests, fixtures and the art core/uiTokens.test.ts allows for good (What's New's miniatures) are left out.
find . -name "*.tsx" ! -name "*.test.tsx" ! -path "*/testing/*" ! -path "./fixture/*" ! -path "./.nsh/*" ! -path "./whatsnew/scenes.tsx" > "$files"
gg() { xargs -a "$files" grep -ohE "$1" 2>/dev/null || true; }
count() { gg "$1" | wc -l | tr -d ' '; }
on=$(count '\btext-(display|title|body|message|sub|caption|code|term|stat|micro|mac-body|mac-row|mac-sub|mac-small)\b')
named=$(count '\btext-(xs|sm|base|lg|xl|2xl|3xl|4xl|5xl)\b')
arb=$(count 'text-\[[0-9.]+(px)?\]')
inline=$(count 'fontSize: ?[0-9.]+')
total=$((on + named + arb + inline))
echo "TYPE on-token $on / $total ($((100 * on / (total > 0 ? total : 1)))%); off: named $named, arbitrary $arb, inline $inline"
echo "TYPE sizes in use: $( (gg 'text-\[[0-9.]+(px)?\]' | grep -oE '[0-9.]+'; gg 'fontSize: ?[0-9.]+' | grep -oE '[0-9.]+$'; gg '\btext-(xs|sm|base|lg|xl|2xl|3xl)\b' | sed 's/text-xs/12/;s/text-sm/14/;s/text-base/16/;s/text-lg/18/;s/text-xl/20/;s/text-2xl/24/;s/text-3xl/30/'; printf '32\n20\n17\n15\n13\n12\n') | sort -un | tr '\n' ' ')"
rad_tok=$(count 'rounded(-[tblr]{1,2})?-\(--radius-(control|group|bubble|sheet|menu)\)')
rad_full=$(count '\brounded(-[tblr]{1,2})?-full\b')
rad_arb=$(count 'rounded(-[tblr]{1,2})?-\[[0-9.]+px\]')
rad_named=$(count '\brounded(-[tblr]{1,2})?(-(sm|md|lg|xl|2xl|3xl))?\b' )
echo "RADIUS tokens $rad_tok, full $rad_full, arbitrary px $rad_arb, other named $((rad_named - rad_full))"
echo "RADIUS px in use: $(gg 'rounded(-[tblr]{1,2})?-\[[0-9.]+px\]' | grep -oE '[0-9.]+' | sort -un | tr '\n' ' ')"
mot_tok=$(count 'motion\.(dur|ease|spring|loop|toast|wait)|\bcurve\("|\bPRESS\b|animateLayout\(')
mot_lit=$(count '(duration|delay|Duration|Delay)[A-Za-z]*: ?[0-9]+')
echo "MOTION token refs $mot_tok, literal ms $mot_lit: $(gg '(duration|delay|Duration|Delay)[A-Za-z]*: ?[0-9]+' | grep -oE '[0-9]+' | sort -un | tr '\n' ' ')"
echo "PRESS pressables with the shared press: $(count 'activeStyle=\{PRESSED\}|activeStyle=\{PRESSED\}') of $(count 'active:(opacity|bg)-')"
echo "COLOR hex in tsx $(count '#[0-9A-Fa-f]{6}\b'), rgba in tsx $(count 'rgba?\(')"
echo "FILES with off-token type: $(xargs -a "$files" grep -lE 'text-\[[0-9.]+(px)?\]|\btext-(xs|sm|base|lg|xl|2xl|3xl)\b|fontSize: ?[0-9]' | wc -l | tr -d ' ') / $(wc -l < "$files" | tr -d ' ')"
