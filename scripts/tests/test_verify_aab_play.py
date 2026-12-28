import importlib.util
import io
import json
import pathlib
import re
import struct
import unittest
import xml.etree.ElementTree as ET
import zipfile


SCRIPT = pathlib.Path(__file__).parents[1] / "verify-aab-play.py"
SPEC = importlib.util.spec_from_file_location("verify_aab_play", SCRIPT)
verify_aab = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(verify_aab)


def manifest(permissions=(), providers=(), target="36", version_code="54"):
    items = "".join(f'<uses-permission android:name="{p}"/>' for p in permissions)
    provs = "".join(
        f'<provider android:name="{name}" android:authorities="{auth}"/>' for name, auth in providers
    )
    return (
        '<manifest xmlns:android="http://schemas.android.com/apk/res/android" '
        f'package="ai.mewla" android:versionName="0.2.14" android:versionCode="{version_code}">'
        f'<uses-sdk android:minSdkVersion="24" android:targetSdkVersion="{target}"/>{items}'
        f"<application>{provs}</application></manifest>"
    )


def elf64(alignments):
    """Minimal little-endian ELF64 with one PT_LOAD per alignment."""
    phoff, phentsize = 64, 56
    header = bytearray(64)
    header[:6] = b"\x7fELF\x02\x01"
    struct.pack_into("<Q", header, 0x20, phoff)
    struct.pack_into("<HH", header, 0x36, phentsize, len(alignments))
    table = b"".join(
        struct.pack("<IIQQQQQQ", 1, 5, 0, 0, 0, 0, 0, align) for align in alignments
    )
    return bytes(header) + table


def bundle(entries):
    data = io.BytesIO()
    with zipfile.ZipFile(data, "w") as archive:
        for name, content in entries.items():
            archive.writestr(name, content)
    data.seek(0)
    return zipfile.ZipFile(data)


class PlayManifestTests(unittest.TestCase):
    ANDROID = pathlib.Path(__file__).parents[2] / "client/android"

    def check(self, xml):
        return verify_aab.check_manifest(xml, "ai.mewla", "0.2.14", 54)

    def test_clean_play_manifest_passes(self):
        self.assertEqual(self.check(manifest(["android.permission.CAMERA"])), [])

    def test_rejects_self_update_and_overlay_permissions(self):
        errors = self.check(manifest([
            "android.permission.REQUEST_INSTALL_PACKAGES",
            "android.permission.SYSTEM_ALERT_WINDOW",
        ]))
        self.assertEqual(len(errors), 2)

    def test_rejects_health_permissions_and_the_phone_data_module(self):
        errors = self.check(manifest(["android.permission.health.READ_STEPS", "android.permission.health.READ_HEALTH_DATA_HISTORY"]))
        self.assertEqual(len(errors), 2)
        alias = manifest().replace("</application>", '<activity-alias android:name="com.daoleno.mewla.phonedata.HealthPermissionUsage"/></application>')
        self.assertEqual(len(self.check(alias)), 1)

    def test_rejects_the_photo_library(self):
        for name in ("READ_MEDIA_IMAGES", "READ_MEDIA_VIDEO", "READ_MEDIA_VISUAL_USER_SELECTED", "ACCESS_MEDIA_LOCATION", "READ_EXTERNAL_STORAGE"):
            self.assertEqual(len(self.check(manifest([f"android.permission.{name}"]))), 1, name)

    def test_every_permission_of_the_phone_data_module_is_refused(self):
        module = (self.ANDROID / "phonedata/src/main/AndroidManifest.xml").read_text()
        asked = set(re.findall(r'<uses-permission[^>]*android:name="([^"]+)"', module)) - {"android.permission.WAKE_LOCK", "android.permission.CAMERA"}
        self.assertIn("android.permission.READ_SMS", asked)
        for name in sorted(asked):
            self.assertEqual(len(self.check(manifest([name]))), 1, name)

    def test_rejects_a_reader_of_other_apps_notifications(self):
        service = '<service android:name="ai.mewla.Listener" android:permission="android.permission.BIND_NOTIFICATION_LISTENER_SERVICE"/></application>'
        self.assertEqual(len(self.check(manifest().replace("</application>", service))), 1)

    def test_phone_data_permissions_are_only_in_the_github_channels_module(self):
        names = ("android.permission.health.", "READ_MEDIA_", "ACCESS_MEDIA_LOCATION", "_CONTACTS", "_SMS", "_CALL_LOG", "_CALENDAR", "_LOCATION\"", "MANAGE_EXTERNAL_STORAGE", "PACKAGE_USAGE_STATS", "QUERY_ALL_PACKAGES", "NOTIFICATION_LISTENER")
        holders = {p.relative_to(self.ANDROID).parts[0] for p in self.ANDROID.glob("*/src/**/AndroidManifest.xml") if any(name in p.read_text() for name in names)}
        self.assertEqual(holders, {"phonedata"})
        gradle = (self.ANDROID / "app/build.gradle.kts").read_text()
        github = gradle[gradle.index('if (channel == "github") {'):]
        self.assertIn(':phonedata"', github[:github.index("}")])
        self.assertEqual(gradle.count(':phonedata"'), 1)

    def test_rejects_restricted_alarm_and_full_screen_permissions_and_allows_schedule_exact_alarm(self):
        errors = self.check(manifest([
            "android.permission.USE_EXACT_ALARM",
            "android.permission.USE_FULL_SCREEN_INTENT",
        ]))
        self.assertEqual(len(errors), 2)
        self.assertEqual(self.check(manifest(["android.permission.SCHEDULE_EXACT_ALARM"])), [])
        capped = manifest().replace(
            "<application>",
            '<uses-permission android:name="android.permission.SCHEDULE_EXACT_ALARM" android:maxSdkVersion="32"/><application>',
        )
        self.assertTrue(self.check(capped))

    def test_repo_channel_manifests_match_play_and_github_contracts(self):
        repo = pathlib.Path(__file__).parents[2]
        src = repo / "client/android/app/src"
        ns = verify_aab.ANDROID_NS

        def perms(path: pathlib.Path) -> dict[str, str | None]:
            root = ET.parse(path).getroot()
            return {
                el.get(f"{ns}name"): el.get(f"{ns}maxSdkVersion")
                for el in root.findall("uses-permission")
            }

        main_perms = perms(src / "main/AndroidManifest.xml")
        for p in ("android.permission.USE_EXACT_ALARM", "android.permission.SCHEDULE_EXACT_ALARM", "android.permission.USE_FULL_SCREEN_INTENT"):
            self.assertNotIn(p, main_perms)

        play_perms = perms(src / "play/AndroidManifest.xml")
        self.assertIn("android.permission.SCHEDULE_EXACT_ALARM", play_perms)
        self.assertIsNone(play_perms["android.permission.SCHEDULE_EXACT_ALARM"])
        self.assertNotIn("android.permission.USE_EXACT_ALARM", play_perms)
        self.assertNotIn("android.permission.USE_FULL_SCREEN_INTENT", play_perms)

        github_perms = perms(src / "github/AndroidManifest.xml")
        self.assertIn("android.permission.USE_EXACT_ALARM", github_perms)
        self.assertEqual(github_perms.get("android.permission.SCHEDULE_EXACT_ALARM"), "32")
        self.assertIn("android.permission.USE_FULL_SCREEN_INTENT", github_perms)

    def test_rejects_update_provider_by_name_or_authority(self):
        self.assertTrue(self.check(manifest(providers=[(verify_aab.UPDATE_PROVIDER, "x")])))
        self.assertTrue(self.check(manifest(providers=[("Other", "ai.mewla.appupdate")])))
        self.assertEqual(self.check(manifest(providers=[("Other", "ai.mewla.files")])), [])

    def test_rejects_wrong_target_sdk_and_identity(self):
        self.assertTrue(self.check(manifest(target="35")))
        self.assertTrue(self.check(manifest(version_code="53")))


class NativeLibraryTests(unittest.TestCase):
    def test_reads_load_alignments(self):
        self.assertEqual(verify_aab.elf_load_alignments(elf64([0x4000, 0x10000])), [0x4000, 0x10000])

    def test_accepts_16k_arm64_libraries(self):
        errors, report = verify_aab.check_native_libraries(
            bundle({"base/lib/arm64-v8a/liba.so": elf64([0x4000])})
        )
        self.assertEqual(errors, [])
        self.assertEqual(len(report), 1)

    def test_rejects_4k_alignment_and_other_abis(self):
        errors, _ = verify_aab.check_native_libraries(bundle({
            "base/lib/arm64-v8a/liba.so": elf64([0x1000]),
            "base/lib/x86_64/liba.so": elf64([0x4000]),
        }))
        self.assertEqual(len(errors), 2)


class PlayChannelTests(unittest.TestCase):
    """The Play bundle carries nothing of the GitHub channel (Phone use, in-app update)."""

    def check(self, application, permissions=()):
        xml = manifest(permissions).replace("<application></application>", f"<application>{application}</application>")
        return verify_aab.check_manifest(xml, "ai.mewla", "0.2.14", 54)

    def test_accepts_the_shared_components(self):
        self.assertEqual(self.check(
            '<service android:name="com.daoleno.mewla.push.MewlaFirebaseMessagingService"/>'
            '<receiver android:name="expo.modules.mewlalive.SmallWidgetProvider"/>'
        ), [])

    def test_rejects_phone_use_components_and_permission(self):
        self.assertTrue(self.check('<service android:name="com.daoleno.mewla.phone.PhoneUseService"/>'))
        self.assertTrue(self.check('<receiver android:name="com.daoleno.mewla.phone.PhoneBootReceiver"/>'))
        self.assertTrue(self.check(
            '<service android:name="expo.modules.mewlaphone.PairingAccessibilityService" '
            'android:permission="android.permission.BIND_ACCESSIBILITY_SERVICE"/>'
        ))
        self.assertTrue(self.check("", ["android.permission.WRITE_SECURE_SETTINGS"]))

    def test_rejects_the_in_app_update_provider(self):
        self.assertTrue(self.check(
            f'<provider android:name="{verify_aab.UPDATE_PROVIDER}" android:authorities="ai.mewla.files"/>'
        ))


if __name__ == "__main__":
    unittest.main()
