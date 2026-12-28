package com.daoleno.mewla.phonedata

import com.daoleno.mewla.phonedata.UseEvent.What.DARK
import com.daoleno.mewla.phonedata.UseEvent.What.FRONT
import com.daoleno.mewla.phonedata.UseEvent.What.LEFT
import com.daoleno.mewla.phonedata.UseEvent.What.UNLOCKED
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.File
import java.time.LocalDate
import java.time.LocalDateTime
import java.time.ZoneId

class OnThePhoneTest {
    @get:Rule val folder = TemporaryFolder()
    private val zone = ZoneId.of("Asia/Shanghai")
    private fun at(text: String) = LocalDateTime.parse(text).atZone(zone).toInstant().toEpochMilli()

    @Test fun timeInFrontIsAddedUpByDayAlsoOverMidnight() {
        val use = useByDay(
            listOf(
                UseEvent(at("2026-03-10T23:30:00"), UNLOCKED), UseEvent(at("2026-03-10T23:30:01"), FRONT, "reader"),
                UseEvent(at("2026-03-11T00:20:01"), DARK),
                UseEvent(at("2026-03-11T08:00:00"), UNLOCKED), UseEvent(at("2026-03-11T08:00:00"), FRONT, "reader"),
                // From one page of the app to the next: the old one leaves after the new one came.
                UseEvent(at("2026-03-11T08:05:00"), FRONT, "reader"), UseEvent(at("2026-03-11T08:05:00"), LEFT, "other"),
                UseEvent(at("2026-03-11T08:10:00"), LEFT, "reader"), UseEvent(at("2026-03-11T08:10:00"), FRONT, "maps"),
            ),
            zone, at("2026-03-11T08:15:00"),
        )
        val (first, second) = LocalDate.parse("2026-03-10") to LocalDate.parse("2026-03-11")
        assertEquals(29, use.getValue(first).apps.getValue("reader").ms / 60_000)
        assertEquals(1, use.getValue(first).unlocks)
        assertEquals(30, use.getValue(second).apps.getValue("reader").ms / 60_000)
        assertEquals(1, use.getValue(second).apps.getValue("reader").opened)
        // Still in front when the question came.
        assertEquals(5, use.getValue(second).apps.getValue("maps").ms / 60_000)
    }

    @Test fun anAppThatLeftWithoutComingAddsNothing() {
        assertTrue(useByDay(listOf(UseEvent(at("2026-03-10T10:00:00"), LEFT, "x"), UseEvent(at("2026-03-10T11:00:00"), DARK)), zone, at("2026-03-10T12:00:00")).values.all { it.apps.isEmpty() })
    }

    private fun note(key: String, at: Long, text: String) = Note(key, at, "Chat", "com.example.chat", "Hana", text)

    @Test fun aDayOfNotificationsIsKeptAndThenGone() {
        val file = File(folder.root, "n.json")
        val store = NotificationStore(file)
        val start = at("2026-03-10T09:00:00")
        store.add(note("a", start, "Hello"))
        store.add(note("a", start + 1000, "Hello\nSee you at seven?"))
        store.add(note("a", start + 2000, "Something else"))
        store.add(note("b", start + 3000, "Parcel"))
        store.write()
        val again = NotificationStore(file).all(start + 4000)
        // The chat's message with one more in it replaced the first; what it said anew is a row of its own.
        assertEquals(setOf("Hello\nSee you at seven?", "Something else", "Parcel"), again.map { it.text }.toSet())
        assertEquals(3, again.map { it.id }.toSet().size)
        assertEquals("Something else", again.single { it.key == "a" }.text)
        assertTrue(NotificationStore(file).all(start + 25 * 3_600_000L).isEmpty())
        store.forget()
        assertFalse(file.exists())
        assertTrue(store.all(start).isEmpty())
    }

    @Test fun aStoreThatCannotBeReadStartsEmpty() {
        val file = folder.newFile().apply { writeText("{half") }
        assertTrue(NotificationStore(file).all(0).isEmpty())
    }

    private fun tree(): FileTree {
        val root = folder.newFolder("0")
        fun put(path: String, day: String) = File(root, path).run { parentFile!!.mkdirs(); writeText(path); setLastModified(at("${day}T12:00:00")) }
        put("Download/ticket Kyoto.pdf", "2026-03-10")
        put("Download/menu.jpg", "2026-03-09")
        put("Documents/deep/report.docx", "2026-03-08")
        put("Android/data/com.example/secret.pdf", "2026-03-10")
        put("Android/media/com.example.chat/voice.opus", "2026-03-07")
        put(".cache/x.pdf", "2026-03-10")
        File(folder.root, "outside.txt").writeText("outside")
        return FileTree(listOf(root))
    }

    private fun FileTree.paths(args: String): List<String> = JSONObject(args).let { a ->
        find(FileAsk.of(a, zone), a, 1) { 0 }.getJSONArray("files").let { list -> (0 until list.length()).map { list.getJSONObject(it).getString("path") } }
    }

    @Test fun filesAreFoundByNameKindFolderAndDayNewestFirst() {
        val tree = tree()
        assertEquals(listOf("Download/ticket Kyoto.pdf", "Download/menu.jpg", "Documents/deep/report.docx", "Android/media/com.example.chat/voice.opus"), tree.paths("{}"))
        assertEquals(listOf("Download/ticket Kyoto.pdf"), tree.paths("""{"query":"kyoto TICKET"}"""))
        assertEquals(listOf("Download/ticket Kyoto.pdf", "Documents/deep/report.docx"), tree.paths("""{"type":"documents"}"""))
        assertEquals(listOf("Download/ticket Kyoto.pdf"), tree.paths("""{"type":".pdf"}"""))
        assertEquals(listOf("Download/menu.jpg"), tree.paths("""{"from":"2026-03-09","to":"2026-03-09"}"""))
        assertEquals(listOf("Documents/deep"), tree.paths("""{"folder":"Documents","list":true}"""))
    }

    @Test fun timeThatRanOutIsSaid() {
        val answer = tree().find(FileAsk.of(JSONObject(), zone), JSONObject(), 0) { 1 }
        assertFalse(answer.getBoolean("searched_all"))
    }

    @Test fun nothingOutsideThePhonesStorageIsReached() {
        val tree = tree()
        assertEquals("Download/menu.jpg", tree.path(tree.file("Download/../Download/menu.jpg")))
        for (path in listOf("../outside.txt", "Download/../../outside.txt", "/etc/hosts", "/data/data/x", File(folder.root, "outside.txt").path, "Download", "nothing.txt")) {
            val refused = runCatching { tree.file(path) }.exceptionOrNull()
            assertTrue(path, refused is Refused)
        }
        assertNull(runCatching { tree.file("Download/menu.jpg") }.exceptionOrNull())
    }

    @Test fun oneThatChangesAllTheTimeDoesNotPushTheOthersOut() {
        val file = java.io.File.createTempFile("notes", ".json").also { it.delete() }
        val store = NotificationStore(file)
        store.add(Note("parcel", 1, "Post", "post", "Parcel", "At the station"))
        for (i in 1..600) store.add(Note("score", 1L + i, "Match", "match", "Score", "goal number $i."))
        val all = store.all(1000)
        assertEquals(21, all.size)
        assertTrue(all.any { it.title == "Parcel" } && all.any { "600." in it.text })
        java.io.File(file.path + ".next").writeText("[")
        store.write()
        store.forget()
        assertTrue(!file.exists() && !java.io.File(file.path + ".next").exists())
    }

    @Test fun whatWasMadeGoesWithItsKind() {
        val folder = java.nio.file.Files.createTempDirectory("made").toFile()
        val all = listOf("picture.jpg", "camera.jpg", "recording.m4a")
        fun left() = folder.list()!!.sorted()
        all.forEach { java.io.File(folder, it).writeText("x") }
        Made.keepOnly(folder) { true }
        assertEquals(all.sorted(), left())
        Made.keepOnly(folder) { it == "microphone" }
        assertEquals(listOf("recording.m4a"), left())
        Made.keepOnly(folder) { false }
        assertEquals(emptyList<String>(), left())
        folder.delete()
    }
}
