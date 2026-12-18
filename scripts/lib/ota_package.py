#!/usr/bin/env python3
"""Works around NSH 0.10's Android OTA check (docs/ci-release.md#ota-updates, "Android runtime parts").

`nsh publish` lists in a package the optional runtime parts its bundle imports: Mewla's client/ui imports `zlib`
(platform.ts) and nsh/base's `DiffView` (Git review), so its packages say `"parts": ["diff", "zlib"]`. NSH's Android
embedding has both (the bundled app uses them on every phone), but the profile its updater checks a package against
at download reports neither, so `checkForPackage` refuses every Mewla package ("it needs the runtime part `diff`,
which the host was built without"). The launcher's own check at start uses the full profile. Until NSH fixes the
download profile (https://github.com/longbridge/nsh/issues/6671), the release drops exactly those two parts from the
package's header and signs it again with the same release key: only the header and the signature change.

Refuses, loudly, anything else: another NSH than the pin it was checked on, another package format, other parts or
any Rust nshm requirement. The format (nsh-package lib.rs): "NSHP", u16 format 1, u16 flags, u32 header length, the
header (JSON), the files, then an Ed25519 signature by the release key over "nsh-package-v1\\0" + SHA-256 of
everything before it.

Usage: scripts/lib/ota_package.py strip-parts IN.nshpkg OUT.nshpkg --key release.secret
"""

from __future__ import annotations

import argparse
import base64
import hashlib
import json
import os
import re
import struct
import subprocess
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
# The NSH this was checked on: its Android runtime has these parts and its download check does not report them.
CHECKED_NSH = "v0.10.0"
UNREPORTED_PARTS = {"diff", "zlib"}
FORMAT = 1
CONTEXT = b"nsh-package-v1\0"
# PKCS#8 DER of an Ed25519 private key, before its 32-byte seed (RFC 8410).
ED25519_PKCS8_PREFIX = bytes.fromhex("302e020100300506032b657004220420")


class PackageError(ValueError):
    pass


def pinned_nsh(root: Path = ROOT) -> str:
    found = re.search(r'(?m)^version="([^"]+)"', (root / "client/scripts/fetch-nsh.sh").read_text(encoding="utf-8"))
    if not found:
        raise PackageError("client/scripts/fetch-nsh.sh pins no NSH version")
    return found.group(1)


def split(package: bytes) -> tuple[bytes, dict, bytes]:
    """The prefix (magic, format, flags), the header and the files of a package; its signature is left out."""
    if len(package) < 12 + 64 or package[:4] != b"NSHP":
        raise PackageError("not an NSH package")
    if struct.unpack_from("<H", package, 4)[0] != FORMAT:
        raise PackageError(f"package format {struct.unpack_from('<H', package, 4)[0]}, this script knows {FORMAT}")
    length = struct.unpack_from("<I", package, 8)[0]
    if 12 + length > len(package) - 64:
        raise PackageError("header length out of range")
    return package[:8], json.loads(package[12:12 + length]), package[12 + length:len(package) - 64]


def sign(secret_b64: str, message: bytes) -> bytes:
    """Ed25519 by OpenSSL (constant time), from `nsh keygen`'s base64 seed."""
    seed = base64.b64decode(secret_b64.strip())
    if len(seed) != 32:
        raise PackageError("the release key is not a 32-byte Ed25519 seed")
    pem = b"-----BEGIN PRIVATE KEY-----\n" + base64.encodebytes(ED25519_PKCS8_PREFIX + seed) + b"-----END PRIVATE KEY-----\n"
    with tempfile.TemporaryDirectory() as tmp:
        key, msg = Path(tmp) / "key.pem", Path(tmp) / "msg"
        fd = os.open(key, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        with os.fdopen(fd, "wb") as out:
            out.write(pem)
        msg.write_bytes(message)
        signature = subprocess.run(["openssl", "pkeyutl", "-sign", "-inkey", str(key), "-rawin", "-in", str(msg)],
                                   check=True, capture_output=True).stdout
    if len(signature) != 64:
        raise PackageError("openssl gave no Ed25519 signature")
    return signature


def strip_parts(package: bytes, secret_b64: str, nsh: str) -> bytes:
    if nsh != CHECKED_NSH:
        raise PackageError(f"NSH is {nsh}, this workaround was checked on {CHECKED_NSH}: check whether its Android "
                           "download profile still leaves out diff and zlib, then update CHECKED_NSH or drop the step")
    prefix, header, files = split(package)
    if header.get("requires"):
        raise PackageError(f"the package requires Rust nshm {sorted(header['requires'])}: not covered")
    parts = set(header.get("parts") or [])
    if not parts <= UNREPORTED_PARTS:
        raise PackageError(f"the package needs runtime parts {sorted(parts - UNREPORTED_PARTS)} beyond {sorted(UNREPORTED_PARTS)}")
    header.pop("parts", None)
    encoded = json.dumps(header, separators=(",", ":")).encode()
    body = prefix + struct.pack("<I", len(encoded)) + encoded + files
    return body + sign(secret_b64, CONTEXT + hashlib.sha256(body).digest())


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    parser.add_argument("command", choices=("strip-parts",))
    parser.add_argument("source", type=Path)
    parser.add_argument("out", type=Path)
    parser.add_argument("--key", type=Path, required=True, help="the release key's .secret")
    args = parser.parse_args(argv)
    try:
        out = strip_parts(args.source.read_bytes(), args.key.read_text(encoding="utf-8"), pinned_nsh())
    except (PackageError, OSError, json.JSONDecodeError, subprocess.CalledProcessError) as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 1
    args.out.write_bytes(out)
    print(f"{args.out}: parts {sorted(UNREPORTED_PARTS)} left out of the header, signed again")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
