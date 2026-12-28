package com.daoleno.mewla.phonedata

import android.Manifest
import android.app.AlertDialog
import android.content.ActivityNotFoundException
import android.content.Context
import android.graphics.Bitmap
import android.graphics.ImageDecoder
import android.media.MediaRecorder
import android.os.Build
import androidx.activity.ComponentActivity
import androidx.activity.result.contract.ActivityResultContracts
import androidx.core.content.FileProvider
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.MainScope
import kotlinx.coroutines.async
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.coroutines.yield
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.io.RandomAccessFile
import kotlin.coroutines.resume
import kotlin.math.max

/** Hands the phone's own camera one empty file to fill, and nothing else. */
class CaptureProvider : FileProvider()

/**
 * What the person just made for an agent: one file, here until the computer has it, something else is made, its kind is
 * disconnected or turned off, or [KEEP_MS] are over. One that Mewla's own end left behind goes at the next start.
 */
internal class Made(private val context: Context, private val name: String) {
    val file: File get() = File(folder(context).apply { mkdirs() }, name)

    /** The file is whole; the computer has to fetch it now. */
    fun ready(kind: String) {
        val at = file.lastModified()
        PhoneData.later(KEEP_MS) { if (file.lastModified() == at) file.delete() }
        // Disconnected while it was being made: what is dropped then was not there yet.
        if (!PhoneData.inUse(kind)) file.delete()
    }

    companion object {
        private const val KEEP_MS = 5 * 60_000L
        const val ORIGINAL = "camera.jpg"
        private val OF = mapOf("camera" to listOf("picture.jpg", ORIGINAL), "microphone" to listOf("recording.m4a"))

        fun folder(context: Context) = File(context.cacheDir, "phone-capture")

        /** Deletes what is left of every kind that [inUse] does not name. */
        fun keepOnly(folder: File, inUse: (String) -> Boolean) {
            for ((kind, names) in OF) if (!inUse(kind)) names.forEach { File(folder, it).delete() }
        }
    }

    fun part(offset: Long, type: String): JSONObject {
        val made = file
        if (!made.isFile) throw Refused(Refused.FAILED, "It is not on the phone any more")
        return RandomAccessFile(made, "r").use { open ->
            val size = open.length()
            val bytes = ByteArray(minOf(1 shl 20, max(0, size - offset).toInt()))
            open.seek(offset)
            open.readFully(bytes)
            filePart(name, type, size, bytes, bytes.size).also { if (offset + bytes.size >= size) made.delete() }
        }
    }
}

/** How long the first question may stay, so that what follows it still fits [ACT_MS]. */
private const val ASK_FIRST_MS = 60_000L

/**
 * A picture the person takes with the phone's own camera. Mewla itself never opens the camera. Its permission is also the QR
 * scanner's, so it is not given back. Mirrors daemon/phonedata/senses.go cameraTools.
 */
class CameraKind : PermissionKind("camera", "camera", Manifest.permission.CAMERA) {
    override val returnable get() = false

    override fun offered(context: Context): Boolean = context.packageManager.hasSystemFeature("android.hardware.camera.any")

    /** The camera while it is open; true once the picture is ready, false when none was taken. */
    @Volatile private var taking: Deferred<Boolean>? = null

    /**
     * "take" answers as soon as the person opened the camera, and "get" says how it went on: with the camera in front of
     * it Android may cut Mewla off the network, and an answer that waited for the picture would be lost with the line.
     */
    override suspend fun answer(context: Context, op: String, args: JSONObject, screen: ComponentActivity?): JSONObject {
        val made = Made(context, "picture.jpg")
        if (op == "get") {
            if (!args.optBoolean("wait")) return made.part(args.optLong("offset"), "image/jpeg")
            val open = taking ?: throw Refused(Refused.FAILED, "It is not on the phone any more")
            val took = withTimeoutOrNull(WAIT_MS) { open.await() } ?: return JSONObject().put("waiting", true)
            return JSONObject().put("none", !took)
        }
        if (op != "take") unknown()
        if (!agreed(screen, "Take a picture?", listOf("For your agent" to args.getString("of")), "Open camera", ASK_FIRST_MS)) return notDone()
        taking?.cancel()
        made.file.delete()
        val opened = CompletableDeferred<Unit>()
        taking = MainScope().async { PhoneData.holding { take(context, screen!!, made.file, opened) } }
        try {
            withTimeoutOrNull(5_000) { opened.await() }
        } catch (e: ActivityNotFoundException) {
            throw Refused(Refused.FAILED, "This phone has no camera app")
        }
        return JSONObject().put("done", true)
    }

    private suspend fun take(context: Context, screen: ComponentActivity, to: File, opened: CompletableDeferred<Unit>): Boolean {
        val raw = Made(context, Made.ORIGINAL).file
        raw.delete()
        return try {
            val took = withTimeoutOrNull(CAMERA_MS) {
                val page = async { screen.resultOf(ActivityResultContracts.TakePicture(), FileProvider.getUriForFile(context, "${context.packageName}.phonecapture", raw)) }
                yield()
                opened.complete(Unit)
                page.await()
            }
            if (took != true || raw.length() == 0L) return false
            withContext(Dispatchers.IO) { small(raw, to) }
            Made(context, to.name).ready(name)
            true
        } catch (e: ActivityNotFoundException) {
            opened.completeExceptionally(e)
            false
        } catch (e: IOException) {
            false
        } finally {
            raw.delete()
        }
    }

    /** Readable, and without the place and the camera's details. */
    private fun small(from: File, to: File) {
        val picture = ImageDecoder.decodeBitmap(ImageDecoder.createSource(from)) { decoder, info, _ ->
            val scale = LONGEST.toDouble() / max(info.size.width, info.size.height)
            if (scale < 1) decoder.setTargetSize((info.size.width * scale).toInt().coerceAtLeast(1), (info.size.height * scale).toInt().coerceAtLeast(1))
            decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
        }
        to.outputStream().use { picture.compress(Bitmap.CompressFormat.JPEG, 88, it) }
        picture.recycle()
    }

    private companion object {
        const val LONGEST = 2400
        /** How long one "get" waits for the picture; the computer asks again. */
        const val WAIT_MS = 15_000L
        const val CAMERA_MS = 110_000L
    }
}

/** A recording the person starts and can stop, with a sign of it on the screen all the while. Mirrors daemon/phonedata/senses.go microphoneTools. */
class MicrophoneKind : PermissionKind("microphone", "microphone", Manifest.permission.RECORD_AUDIO) {
    override fun offered(context: Context): Boolean = context.packageManager.hasSystemFeature("android.hardware.microphone")

    override suspend fun answer(context: Context, op: String, args: JSONObject, screen: ComponentActivity?): JSONObject {
        val made = Made(context, "recording.m4a")
        // Recorded with Mewla in front all the while, so it is there, or the answer to "record" said that it is not.
        if (op == "get") return if (args.optBoolean("wait")) JSONObject().put("none", !made.file.isFile) else made.part(args.optLong("offset"), "audio/mp4")
        if (op != "record") unknown()
        val seconds = args.optInt("seconds", 60).coerceIn(1, 90)
        // In one with the question: nothing else comes over the sign that it records, and it ends when the line or the kind goes.
        val done = agreed(screen, "Record now?", listOf("For your agent" to args.getString("of"), "Up to" to "$seconds seconds"), "Record", ASK_FIRST_MS) { record(context, it, made, seconds) }
        return if (done == true) JSONObject().put("done", true) else notDone()
    }

    /** Whether there is a recording now. */
    private suspend fun record(context: Context, screen: ComponentActivity, made: Made, seconds: Int): Boolean {
        val file = made.file.also { it.delete() }
        @Suppress("DEPRECATION")
        val recorder = if (Build.VERSION.SDK_INT >= 31) MediaRecorder(context) else MediaRecorder()
        var kept = false
        try {
            recorder.setAudioSource(MediaRecorder.AudioSource.MIC)
            recorder.setOutputFormat(MediaRecorder.OutputFormat.MPEG_4)
            recorder.setAudioEncoder(MediaRecorder.AudioEncoder.AAC)
            recorder.setAudioSamplingRate(44_100)
            recorder.setAudioEncodingBitRate(96_000)
            recorder.setOutputFile(file.path)
            recorder.prepare()
            recorder.start()
            // Time over is a full recording; only Discard, or leaving Mewla, throws it away.
            val keep = withTimeoutOrNull(seconds * 1000L) { withContext(Dispatchers.Main) { stopped(screen) } } ?: true
            runCatching { recorder.stop() }.onSuccess { kept = keep }
            if (kept) made.ready(name)
            return kept
        } catch (e: CancellationException) {
            throw e // an IllegalStateException too, and no fault of the microphone
        } catch (e: IOException) {
            throw Refused(Refused.FAILED, "The phone could not record")
        } catch (e: IllegalStateException) {
            throw Refused(Refused.FAILED, "The phone's microphone is in use")
        } finally {
            recorder.release()
            if (!kept) file.delete()
        }
    }

    /** True for Stop, false when it is thrown away. */
    private suspend fun stopped(screen: ComponentActivity): Boolean = suspendCancellableCoroutine { done ->
        fun answer(value: Boolean) {
            if (done.isActive) done.resume(value)
        }
        val dialog = AlertDialog.Builder(screen, dialogTheme(screen)).setTitle("Recording").setPositiveButton("Stop") { _, _ -> answer(true) }.setNegativeButton("Discard") { _, _ -> answer(false) }.setCancelable(false).create()
        val left = object : androidx.lifecycle.DefaultLifecycleObserver {
            override fun onStop(owner: androidx.lifecycle.LifecycleOwner) = answer(false)
        }
        screen.lifecycle.addObserver(left)
        dialog.setOnDismissListener { screen.lifecycle.removeObserver(left); answer(false) }
        dialog.show()
        done.invokeOnCancellation { screen.runOnUiThread { if (dialog.isShowing) dialog.dismiss() } }
    }
}
