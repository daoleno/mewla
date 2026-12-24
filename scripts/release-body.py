#!/usr/bin/env python3
"""Write a release's notes at release time, from its commits: nothing about them is committed.

  release-body.py --tag vX.Y.Z [--previous vA.B.C] > notes.md

The changes are the subjects of the commits since the previous release tag (merges and release
preparation commits left out), newest first. A subject that says, before its first colon, that
something no longer happens, or starts with Fix, is listed under Fixed; the rest under Changes. Then how to get it and how to verify the downloads,
with the Android certificate fingerprint scripts/verify-release-identity.sh pins. --previous
defaults to the newest release tag that is an ancestor of --tag. A model may polish the text later
on its own key; these notes never wait for one.
"""

from __future__ import annotations

import argparse
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "scripts/lib"))
import ota  # noqa: E402

IPHONE_FIX_ONLY = ("Released as fix-only: installed iPhone apps may take its interface over the air "
                   "before App Store review.")
REPOSITORY_URL = "https://github.com/daoleno/mewla"
INSTALL_SCRIPT_URL = "https://mewla.ai/install.sh"
INSTALL_DOCS_URL = "https://mewla.ai/docs/install/"
TAG = re.compile(r"^v\d+\.\d+\.\d+(-beta\.\d+)?$")
PREPARE = re.compile(r"^Prepare v\d+\.\d+\.\d+(-beta\.\d+)?$")
# How this repository words a fix: "The app no longer crashes when ...: why", "Fix ...". Only the
# part before the first colon counts: what follows explains, and may quote the words.
FIX = re.compile(r"\bno longer\b|^fix(es|ed)?\b", re.IGNORECASE)


def is_fix(subject: str) -> bool:
    return bool(FIX.search(subject.split(":", 1)[0]))


def git(*args: str) -> str:
    return subprocess.run(["git", "-C", str(ROOT), *args], check=True, capture_output=True, text=True).stdout


def previous_tag(tag: str) -> str:
    for line in git("tag", "--merged", f"{tag}^", "--sort=-v:refname", "v*").splitlines():
        if TAG.match(line) and line != tag:
            return line
    raise SystemExit(f"error: no release tag before {tag}")


def certificate() -> str:
    source = (ROOT / "scripts/verify-release-identity.sh").read_text(encoding="utf-8")
    match = re.search(r'^EXPECTED_CERT_FP="([0-9A-F]{2}(?::[0-9A-F]{2}){31})"$', source, re.MULTILINE)
    if not match:
        raise SystemExit("error: no certificate fingerprint in scripts/verify-release-identity.sh")
    return match.group(1)


def changes(previous: str, tag: str) -> list[str]:
    subjects = git("log", "--no-merges", "--format=%s", f"{previous}..{tag}").splitlines()
    return [s.strip() for s in subjects if s.strip() and not PREPARE.match(s.strip())]


def body(tag: str, previous: str, subjects: list[str], cert: str, fix_only: bool = False) -> str:
    version = tag.removeprefix("v")
    fixed = [s for s in subjects if is_fix(s)]
    changed = [s for s in subjects if not is_fix(s)]
    sections = "".join(
        f"## {title}\n\n" + "\n".join(f"- {s}" for s in items) + "\n\n"
        for title, items in (("Fixed", fixed), ("Changes", changed))
        if items
    ) or "## Changes\n\n- Maintenance release.\n\n"
    record = f"{IPHONE_FIX_ONLY}\n\n" if fix_only else ""
    return f"""# Mewla {version}

{record}{sections}## Get it

- **Already installed?** Run `mewla update` on your computer, and install the new APK on Android.
- **New here?** `curl -fsSL {INSTALL_SCRIPT_URL} | sh` picks the right file for you. See [Install]({INSTALL_DOCS_URL}).
- **Mac (Apple Silicon):** `mewla-darwin-arm64.tar.gz`
- **Linux x64:** `mewla-linux-amd64.tar.gz`
- **Linux ARM:** `mewla-linux-arm64.tar.gz`
- **Windows x64:** `mewla-windows-amd64.zip`, or in PowerShell: `irm https://mewla.ai/install.ps1 | iex`
- **Android:** `mewla-android-arm64-{tag}.apk`. Android asks you to allow installs from unknown sources.

All changes: [{previous}...{tag}]({REPOSITORY_URL}/compare/{previous}...{tag})

<details markdown="1">
<summary>Verify downloads</summary>

`mewla update` and the installer check downloads for you. To check one by hand against `SHA256SUMS`:

```sh
grep 'mewla-linux-amd64.tar.gz$' SHA256SUMS | sha256sum -c -        # Linux
grep 'mewla-darwin-arm64.tar.gz$' SHA256SUMS | shasum -a 256 -c -   # Mac
```

On Windows, in PowerShell, compare with the `mewla-windows-amd64.zip` line of `SHA256SUMS`:

```powershell
(Get-FileHash mewla-windows-amd64.zip -Algorithm SHA256).Hash.ToLower()
```

Android signing certificate SHA-256:

```text
{cert}
```

</details>
"""


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    parser.add_argument("--tag", required=True)
    parser.add_argument("--previous")
    args = parser.parse_args(argv)
    if not TAG.match(args.tag):
        raise SystemExit(f"error: not a release tag: {args.tag}")
    previous = args.previous or previous_tag(args.tag)
    sys.stdout.write(body(args.tag, previous, changes(previous, args.tag), certificate(),
                          ota.declared_fix_only(args.tag, ROOT)))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
