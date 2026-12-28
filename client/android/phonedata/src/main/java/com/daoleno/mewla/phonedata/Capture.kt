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
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.io.RandomAccessFile
import kotlin.coroutines.resume
import kotlin.math.max

/** Hands the phone's own camera one empty file to fill, and nothing else. */
class CaptureProvider : FileProvider(R.xml.phone_capture)

/** What the person just made for an agent: one file, here until the computer has it, or something else is made. */
private class Made(private val context: Context, private val name: String) {
    val file: File get() = File(File(context.cacheDir, "phone-capture").apply { mkdirs() }, name)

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

    override suspend fun answer(context: Context, op: String, args: JSONObject, screen: ComponentActivity?): JSONObject {
        val made = Made(context, "picture.jpg")
        if (op == "get") return made.part(args.optLong("offset"), "image/jpeg")
        if (op != "take") unknown()
        if (!agreed(screen, "Take a picture?", listOf("For your agent" to args.getString("of")), "Open camera", ASK_FIRST_MS)) return notDone()
        val raw = Made(context, "camera.jpg").file
        raw.delete()
        try {
            val took = try {
                withTimeoutOrNull(ACT_MS - ASK_FIRST_MS - 10_000) { screen!!.resultOf(ActivityResultContracts.TakePicture(), FileProvider.getUriForFile(context, "${context.packageName}.phonecapture", raw)) }
            } catch (e: ActivityNotFoundException) {
                throw Refused(Refused.FAILED, "This phone has no camera app")
            }
            if (took != true || raw.length() == 0L) return notDone()
            small(raw, made.file)
            return JSONObject().put("done", true)
        } catch (e: IOException) {
            throw Refused(Refused.FAILED, "The phone could not read the picture")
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
    }
}

/** A recording the person starts and can stop, with a sign of it on the screen all the while. Mirrors daemon/phonedata/senses.go microphoneTools. */
class MicrophoneKind : PermissionKind("microphone", "microphone", Manifest.permission.RECORD_AUDIO) {
    override fun offered(context: Context): Boolean = context.packageManager.hasSystemFeature("android.hardware.microphone")

    override suspend fun answer(context: Context, op: String, args: JSONObject, screen: ComponentActivity?): JSONObject {
        val made = Made(context, "recording.m4a")
        if (op == "get") return made.part(args.optLong("offset"), "audio/mp4")
        if (op != "record") unknown()
        val seconds = args.optInt("seconds", 60).coerceIn(1, 90)
        if (!agreed(screen, "Record now?", listOf("For your agent" to args.getString("of"), "Up to" to "$seconds seconds"), "Record", ASK_FIRST_MS)) return notDone()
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
            val keep = withTimeoutOrNull(seconds * 1000L) { withContext(Dispatchers.Main) { stopped(screen!!) } } ?: true
            runCatching { recorder.stop() }.onSuccess { kept = keep }
            return if (kept) JSONObject().put("done", true) else notDone()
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
