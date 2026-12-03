#!/usr/bin/env bash
# prove-all.sh: rerun every bug's property test against the code before its fix
# (fails) and against this checkout (passes). Rows in manifest.tsv:
# sha, test file, -run regex, optional seam patch (for a fix that had no seam).
# PRE=<scratch dir> is the reused worktree at each fix's parent.
set -u
here=$(cd "$(dirname "$0")" && pwd)
: "${PRE:?set PRE to a scratch dir for the parent checkouts}"
while IFS=$'\t' read -r sha file run patch; do
  [ -z "$sha" ] && continue
  "$here/prove.sh" "$sha" "$file" "$run" ${patch:+"$here/../../$patch"} | head -1
done < "$here/manifest.tsv"
git -C "$here" worktree remove --force "$PRE" 2>/dev/null
