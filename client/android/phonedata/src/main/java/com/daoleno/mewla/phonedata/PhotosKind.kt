package com.daoleno.mewla.phonedata

import android.Manifest
import android.app.Activity
import android.content.ContentUris
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Bitmap
import android.graphics.ImageDecoder
import android.media.ExifInterface
import android.media.MediaMetadataRetriever
import android.net.Uri
import android.os.Build
import android.os.SystemClock
import android.provider.MediaStore
import android.provider.Settings
import android.util.Base64
import androidx.activity.ComponentActivity
import androidx.activity.result.IntentSenderRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.core.app.ActivityCompat
import androidx.core.content.ContextCompat
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.FileInputStream
import java.io.IOException
import java.nio.ByteBuffer
import java.time.Instant
import java.time.ZoneId
import java.util.concurrent.ConcurrentHashMap
import kotlin.math.max

/**
 * Photos: the phone's own library, through MediaStore. The computer asks in words and gets words; a picture leaves the
 * phone only when it is asked for by id, small unless the original is wanted. Moving to the trash is the system's own
 * question, over Mewla. Mirrors daemon/phonedata/photos.go.
 */
class PhotosKind : DataKind {
    override val name = "photos"

    /** Where each photo was taken (none: an empty array), once read: its own file has to be opened for that. */
    private val places = ConcurrentHashMap<Long, DoubleArray>()

    override suspend fun access(context: Context): Access {
        fun has(permission: String) = ContextCompat.checkSelfPermission(context, permission) == PackageManager.PERMISSION_GRANTED
        val allowed = mutableListOf<String>()
        if (Build.VERSION.SDK_INT >= 33) {
            if (has(Manifest.permission.READ_MEDIA_IMAGES)) allowed += "photos"
            if (has(Manifest.permission.READ_MEDIA_VIDEO)) allowed += "videos"
            if (allowed.isEmpty() && Build.VERSION.SDK_INT >= 34 && has(Manifest.permission.READ_MEDIA_VISUAL_USER_SELECTED)) allowed += CHOSEN
        } else if (has(Manifest.permission.READ_EXTERNAL_STORAGE)) {
            allowed += listOf("photos", "videos")
        }
        if (allowed.isNotEmpty() && (Build.VERSION.SDK_INT < 29 || has(Manifest.permission.ACCESS_MEDIA_LOCATION))) allowed += "places"
        return Access("ready", allowed, background = true)
    }

    override suspend fun ask(activity: ComponentActivity) {
        val asked = SystemClock.elapsedRealtime()
        activity.resultOf(ActivityResultContracts.RequestMultiplePermissions(), permissions())
        // Refused twice, the system answers without showing its question: its settings page is the way left.
        if (access(activity).allowed.isEmpty() && SystemClock.elapsedRealtime() - asked < NO_SHEET_MS) settings(activity)
    }

    override suspend fun giveBack(context: Context) {
        places.clear()
        if (Build.VERSION.SDK_INT >= 33) context.revokeSelfPermissionsOnKill(permissions().toList())
    }

    override fun limitMs(args: JSONObject): Long = if (args.optString("op") == "trash") TRASH_MS else super.limitMs(args)

    override suspend fun answer(context: Context, args: JSONObject, screen: ComponentActivity?): JSONObject = withContext(Dispatchers.IO) {
        try {
            when (args.optString("op")) {
                "find" -> find(context, PhotoAsk.of(args))
                "small" -> small(context, photo(context, args.getString("id")))
                "original" -> original(context, photo(context, args.getString("id")), args.optLong("offset"))
                "trash" -> trash(screen, args.getJSONArray("ids"))
                else -> throw Refused(Refused.FAILED, "This Mewla app cannot do that yet; update it")
            }
        } catch (e: SecurityException) {
            throw Refused(Refused.TAKEN_BACK)
        } catch (e: IOException) {
            throw Refused(Refused.FAILED, "The phone could not read that photo")
        }
    }

    // ---- finding -------------------------------------------------------------------------------

    private suspend fun find(context: Context, ask: PhotoAsk): JSONObject {
        val zone = ZoneId.systemDefault()
        val access = access(context).allowed
        val search = PhotoSearch(ask, rows(context, ask.range(zone)))
        val rest = search.rest()
        val items = JSONArray()
        val answer = JSONObject().put("items", items)
        fun day(photo: Photo) = Instant.ofEpochMilli(photo.taken).atZone(zone)
        fun add(photo: Photo, place: DoubleArray?) {
            val item = JSONObject().put("id", photo.id.toString()).put("taken", day(photo).toOffsetDateTime().withNano(0).toString())
                .put("kind", if (photo.video) "video" else if (photo.screenshot) "screenshot" else "photo").put("album", photo.album)
                .put("width", photo.width).put("height", photo.height).put("bytes", photo.bytes)
            if (photo.video) item.put("seconds", photo.seconds)
            if (place != null) item.put("lat", about(place[0])).put("lon", about(place[1]))
            items.put(item)
        }
        if (ask.near == null) {
            rest.take(ask.limit).forEach { add(it, null) }
            if (rest.size > ask.limit) answer.put("next", PhotoSearch.next(rest[ask.limit - 1]))
            answer.put("total", search.total)
        } else {
            if ("places" !in access) throw Refused(Refused.FAILED, "The person has not let Mewla read where photos were taken. Search by day or album instead.")
            val until = SystemClock.elapsedRealtime() + PLACES_MS
            var last: Photo? = null
            var searched = 0
            for (group in rest.chunked(READERS * 4)) {
                if (items.length() >= ask.limit || SystemClock.elapsedRealtime() > until) break
                val found = coroutineScope { group.map { async(Dispatchers.IO.limitedParallelism(READERS)) { place(context, it) } }.awaitAll() }
                for ((photo, place) in group.zip(found)) {
                    if (items.length() >= ask.limit) break
                    last = photo
                    searched++
                    if (place != null && ask.near.has(place)) add(photo, place)
                }
            }
            answer.put("searched", searched)
            if (searched < rest.size && last != null) answer.put("next", PhotoSearch.next(last)).put("searched_to", day(last).toLocalDate().toString())
        }
        answer.put("albums", JSONArray(search.albums(ALBUMS).map { (name, count) -> JSONObject().put("name", name).put("count", count) }))
        if (CHOSEN in access) answer.put("only_chosen", true)
        return answer
    }

    /** The library's index, or those rows with [ids]. A picture without a date of its own has its name's, else its file's. */
    private fun rows(context: Context, range: LongRange?, ids: List<Long>? = null): List<Photo> {
        val folder = if (Build.VERSION.SDK_INT >= 29) MediaStore.MediaColumns.RELATIVE_PATH else MediaStore.MediaColumns.DATA
        val columns = arrayOf(
            MediaStore.MediaColumns._ID, MediaStore.Files.FileColumns.MEDIA_TYPE, TAKEN, MediaStore.MediaColumns.DATE_MODIFIED, BUCKET, folder,
            MediaStore.MediaColumns.WIDTH, MediaStore.MediaColumns.HEIGHT, MediaStore.MediaColumns.SIZE, DURATION, MediaStore.MediaColumns.DISPLAY_NAME,
        )
        val types = "${MediaStore.Files.FileColumns.MEDIA_TYPE} IN (${MediaStore.Files.FileColumns.MEDIA_TYPE_IMAGE},${MediaStore.Files.FileColumns.MEDIA_TYPE_VIDEO})"
        val chosen = ids?.let { " AND ${MediaStore.MediaColumns._ID} IN (${it.joinToString(",")})" }.orEmpty()
        val found = mutableListOf<Photo>()
        val zone = ZoneId.systemDefault()
        context.contentResolver.query(MediaStore.Files.getContentUri("external"), columns, types + chosen, null, null)?.use { c ->
            while (c.moveToNext()) {
                val taken = c.getLong(2).takeIf { it > 0 } ?: takenByName(c.getString(10).orEmpty(), zone) ?: (c.getLong(3) * 1000)
                if (range != null && taken !in range) continue
                val video = c.getInt(1) == MediaStore.Files.FileColumns.MEDIA_TYPE_VIDEO
                found += Photo(
                    c.getLong(0), video, taken, c.getString(4).orEmpty(), !video && isScreenshot(c.getString(5).orEmpty()),
                    c.getInt(6), c.getInt(7), c.getLong(8), c.getLong(9) / 1000,
                )
            }
        }
        return found
    }

    private fun photo(context: Context, id: String): Photo =
        rows(context, null, listOf(id.toLong())).firstOrNull() ?: throw Refused(Refused.FAILED, "That photo is not on the phone any more, or Mewla may not see it")

    private fun place(context: Context, photo: Photo): DoubleArray? {
        val known = places.getOrPut(photo.id) {
            runCatching {
                open(context, photo) { file ->
                    if (photo.video) MediaMetadataRetriever().run {
                        try {
                            setDataSource(file.fileDescriptor)
                            videoPlace(extractMetadata(MediaMetadataRetriever.METADATA_KEY_LOCATION))
                        } finally {
                            release()
                        }
                    } else {
                        val at = FloatArray(2)
                        if (ExifInterface(file.fileDescriptor).getLatLong(at)) doubleArrayOf(at[0].toDouble(), at[1].toDouble()).takeIf(::onEarth) else null
                    }
                }
            }.getOrNull() ?: NOWHERE
        }
        return known.takeIf { it !== NOWHERE }
    }

    // ---- pictures ------------------------------------------------------------------------------

    private fun uri(photo: Photo): Uri =
        ContentUris.withAppendedId(if (photo.video) MediaStore.Video.Media.EXTERNAL_CONTENT_URI else MediaStore.Images.Media.EXTERNAL_CONTENT_URI, photo.id)

    /** The file as it is, with its place, when the person lets Mewla read places; else as the system shows it to any app. */
    private fun <T> open(context: Context, photo: Photo, read: (android.os.ParcelFileDescriptor) -> T): T {
        val whole = Build.VERSION.SDK_INT >= 29 && ContextCompat.checkSelfPermission(context, Manifest.permission.ACCESS_MEDIA_LOCATION) == PackageManager.PERMISSION_GRANTED
        val uri = uri(photo).let { if (whole) MediaStore.setRequireOriginal(it) else it }
        return (context.contentResolver.openFileDescriptor(uri, "r") ?: throw IOException("no file")).use(read)
    }

    private fun small(context: Context, photo: Photo): JSONObject {
        val picture = if (photo.video) frame(context, photo) else ImageDecoder.decodeBitmap(ImageDecoder.createSource(context.contentResolver, uri(photo))) { decoder, info, _ ->
            val scale = SMALL.toDouble() / max(info.size.width, info.size.height)
            if (scale < 1) decoder.setTargetSize((info.size.width * scale).toInt().coerceAtLeast(1), (info.size.height * scale).toInt().coerceAtLeast(1))
            decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
        }
        var bytes = ByteArray(0)
        for (quality in listOf(82, 60, 35)) {
            bytes = ByteArrayOutputStream().also { picture.compress(Bitmap.CompressFormat.JPEG, quality, it) }.toByteArray()
            if (bytes.size <= PART) break
        }
        picture.recycle()
        return part("${photo.id}.jpg", "image/jpeg", bytes.size.toLong(), bytes, bytes.size)
    }

    private fun frame(context: Context, photo: Photo): Bitmap = open(context, photo) { file ->
        val video = MediaMetadataRetriever()
        try {
            video.setDataSource(file.fileDescriptor)
            video.getScaledFrameAtTime(-1, MediaMetadataRetriever.OPTION_CLOSEST_SYNC, SMALL, SMALL) ?: throw IOException("no frame")
        } finally {
            video.release()
        }
    }

    private fun original(context: Context, photo: Photo, offset: Long): JSONObject {
        val (name, type) = context.contentResolver.query(uri(photo), arrayOf(MediaStore.MediaColumns.DISPLAY_NAME, MediaStore.MediaColumns.MIME_TYPE), null, null, null)
            ?.use { if (it.moveToFirst()) it.getString(0).orEmpty() to it.getString(1).orEmpty() else null } ?: throw IOException("no row")
        return open(context, photo) { file ->
            val buffer = ByteBuffer.allocate(PART)
            FileInputStream(file.fileDescriptor).channel.let { channel ->
                channel.position(offset)
                while (buffer.hasRemaining() && channel.read(buffer) >= 0) Unit
            }
            part(name, type, file.statSize, buffer.array(), buffer.position())
        }
    }

    private fun part(name: String, type: String, size: Long, bytes: ByteArray, length: Int) =
        JSONObject().put("name", name).put("type", type).put("size", size).put("bytes", Base64.encodeToString(bytes, 0, length, Base64.NO_WRAP))

    // ---- the trash -----------------------------------------------------------------------------

    private suspend fun trash(screen: ComponentActivity?, ids: JSONArray): JSONObject {
        if (Build.VERSION.SDK_INT < 30) throw Refused(Refused.FAILED, "This phone's Android cannot ask the person about deleting photos; it needs Android 11. They can delete them in their gallery.")
        if (screen == null) throw Refused(Refused.OPEN_APP)
        val found = rows(screen, null, (0 until ids.length()).map { ids.getString(it).toLong() })
        if (found.isEmpty()) throw Refused(Refused.FAILED, "Those photos are not on the phone any more, or Mewla may not see them")
        val question = MediaStore.createTrashRequest(screen.contentResolver, found.map(::uri), true)
        val result = screen.resultOf(ActivityResultContracts.StartIntentSenderForResult(), IntentSenderRequest.Builder(question.intentSender).build())
        return JSONObject().put("moved", if (result.resultCode == Activity.RESULT_OK) found.size else 0)
    }

    // ---- the page ------------------------------------------------------------------------------

    override suspend fun look(context: Context): JSONObject = JSONObject()

    /** "permissions": to choose more or all photos, the system's question again; to allow less, its settings. */
    override fun open(activity: ComponentActivity, page: String, app: String?) {
        val chosen = Build.VERSION.SDK_INT >= 34 &&
            ContextCompat.checkSelfPermission(activity, Manifest.permission.READ_MEDIA_IMAGES) != PackageManager.PERMISSION_GRANTED
        if (chosen) ActivityCompat.requestPermissions(activity, permissions(), MORE) else settings(activity)
    }

    private fun settings(activity: Activity) =
        activity.startActivity(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.fromParts("package", activity.packageName, null)))

    private fun permissions(): Array<String> = when {
        Build.VERSION.SDK_INT >= 34 -> arrayOf(
            Manifest.permission.READ_MEDIA_IMAGES, Manifest.permission.READ_MEDIA_VIDEO, Manifest.permission.READ_MEDIA_VISUAL_USER_SELECTED, Manifest.permission.ACCESS_MEDIA_LOCATION,
        )
        Build.VERSION.SDK_INT >= 33 -> arrayOf(Manifest.permission.READ_MEDIA_IMAGES, Manifest.permission.READ_MEDIA_VIDEO, Manifest.permission.ACCESS_MEDIA_LOCATION)
        Build.VERSION.SDK_INT >= 29 -> arrayOf(Manifest.permission.READ_EXTERNAL_STORAGE, Manifest.permission.ACCESS_MEDIA_LOCATION)
        else -> arrayOf(Manifest.permission.READ_EXTERNAL_STORAGE)
    }

    private companion object {
        /** Only the photos the person chose in Android's question. */
        const val CHOSEN = "chosen"
        const val NO_SHEET_MS = 700L
        const val MORE = 7301
        /** The longest side of a small copy: text on a menu or a whiteboard is still readable. */
        const val SMALL = 1280
        /** One frame carries this much; as base64 it stays below the computer's 2 MiB (daemon/server/phone_data.go). */
        const val PART = 1 shl 20
        const val ALBUMS = 40
        const val READERS = 4
        /** How long one question reads places; the computer goes on from where it stopped. */
        const val PLACES_MS = 12_000L
        const val TRASH_MS = 165_000L
        // In MediaStore's index since before Android 10 gave MediaColumns their names.
        const val TAKEN = "datetaken"
        const val BUCKET = "bucket_display_name"
        const val DURATION = "duration"
        val NOWHERE = DoubleArray(0)
    }
}
