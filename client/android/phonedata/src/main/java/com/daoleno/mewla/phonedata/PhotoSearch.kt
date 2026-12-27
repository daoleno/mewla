package com.daoleno.mewla.phonedata

import org.json.JSONObject
import java.time.LocalDate
import java.time.ZoneId
import kotlin.math.asin
import kotlin.math.cos
import kotlin.math.pow
import kotlin.math.sin
import kotlin.math.sqrt

/** One picture or video of the phone's library, as its index has it. */
data class Photo(
    val id: Long,
    val video: Boolean,
    val taken: Long,
    val album: String,
    val screenshot: Boolean = false,
    val width: Int = 0,
    val height: Int = 0,
    val bytes: Long = 0,
    val seconds: Long = 0,
)

data class Near(val lat: Double, val lon: Double, val km: Double) {
    fun has(place: DoubleArray): Boolean = distanceKm(lat, lon, place[0], place[1]) <= km
}

/** What the computer asks to find (daemon/phonedata/photos.go photosAsk). */
data class PhotoAsk(
    val from: LocalDate?,
    val to: LocalDate?,
    val album: String?,
    val kind: String,
    val near: Near?,
    val limit: Int,
    val after: Pair<Long, Long>?,
) {
    /** The days as an instant range, the end left out. */
    fun range(zone: ZoneId): LongRange? {
        if (from == null && to == null) return null
        val start = from?.atStartOfDay(zone)?.toInstant()?.toEpochMilli() ?: Long.MIN_VALUE
        val end = to?.plusDays(1)?.atStartOfDay(zone)?.toInstant()?.toEpochMilli() ?: Long.MAX_VALUE
        return start until end
    }

    fun wants(photo: Photo): Boolean = (album == null || photo.album == album) && when (kind) {
        "photos" -> !photo.video && !photo.screenshot
        "videos" -> photo.video
        "screenshots" -> photo.screenshot
        else -> true
    }

    companion object {
        fun of(args: JSONObject): PhotoAsk {
            fun day(name: String) = args.optString(name).takeIf { it.isNotEmpty() }?.let(LocalDate::parse)
            return PhotoAsk(
                day("from"), day("to"), args.optString("album").takeIf { it.isNotEmpty() }, args.optString("kind", "all"),
                args.optJSONObject("near")?.let { Near(it.getDouble("lat"), it.getDouble("lon"), it.getDouble("radius_km")) },
                args.optInt("limit", 30).coerceIn(1, 100),
                args.optString("after").takeIf { it.isNotEmpty() }?.let(::cursor),
            )
        }

        private fun cursor(text: String): Pair<Long, Long> {
            val (taken, id) = text.split(":").map { it.toLong() }
            return taken to id
        }
    }
}

/** The library as one question sees it, the newest first. */
class PhotoSearch(private val ask: PhotoAsk, all: List<Photo>) {
    private val days = all.sortedWith(compareByDescending(Photo::taken).thenByDescending(Photo::id))
    private val wanted = days.filter(ask::wants)
    val total: Int get() = wanted.size

    /** Every album of these days with its count, the largest first. */
    fun albums(most: Int): List<Pair<String, Int>> =
        days.groupingBy { it.album }.eachCount().toList().sortedWith(compareByDescending<Pair<String, Int>> { it.second }.thenBy { it.first }).take(most)

    /** What is left to look through after the answer before. */
    fun rest(): List<Photo> {
        val (taken, id) = ask.after ?: return wanted
        return wanted.filter { it.taken < taken || (it.taken == taken && it.id < id) }
    }

    companion object {
        fun next(photo: Photo) = "${photo.taken}:${photo.id}"
    }
}

fun distanceKm(lat1: Double, lon1: Double, lat2: Double, lon2: Double): Double {
    val dLat = Math.toRadians(lat2 - lat1)
    val dLon = Math.toRadians(lon2 - lon1)
    val a = sin(dLat / 2).pow(2) + cos(Math.toRadians(lat1)) * cos(Math.toRadians(lat2)) * sin(dLon / 2).pow(2)
    return 2 * 6371.0 * asin(sqrt(a.coerceIn(0.0, 1.0)))
}

/** The place a video names, as MediaMetadataRetriever gives it (ISO 6709): "+35.0116+135.7681/". */
fun videoPlace(text: String?): DoubleArray? {
    val found = Regex("""^([+-]\d+(?:\.\d+)?)([+-]\d+(?:\.\d+)?)""").find(text.orEmpty()) ?: return null
    val (lat, lon) = found.destructured
    return doubleArrayOf(lat.toDouble(), lon.toDouble()).takeIf(::onEarth)
}

/** A place that was measured: phones without one write 0, 0. */
fun onEarth(place: DoubleArray): Boolean =
    place[0] in -90.0..90.0 && place[1] in -180.0..180.0 && !(place[0] == 0.0 && place[1] == 0.0)

/**
 * When a picture was taken by its name: IMG_20251105_090000.jpg, Screenshot_2025-11-05-10-00-00.png, IMG-20251105-WA0001.jpg,
 * mmexport1762304400000.jpg (WeChat's, Unix milliseconds). Android has no date for a picture without a time zone in it,
 * and after a move to a new phone its file is only as old as the move.
 */
fun takenByName(name: String, zone: ZoneId): Long? {
    MOMENT.find(name)?.let { return it.value.toLong() }
    val (year, _, month, day, hour, minute, second) = DAY.find(name)?.destructured ?: return null
    fun number(text: String) = text.toIntOrNull() ?: 0
    return runCatching { LocalDate.of(number(year), number(month), number(day)).atTime(number(hour), number(minute), number(second)).atZone(zone).toInstant().toEpochMilli() }.getOrNull()
}

private val MOMENT = Regex("""(?<!\d)1[0-9]{12}(?!\d)""")
private val DAY = Regex("""(?<!\d)((?:19|20)\d{2})([-_.]?)(0[1-9]|1[0-2])\2(0[1-9]|[12]\d|3[01])(?:[-_. T]*([01]\d|2[0-3])[-_.:]?([0-5]\d)[-_.:]?([0-5]\d))?(?!\d)""")

/** Whether a picture is a screenshot: every maker keeps them in a folder of that name. */
fun isScreenshot(folder: String): Boolean = folder.contains("screenshot", ignoreCase = true)

/** A coordinate as a search answers it: three decimals, about 100 m. The exact place stays in the photo. */
internal fun about(degrees: Double): Double = Math.round(degrees * 1000) / 1000.0
