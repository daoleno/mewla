package com.daoleno.mewla.phonedata

import android.Manifest
import android.content.ContentUris
import android.content.Context
import android.os.Build
import android.provider.MediaStore
import androidx.activity.ComponentActivity
import org.json.JSONObject
import java.io.FileInputStream
import java.io.IOException
import java.nio.ByteBuffer
import java.time.ZoneId

/** The sound files on the phone. Mirrors daemon/phonedata/senses.go audioTools. */
class AudioKind : PermissionKind("audio", "audio", if (Build.VERSION.SDK_INT >= 33) Manifest.permission.READ_MEDIA_AUDIO else Manifest.permission.READ_EXTERNAL_STORAGE) {
    override suspend fun answer(context: Context, op: String, args: JSONObject, screen: ComponentActivity?): JSONObject = try {
        when (op) {
            "find" -> find(context, args)
            "get" -> get(context, args.getString("id").toLong(), args.optLong("offset"))
            else -> unknown()
        }
    } catch (e: IOException) {
        throw Refused(Refused.FAILED, "The phone could not read that file")
    }

    private fun find(context: Context, args: JSONObject): JSONObject {
        val zone = ZoneId.systemDefault()
        val days = daysOf(args, zone)
        val page = Page(args)
        val folder = if (Build.VERSION.SDK_INT >= 29) MediaStore.MediaColumns.RELATIVE_PATH else MediaStore.MediaColumns.DATA
        context.contentResolver.query(
            MediaStore.Audio.Media.EXTERNAL_CONTENT_URI,
            arrayOf(MediaStore.MediaColumns._ID, MediaStore.MediaColumns.DATE_ADDED, MediaStore.MediaColumns.DISPLAY_NAME, "title", "artist", "album", "duration", MediaStore.MediaColumns.SIZE, folder),
            null, null, "${MediaStore.MediaColumns.DATE_ADDED} DESC, ${MediaStore.MediaColumns._ID} DESC",
        )?.use { c ->
            while (c.moveToNext()) {
                val at = c.getLong(1) * 1000
                if (at !in days) continue
                val (file, title) = c.getString(2).orEmpty() to c.getString(3).orEmpty()
                fun known(i: Int) = c.getString(i)?.takeIf { it.isNotBlank() && it != MediaStore.UNKNOWN_STRING }
                val recording = isRecording(c.getString(8).orEmpty())
                if (args.optBoolean("recordings") && !recording) continue
                if (args.text("query")?.let { !saysAll(it, file, title, known(4), known(5)) } == true) continue
                page.add(Spot(at, c.getLong(0))) {
                    JSONObject().put("id", c.getLong(0).toString()).put("name", file).put("added", moment(at, zone)).put("seconds", c.getLong(6) / 1000).put("bytes", c.getLong(7)).apply {
                        if (title.isNotBlank() && !file.startsWith(title)) put("title", title)
                        // Android puts the folder's name for the album of a file that has none.
                        if (!recording) known(4)?.let { put("artist", it) }
                        if (!recording && has("artist")) known(5)?.let { put("album", it) }
                        if (recording) put("recording", true)
                    }
                }
            }
        } ?: throw Refused(Refused.FAILED, "The phone's sound files could not be read")
        return page.answer("audio")
    }

    private fun get(context: Context, id: Long, offset: Long): JSONObject {
        val uri = ContentUris.withAppendedId(MediaStore.Audio.Media.EXTERNAL_CONTENT_URI, id)
        val (name, type) = context.contentResolver.query(uri, arrayOf(MediaStore.MediaColumns.DISPLAY_NAME, MediaStore.MediaColumns.MIME_TYPE), null, null, null)
            ?.use { if (it.moveToFirst()) it.getString(0).orEmpty() to it.getString(1).orEmpty() else null } ?: throw Refused(Refused.FAILED, "That file is not on the phone any more")
        return (context.contentResolver.openFileDescriptor(uri, "r") ?: throw IOException("no file")).use { file ->
            val buffer = ByteBuffer.allocate(1 shl 20)
            FileInputStream(file.fileDescriptor).channel.let { channel ->
                channel.position(offset)
                while (buffer.hasRemaining() && channel.read(buffer) >= 0) Unit
            }
            filePart(name, type, file.statSize, buffer.array(), buffer.position())
        }
    }
}

/** Where recorders put what they record: Android's own folder, and the names makers use. */
internal fun isRecording(folder: String): Boolean = folder.lowercase().let { path -> RECORDERS.any { it in path } }

private val RECORDERS = listOf("recording", "recorder", "voice", "call_rec", "录音", "錄音")
