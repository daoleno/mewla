package com.daoleno.mewla.phonedata

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.File
import java.time.LocalDateTime
import java.time.ZoneId

class FilesTest {
    @get:Rule val folder = TemporaryFolder()
    private val zone = ZoneId.of("Asia/Shanghai")
    private fun at(text: String) = LocalDateTime.parse(text).atZone(zone).toInstant().toEpochMilli()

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
}
