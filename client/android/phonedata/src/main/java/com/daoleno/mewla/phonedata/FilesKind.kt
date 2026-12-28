package com.daoleno.mewla.phonedata

import android.content.Context
import android.content.Intent
import android.media.MediaScannerConnection
import android.os.Build
import android.os.Environment
import android.os.SystemClock
import android.os.storage.StorageManager
import android.provider.Settings
import androidx.activity.ComponentActivity
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.io.RandomAccessFile
import java.time.ZoneId

/** The phone's shared storage, all of it. Mirrors daemon/phonedata/phone.go filesTools. */
class FilesKind : SettingsKind("files", "files") {
    /** Before Android 11 there is no such access. */
    override fun offered(context: Context): Boolean = Build.VERSION.SDK_INT >= 30

    override fun allowed(context: Context): Boolean = Build.VERSION.SDK_INT >= 30 && Environment.isExternalStorageManager()

    override fun pages(context: Context): List<Intent> = listOf(Intent(Settings.ACTION_MANAGE_APP_ALL_FILES_ACCESS_PERMISSION, ofThisApp(context)), Intent(Settings.ACTION_MANAGE_ALL_FILES_ACCESS_PERMISSION))

    override suspend fun answer(context: Context, op: String, args: JSONObject, screen: ComponentActivity?): JSONObject {
        val tree = FileTree(roots(context))
        try {
            return when (op) {
                "find" -> tree.find(FileAsk.of(args, ZoneId.systemDefault()), args, SystemClock.elapsedRealtime() + FIND_MS) { SystemClock.elapsedRealtime() }
                "get" -> get(tree.file(args.getString("path")), args.optLong("offset"))
                "delete" -> delete(context, tree, args, screen)
                else -> throw Refused(Refused.FAILED, "This Mewla app cannot do that yet; update it")
            }
        } catch (e: IOException) {
            throw Refused(Refused.FAILED, "The phone could not read that file")
        }
    }

    private fun roots(context: Context): List<File> {
        val main = Environment.getExternalStorageDirectory()
        val cards = if (Build.VERSION.SDK_INT >= 30) context.getSystemService(StorageManager::class.java).storageVolumes.mapNotNull { it.directory } else emptyList()
        return (listOf(main) + cards).distinct()
    }

    private fun get(file: File, offset: Long): JSONObject = RandomAccessFile(file, "r").use { open ->
        val size = open.length()
        val bytes = ByteArray(minOf(PART.toLong(), maxOf(0, size - offset)).toInt())
        open.seek(offset)
        open.readFully(bytes)
        filePart(file.name, "", size, bytes, bytes.size)
    }

    private suspend fun delete(context: Context, tree: FileTree, args: JSONObject, screen: ComponentActivity?): JSONObject {
        val paths = args.getJSONArray("paths").let { list -> (0 until list.length()).map { list.getString(it) } }.distinct()
        val files = paths.map(tree::file)
        if (!agreed(screen, if (files.size == 1) "Delete this file?" else "Delete ${files.size} files?", listOf("For good, from this phone" to files.joinToString("\n", transform = tree::path)), "Delete")) return notDone()
        val deleted = files.filter { it.delete() }
        MediaScannerConnection.scanFile(context, deleted.map { it.path }.toTypedArray(), null, null)
        if (deleted.isEmpty()) throw Refused(Refused.FAILED, "The phone did not delete it")
        return JSONObject().put("done", true).put("deleted", deleted.size)
    }

    private companion object {
        const val FIND_MS = 12_000L
        const val PART = 1 shl 20
    }
}

/** What the computer asks to find. */
class FileAsk(val folder: String?, val list: Boolean, val query: String?, val type: String?, val changed: LongRange) {
    fun wants(file: File, changedAt: Long, isFolder: Boolean): Boolean {
        if (query != null && !saysAll(query, file.name)) return false
        if (type != null && (isFolder || file.extension.lowercase() !in (TYPES[type.lowercase()] ?: setOf(type.lowercase().removePrefix("."))))) return false
        return changedAt in changed
    }

    companion object {
        fun of(args: JSONObject, zone: ZoneId) = FileAsk(args.text("folder"), args.optBoolean("list"), args.text("query"), args.text("type"), daysOf(args, zone))

        private val TYPES = mapOf(
            "documents" to setOf("pdf", "doc", "docx", "xls", "xlsx", "ppt", "pptx", "txt", "md", "csv", "rtf", "odt", "ods", "epub", "pages", "numbers", "key", "wps"),
            "pictures" to setOf("jpg", "jpeg", "png", "gif", "webp", "heic", "heif", "bmp", "svg", "dng"),
            "videos" to setOf("mp4", "mov", "mkv", "avi", "webm", "3gp", "m4v"),
            "audio" to setOf("mp3", "m4a", "aac", "wav", "flac", "ogg", "opus", "amr", "wma"),
            "archives" to setOf("zip", "rar", "7z", "tar", "gz"),
            "apps" to setOf("apk", "apks", "xapk"),
        )
    }
}

/** The files under [roots], the first the phone's own storage: said by their path in it, and never one outside. */
class FileTree(roots: List<File>) {
    private val roots = roots.map { it.canonicalFile }

    fun path(file: File): String = file.canonicalPath.let { if (it.startsWith(roots[0].path + "/")) it.substring(roots[0].path.length + 1) else it }

    private fun at(path: String): File {
        val file = (if (roots.any { path == it.path || path.startsWith(it.path + "/") }) File(path) else File(roots[0], path)).canonicalFile
        if (roots.none { file == it || file.path.startsWith(it.path + "/") }) throw Refused(Refused.FAILED, "That is not in the phone's files")
        return file
    }

    fun file(path: String): File = at(path).also { if (!it.isFile) throw Refused(Refused.FAILED, "$path is not on the phone, or not a file") }

    fun find(ask: FileAsk, args: JSONObject, until: Long, now: () -> Long): JSONObject {
        val start = if (ask.folder == null) roots else listOf(at(ask.folder).also { if (!it.isDirectory) throw Refused(Refused.FAILED, "${ask.folder} is no folder on the phone") })
        // What the disk says of a file is read once: it may change meanwhile, and asking is slow.
        class Found(val file: File, val changed: Long, val folder: Boolean)
        val found = mutableListOf<Found>()
        val rest = ArrayDeque(start)
        var all = true
        while (rest.isNotEmpty()) {
            if (now() > until) {
                all = false
                break
            }
            for (file in rest.removeFirst().listFiles().orEmpty()) {
                val folder = file.isDirectory
                if (!folder || ask.list) {
                    val changed = file.lastModified()
                    if (ask.wants(file, changed, folder)) found += Found(file, changed, folder)
                }
                // Hidden folders are caches; other apps' own data is closed to everybody.
                if (folder && !ask.list && !file.name.startsWith(".") && path(file) !in CLOSED) rest += file
            }
        }
        val zone = ZoneId.systemDefault()
        return paged("files", found.sortedByDescending { it.changed }, args, 30) { one ->
            JSONObject().put("path", path(one.file)).put("changed", moment(one.changed, zone)).apply { if (one.folder) put("folder", true) else put("bytes", one.file.length()) }
        }.put("searched_all", all)
    }

    private companion object {
        val CLOSED = setOf("Android/data", "Android/obb")
    }
}
