#!/usr/bin/env python3
"""Verify a signed Google Play App Bundle against the Play channel contract.

Checks, all on the built AAB (client/android, -Pmewla.channel=play):
  - bundletool validate
  - merged base manifest: package / versionName / versionCode from
    client/ui/nsh.json (scripts/lib/release_identity.py), targetSdk 36, no
    REQUEST_INSTALL_PACKAGES or SYSTEM_ALERT_WINDOW, no self-update FileProvider
  - nothing of the GitHub channel: no Phone use services, receivers or
    permissions (WRITE_SECURE_SETTINGS, the accessibility service) and no GitHub self-update
    (its update is Google Play's In-App Updates, ChannelHosts in src/play)
  - of the phone's data (client/android/phonedata) only the kinds in PLAY_KINDS: each kind's permissions, components
    and code are listed in PHONE_KINDS, and those of a kind Google has not approved are refused
  - arm64-v8a native libraries only; every .so has 16 KB ELF LOAD alignment
  - every split APK bundletool generates passes `zipalign -c -P 16`
  - the universal APK carries the Ghostty notice and no forbidden imports
  - upload certificate SHA-256 is the Play upload key's, so Play App
    Signing with the existing key keeps GitHub and Play installs compatible

Requires: java, keytool, a pinned bundletool jar, Android build-tools >= 35
(zipalign -P) and readelf (for the Ghostty import check).

Usage:
  ./scripts/verify-aab-play.py --bundletool bundletool-all.jar app.aab
  ./scripts/verify-aab-play.py --manifest AndroidManifest.xml   # only the merged manifest, as Gradle left it (client.yml)
"""

from __future__ import annotations

import argparse
import json
import os
import re
import struct
import subprocess
import sys
import tempfile
import xml.etree.ElementTree as ET
import zipfile
from pathlib import Path
from typing import NamedTuple


ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "scripts" / "lib"))
import release_identity  # noqa: E402

# The Play UPLOAD key (public certificate): not the release key, which Play App Signing holds as the app signing key.
EXPECTED_CERT = "11:2F:41:F7:E6:3F:C8:5C:29:DA:7A:7E:C6:03:C2:DD:A8:8D:1E:38:4B:06:35:74:76:7D:E7:F0:01:7C:D9:D9"
TARGET_SDK = 36
PAGE_ALIGN = 16 * 1024
ALLOWED_ABIS = {"arm64-v8a"}
FORBIDDEN_PERMISSIONS = (
    "android.permission.REQUEST_INSTALL_PACKAGES",
    "android.permission.SYSTEM_ALERT_WINDOW",
    # Phone use grants it to itself over Wireless debugging (client/android/phone).
    "android.permission.WRITE_SECURE_SETTINGS",
    # Restricted Play declarations (Play build uses user-granted SCHEDULE_EXACT_ALARM and heads-up notifications).
    "android.permission.USE_EXACT_ALARM",
    "android.permission.USE_FULL_SCREEN_INTENT",
    # No kind of the phone's data asks for these, and Play wants a declaration for most of them.
    "android.permission.GET_ACCOUNTS",
    "android.permission.RECEIVE_SMS",
    "android.permission.WRITE_CALL_LOG",
    "android.permission.QUERY_ALL_PACKAGES",
    "com.android.permission.GET_INSTALLED_APPS",
    "android.permission.BLUETOOTH",
    "android.permission.BLUETOOTH_CONNECT",
    "android.permission.WRITE_SETTINGS",
)
HEALTH_PREFIX = "android.permission.health."


class Kind(NamedTuple):
    """What one kind of the phone's data (client/android/phonedata) puts into a build."""

    permissions: tuple[str, ...] = ()
    components: tuple[str, ...] = ()
    # Its code: a class the bundle must not hold while the kind is not in it.
    code: tuple[str, ...] = ()


_A = "android.permission."
_DATA = "com.daoleno.mewla.phonedata."
# Every kind, by its name on the wire (daemon/phonedata). A permission two kinds share stands with both.
PHONE_KINDS = {
    "notifications": Kind(components=(_DATA + "NotificationListener",)),
    "contacts": Kind((_A + "READ_CONTACTS", _A + "WRITE_CONTACTS")),
    "calendar": Kind((_A + "READ_CALENDAR", _A + "WRITE_CALENDAR")),
    "location": Kind((_A + "ACCESS_COARSE_LOCATION", _A + "ACCESS_FINE_LOCATION")),
    "calling": Kind((_A + "CALL_PHONE",)),
    "audio": Kind((_A + "READ_MEDIA_AUDIO", _A + "READ_EXTERNAL_STORAGE")),
    # CAMERA is in both channels for the pairing code as well.
    "camera": Kind((_A + "CAMERA",), (_DATA + "CaptureProvider",)),
    "microphone": Kind((_A + "RECORD_AUDIO",)),
    "alarms": Kind(("com.android.alarm.permission.SET_ALARM",)),
    "quiet": Kind((_A + "ACCESS_NOTIFICATION_POLICY",)),
    "now_playing": Kind(components=(_DATA + "NotificationListener",)),
    "app_use": Kind((_A + "PACKAGE_USAGE_STATS",)),
    # Each wants its own approval of Google's first (a declaration in Play Console).
    "sms": Kind((_A + "READ_SMS", _A + "SEND_SMS"), code=(_DATA + "SmsKind",)),
    "call_log": Kind((_A + "READ_CALL_LOG",), code=(_DATA + "CallLogKind",)),
    "health": Kind(
        tuple(
            HEALTH_PREFIX + name
            for name in (
                "READ_STEPS", "READ_DISTANCE", "READ_ACTIVE_CALORIES_BURNED", "READ_SLEEP", "READ_HEART_RATE",
                "READ_OXYGEN_SATURATION", "READ_EXERCISE", "READ_HEALTH_DATA_IN_BACKGROUND", "READ_HEALTH_DATA_HISTORY",
            )
        ),
        (_DATA + "HealthPrivacyActivity", _DATA + "HealthPermissionUsage"),
        (_DATA + "HealthKind",),
    ),
    "photos": Kind(
        (_A + "READ_MEDIA_IMAGES", _A + "READ_MEDIA_VIDEO", _A + "READ_MEDIA_VISUAL_USER_SELECTED", _A + "ACCESS_MEDIA_LOCATION"),
        code=(_DATA + "PhotosKind",),
    ),
    # Location with Mewla closed: a declaration with a video of its own, beside the kind that has it only while open.
    "location_closed": Kind((_A + "ACCESS_BACKGROUND_LOCATION",)),
    "files": Kind((_A + "MANAGE_EXTERNAL_STORAGE",), code=(_DATA + "FilesKind",)),
}
# The kinds the Play build has. An undeclared one blocks every release of the app on every track, testing too, so a kind
# comes in here only once Google has approved its declaration (docs/ci-release.md#google-play), with its code and
# manifest entries moved from phonedata/src/github to src/main (sms, call_log: `mewla.messages` on in its build.gradle.kts).
PLAY_KINDS = (
    "notifications", "contacts", "calendar", "location", "calling", "audio", "camera", "microphone", "alarms", "quiet",
    "now_playing", "app_use",
)
# What every kind goes through: a question from the computer while Mewla is closed.
PHONE_DATA_COMPONENTS = (_DATA + "AskService",)


def play_kinds(part: str) -> set[str]:
    return {item for kind in PLAY_KINDS for item in getattr(PHONE_KINDS[kind], part)}


def withheld(part: str) -> dict[str, str]:
    """Each permission, component or class (`part`) of a kind the Play build does not have, and that kind."""
    allowed = play_kinds(part)
    return {item: name for name, kind in PHONE_KINDS.items() if name not in PLAY_KINDS for item in getattr(kind, part) if item not in allowed}


UPDATE_PROVIDER = "com.daoleno.mewla.appupdate.AppUpdateFileProvider"
# Components only the GitHub channel merges in (client/android/phone and appupdate).
GITHUB_COMPONENT_PREFIXES = (
    "com.daoleno.mewla.phone.",
    "com.daoleno.mewla.appupdate.",
    "expo.modules.mewlaphone.",
)
ANDROID_NS = "{http://schemas.android.com/apk/res/android}"
LIB_RE = re.compile(r"^[^/]+/lib/([^/]+)/[^/]+\.so$")


def android_attr(element: ET.Element, name: str) -> str | None:
    return element.get(f"{ANDROID_NS}{name}")


def check_manifest(xml_text: str, package: str, version_name: str, version_code: int) -> list[str]:
    """Return contract violations in the merged base manifest."""
    errors: list[str] = []
    root = ET.fromstring(xml_text)
    if root.get("package") != package:
        errors.append(f"package: got {root.get('package')!r} want {package!r}")
    if android_attr(root, "versionName") != version_name:
        errors.append(f"versionName: got {android_attr(root, 'versionName')!r} want {version_name!r}")
    if android_attr(root, "versionCode") != str(version_code):
        errors.append(f"versionCode: got {android_attr(root, 'versionCode')!r} want {version_code}")

    sdk = root.find("uses-sdk")
    target = android_attr(sdk, "targetSdkVersion") if sdk is not None else None
    if target != str(TARGET_SDK):
        errors.append(f"targetSdkVersion: got {target!r} want {TARGET_SDK}")

    permission_elements = [
        item
        for tag in ("uses-permission", "uses-permission-sdk-23")
        for item in root.findall(tag)
    ]
    permissions = {android_attr(item, "name") for item in permission_elements}
    for permission in FORBIDDEN_PERMISSIONS:
        if permission in permissions:
            errors.append(f"forbidden permission in Play manifest: {permission}")
    not_approved = withheld("permissions")
    for permission in sorted(p for p in permissions if p):
        if permission in not_approved:
            errors.append(f"permission of the phone's {not_approved[permission]}, which Google has not approved, in Play manifest: {permission}")
        elif permission.startswith(HEALTH_PREFIX) and permission not in play_kinds("permissions"):
            errors.append(f"health permission in Play manifest: {permission}")
    for item in permission_elements:
        if android_attr(item, "name") == "android.permission.SCHEDULE_EXACT_ALARM" and android_attr(item, "maxSdkVersion") is not None:
            errors.append(
                f"SCHEDULE_EXACT_ALARM in Play manifest must not cap maxSdkVersion (got {android_attr(item, 'maxSdkVersion')!r})"
            )

    for provider in root.iter("provider"):
        name = android_attr(provider, "name") or ""
        authorities = android_attr(provider, "authorities") or ""
        if name == UPDATE_PROVIDER or any(a.endswith(".appupdate") for a in authorities.split(";")):
            errors.append(f"self-update FileProvider in Play manifest: {name} ({authorities})")

    phone_data = play_kinds("components") | set(PHONE_DATA_COMPONENTS)
    for tag in ("service", "receiver", "provider", "activity", "activity-alias"):
        for component in root.iter(tag):
            name = android_attr(component, "name") or ""
            if name.startswith(GITHUB_COMPONENT_PREFIXES):
                errors.append(f"GitHub-channel {tag} in Play manifest: {name}")
            if name.startswith(_DATA) and name not in phone_data:
                errors.append(f"{tag} of a kind of phone data the Play build does not have: {name}")
            if android_attr(component, "permission") == "android.permission.BIND_ACCESSIBILITY_SERVICE":
                errors.append(f"accessibility service in Play manifest: {name}")
            if android_attr(component, "permission") == "android.permission.BIND_NOTIFICATION_LISTENER_SERVICE" and name not in phone_data:
                errors.append(f"notification listener in Play manifest: {name}")
    return errors


def manifest_summary(xml_text: str) -> dict[str, object]:
    root = ET.fromstring(xml_text)
    sdk = root.find("uses-sdk")
    return {
        "package": root.get("package"),
        "versionName": android_attr(root, "versionName"),
        "versionCode": android_attr(root, "versionCode"),
        "minSdk": android_attr(sdk, "minSdkVersion") if sdk is not None else None,
        "targetSdk": android_attr(sdk, "targetSdkVersion") if sdk is not None else None,
        "permissions": sorted(
            android_attr(item, "name") or ""
            for tag in ("uses-permission", "uses-permission-sdk-23")
            for item in root.findall(tag)
        ),
    }


def check_code(bundle: zipfile.ZipFile) -> list[str]:
    """No code of a kind of phone data the Play build does not have: Play refuses hidden features too.

    Mewla's own classes keep their names through R8 (client/android/app/proguard-rules.pro), so a class is there or not.
    """
    dex = [bundle.read(name) for name in bundle.namelist() if name.endswith(".dex")]
    if not dex:
        return ["the bundle holds no code"]
    names = {**withheld("code"), **({} if "health" in PLAY_KINDS else {"androidx.health.connect.client.HealthConnectClient": "health"})}

    def held(name: str) -> bool:
        return any(f"L{name.replace('.', '/')};".encode() in part for part in dex)

    errors = [f"code of the phone's {kind} in the Play bundle: {name}" for name, kind in names.items() if held(name)]
    if not held(_DATA + "PhoneData"):
        errors.append("the phone's data is not in the Play bundle, or its classes lost their names, so the check above says nothing")
    return errors


def elf_load_alignments(data: bytes) -> list[int]:
    """Return p_align of every PT_LOAD segment in a 32- or 64-bit ELF."""
    if data[:4] != b"\x7fELF":
        raise ValueError("not an ELF file")
    is64 = data[4] == 2
    endian = "<" if data[5] == 1 else ">"
    if is64:
        phoff, = struct.unpack_from(endian + "Q", data, 0x20)
        phentsize, phnum = struct.unpack_from(endian + "HH", data, 0x36)
    else:
        phoff, = struct.unpack_from(endian + "I", data, 0x1C)
        phentsize, phnum = struct.unpack_from(endian + "HH", data, 0x2A)
    alignments = []
    for index in range(phnum):
        offset = phoff + index * phentsize
        p_type, = struct.unpack_from(endian + "I", data, offset)
        if p_type != 1:  # PT_LOAD
            continue
        if is64:
            p_align, = struct.unpack_from(endian + "Q", data, offset + 0x30)
        else:
            p_align, = struct.unpack_from(endian + "I", data, offset + 0x1C)
        alignments.append(p_align)
    if not alignments:
        raise ValueError("ELF has no PT_LOAD segments")
    return alignments


def check_native_libraries(bundle: zipfile.ZipFile) -> tuple[list[str], list[str]]:
    """Return (errors, report lines) for ABI set and 16 KB ELF alignment."""
    errors: list[str] = []
    report: list[str] = []
    abis: set[str] = set()
    for name in sorted(bundle.namelist()):
        match = LIB_RE.match(name)
        if not match:
            continue
        abis.add(match.group(1))
        try:
            alignments = elf_load_alignments(bundle.read(name))
        except (ValueError, struct.error) as exc:
            errors.append(f"{name}: {exc}")
            continue
        low = min(alignments)
        report.append(f"{name} LOAD align min=0x{low:x}")
        if low < PAGE_ALIGN or low % PAGE_ALIGN:
            errors.append(f"{name}: LOAD alignment 0x{low:x} is not 16 KB aligned")
    if not abis & ALLOWED_ABIS:
        errors.append(f"missing arm64-v8a native libraries (found {sorted(abis)})")
    if abis - ALLOWED_ABIS:
        errors.append(f"unexpected ABIs (Play build is arm64-only): {sorted(abis - ALLOWED_ABIS)}")
    return errors, report


def normalize_fingerprint(value: str) -> str:
    hexonly = re.sub(r"[^0-9A-Fa-f]", "", value).upper()
    return ":".join(hexonly[i : i + 2] for i in range(0, len(hexonly), 2)) if len(hexonly) == 64 else ""


def check_certificate(aab: Path) -> list[str]:
    out = subprocess.run(
        ["keytool", "-printcert", "-jarfile", str(aab)], capture_output=True, text=True
    ).stdout
    fingerprints = [normalize_fingerprint(m) for m in re.findall(r"SHA256:\s*([0-9A-Fa-f:]+)", out)]
    fingerprints = [fp for fp in fingerprints if fp]
    if not fingerprints:
        return ["AAB is not signed (keytool found no SHA-256 certificate)"]
    if fingerprints != [EXPECTED_CERT]:
        return [f"upload certificate SHA-256 mismatch: want {EXPECTED_CERT}, got {fingerprints}"]
    return []


def find_build_tool(name: str) -> str:
    sdk = os.environ.get("ANDROID_HOME") or os.environ.get("ANDROID_SDK_ROOT") or ""
    candidates = sorted(Path(sdk, "build-tools").glob(f"*/{name}"), key=lambda p: [
        int(part) if part.isdigit() else 0 for part in p.parent.name.split(".")
    ]) if sdk else []
    if candidates:
        return str(candidates[-1])
    raise SystemExit(f"error: {name} not found under $ANDROID_HOME/build-tools")


def run(cmd: list[str], **kwargs) -> subprocess.CompletedProcess:
    return subprocess.run(cmd, check=True, **kwargs)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("aab", type=Path, nargs="?")
    parser.add_argument("--bundletool", type=Path, help="pinned bundletool-all jar")
    parser.add_argument("--manifest", type=Path, help="check only this merged manifest of a production release build")
    args = parser.parse_args()

    tracked = release_identity.identity(release_identity.read_version(ROOT))
    package = tracked["package"]
    version_name = tracked["version"]
    version_code = int(tracked["version_code"])
    if args.manifest:
        errors = check_manifest(args.manifest.read_text(), package, version_name, version_code)
        print("\n".join(["FAIL: Play manifest", *(f"  - {error}" for error in errors)]) if errors else f"ok: Play manifest, phone data: {', '.join(PLAY_KINDS)}")
        return 1 if errors else 0
    if not args.aab or not args.bundletool:
        parser.error("an AAB and --bundletool, or --manifest")
    aab = args.aab.resolve()
    if not aab.is_file():
        raise SystemExit(f"error: AAB not found: {aab}")
    bundletool = ["java", "-jar", str(args.bundletool)]
    zipalign = find_build_tool("zipalign")
    errors: list[str] = []

    run(bundletool + ["validate", f"--bundle={aab}"], stdout=subprocess.DEVNULL)
    print("ok: bundletool validate")

    manifest = run(bundletool + ["dump", "manifest", f"--bundle={aab}"], capture_output=True, text=True).stdout
    errors += check_manifest(manifest, package, version_name, version_code)
    print("manifest:", json.dumps(manifest_summary(manifest), indent=2))

    with zipfile.ZipFile(aab) as bundle:
        errors += check_code(bundle)
        lib_errors, lib_report = check_native_libraries(bundle)
        errors += lib_errors
        print("\n".join(lib_report))
    errors += check_certificate(aab)

    with tempfile.TemporaryDirectory(prefix="aab-play.") as tmp:
        tmpdir = Path(tmp)
        # Split APKs as Play would serve them: uncompressed .so must sit on 16 KB.
        splits = tmpdir / "splits.apks"
        run(bundletool + ["build-apks", f"--bundle={aab}", f"--output={splits}"], stdout=subprocess.DEVNULL)
        with zipfile.ZipFile(splits) as archive:
            archive.extractall(tmpdir / "splits")
        split_apks = sorted((tmpdir / "splits").rglob("*.apk"))
        if not split_apks:
            errors.append("bundletool generated no split APKs")
        for apk in split_apks:
            result = subprocess.run([zipalign, "-c", "-P", "16", "-v", "4", str(apk)], capture_output=True, text=True)
            name = apk.relative_to(tmpdir / "splits")
            if result.returncode != 0:
                errors.append(f"zipalign -c -P 16 failed for {name}:\n{result.stdout[-2000:]}{result.stderr[-2000:]}")
            else:
                print(f"ok: zipalign -c -P 16 {name}")

        universal = tmpdir / "universal.apks"
        run(bundletool + ["build-apks", f"--bundle={aab}", f"--output={universal}", "--mode=universal"], stdout=subprocess.DEVNULL)
        with zipfile.ZipFile(universal) as archive:
            archive.extract("universal.apk", tmpdir)
        apk = tmpdir / "universal.apk"
        for cmd in (
            [str(ROOT / "scripts/verify-apk-notice.sh"), str(apk)],
            [str(ROOT / "scripts/verify-android-native-symbols.py"), "--lock",
             str(ROOT / "native/terminal-vt/native.lock.json"), "--apk", str(apk)],
        ):
            if subprocess.run(cmd).returncode != 0:
                errors.append(f"universal APK check failed: {Path(cmd[0]).name}")

    if errors:
        print("FAIL: Play AAB verification", file=sys.stderr)
        for error in errors:
            print(f"  - {error}", file=sys.stderr)
        return 1
    print(f"ok: AAB package={package} versionName={version_name} versionCode={version_code} targetSdk={TARGET_SDK}")
    print("ok: no REQUEST_INSTALL_PACKAGES / SYSTEM_ALERT_WINDOW, no update FileProvider")
    print(f"ok: phone data: {', '.join(PLAY_KINDS)}; nothing of {', '.join(sorted(set(PHONE_KINDS) - set(PLAY_KINDS)))}")
    print("ok: no Phone use or GitHub self-update component (Play channel)")
    print("ok: arm64-v8a only; every .so 16 KB LOAD-aligned; split APKs pass zipalign -P 16")
    print("ok: upload certificate SHA-256 matches public identity")
    return 0


if __name__ == "__main__":
    sys.exit(main())
