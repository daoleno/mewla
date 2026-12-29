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

    def of_manifest(self, name):
        root = ET.parse(self.ANDROID / "phonedata/src" / name / "AndroidManifest.xml").getroot()
        ns = verify_aab.ANDROID_NS
        permissions = {el.get(f"{ns}name") for el in root.findall("uses-permission")}
        components = {el.get(f"{ns}name") for tag in ("service", "receiver", "provider", "activity", "activity-alias") for el in root.iter(tag)}
        return permissions, components

    def test_the_kinds_play_has_pass_and_every_other_is_refused(self):
        for name, kind in verify_aab.PHONE_KINDS.items():
            for permission in kind.permissions:
                self.assertEqual(len(self.check(manifest([permission]))), 0 if name in verify_aab.PLAY_KINDS else 1, permission)
            for component in kind.components:
                xml = manifest().replace("</application>", f'<service android:name="{component}"/></application>')
                self.assertEqual(len(self.check(xml)), 0 if name in verify_aab.PLAY_KINDS else 1, component)
        self.assertEqual(set(verify_aab.PHONE_KINDS) - set(verify_aab.PLAY_KINDS), {"sms", "call_log", "health", "photos", "files", "location_closed"})
        # A health data type no kind names yet is refused as well.
        self.assertEqual(len(self.check(manifest(["android.permission.health.READ_WEIGHT"]))), 1)

    def test_the_list_of_kinds_is_what_the_phone_data_module_asks_for(self):
        shared, components = self.of_manifest("main")
        self.assertEqual(shared - {"android.permission.WAKE_LOCK"}, verify_aab.play_kinds("permissions"))
        self.assertEqual(components, verify_aab.play_kinds("components") | set(verify_aab.PHONE_DATA_COMPONENTS))
        github, components = self.of_manifest("github")
        self.assertEqual(github, set(verify_aab.withheld("permissions")))
        self.assertEqual(components, set(verify_aab.withheld("components")))

    def test_the_code_of_a_kind_play_does_not_have_is_in_the_github_channels_sources(self):
        sources = self.ANDROID / "phonedata/src"
        for name in verify_aab.withheld("code"):
            path = pathlib.Path("java", *name.split(".")).with_suffix(".kt")
            self.assertTrue(any((sources / channel / path).is_file() for channel in ("github", "messages")), name)
            for channel in ("main", "play"):
                self.assertFalse((sources / channel / path).exists(), f"{name} in {channel}")

    def test_the_code_of_a_kind_play_does_not_have_is_refused(self):
        data = b"Lcom/daoleno/mewla/phonedata/PhoneData;"
        self.assertEqual(verify_aab.check_code(bundle({"base/dex/classes.dex": data})), [])
        self.assertEqual(len(verify_aab.check_code(bundle({"base/dex/classes.dex": data, "base/dex/classes2.dex": b"Lcom/daoleno/mewla/phonedata/SmsKind;"}))), 1)
        # Renamed or missing classes would pass unseen.
        self.assertEqual(len(verify_aab.check_code(bundle({"base/dex/classes.dex": b"La/b;"}))), 1)
        self.assertEqual(len(verify_aab.check_code(bundle({}))), 1)

    def test_rejects_another_reader_of_other_apps_notifications(self):
        service = '<service android:name="ai.mewla.Listener" android:permission="android.permission.BIND_NOTIFICATION_LISTENER_SERVICE"/></application>'
        self.assertEqual(len(self.check(manifest().replace("</application>", service))), 1)

    def test_phone_data_permissions_are_only_in_its_module(self):
        names = ("android.permission.health.", "READ_MEDIA_", "ACCESS_MEDIA_LOCATION", "_CONTACTS", "_SMS", "_CALL_LOG", "_CALENDAR", "_LOCATION\"", "MANAGE_EXTERNAL_STORAGE", "PACKAGE_USAGE_STATS", "QUERY_ALL_PACKAGES", "NOTIFICATION_LISTENER")
        holders = {p.relative_to(self.ANDROID).parts[0] for p in self.ANDROID.glob("*/src/**/AndroidManifest.xml") if any(name in p.read_text() for name in names)}
        self.assertEqual(holders, {"phonedata"})

    def test_no_workflow_builds_a_play_app_with_sms(self):
        # -Pmewla.messages=true is for showing Google the app; such a bundle blocks every release until it is approved.
        for workflow in (pathlib.Path(__file__).parents[2] / ".github/workflows").glob("*.yml"):
            self.assertNotIn("mewla.messages", workflow.read_text(), workflow.name)

    def test_phone_use_and_the_apks_own_update_are_linked_on_the_github_channel_alone(self):
        gradle = (self.ANDROID / "app/build.gradle.kts").read_text()
        github = gradle[gradle.index('if (channel == "github") {'):]
        for module in (':phone"', ':appupdate"'):
            self.assertIn(module, github[:github.index("}")])
            self.assertEqual(gradle.count(module), 1)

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
