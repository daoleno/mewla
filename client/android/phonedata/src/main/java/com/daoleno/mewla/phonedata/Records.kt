package com.daoleno.mewla.phonedata

import android.os.Build
import android.util.Base64
import org.json.JSONArray
import org.json.JSONObject
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId

// What the kinds made of rows (contacts, events, messages, calls) share: days, who, words and going on from a page.

internal fun JSONObject.text(name: String): String? = optString(name).takeIf { it.isNotBlank() }

internal fun JSONObject.day(name: String): LocalDate? = text(name)?.let(LocalDate::parse)

/** The days `from` and `to` name, as an instant range; a side left out is open. */
internal fun daysOf(args: JSONObject, zone: ZoneId): LongRange {
    val from = args.day("from")?.atStartOfDay(zone)?.toInstant()?.toEpochMilli() ?: 0L
    val until = args.day("to")?.plusDays(1)?.atStartOfDay(zone)?.toInstant()?.toEpochMilli() ?: Long.MAX_VALUE
    return from until until
}

internal fun moment(at: Long, zone: ZoneId): String = Instant.ofEpochMilli(at).atZone(zone).toOffsetDateTime().withNano(0).toString()

/** Every word of [query] is somewhere in [texts], whatever its case. */
internal fun saysAll(query: String, vararg texts: String?): Boolean {
    val all = texts.filterNotNull().joinToString("\n").lowercase()
    return query.lowercase().split(Regex("\\s+")).filter { it.isNotEmpty() }.all { it in all }
}

/** The digits of a number, or null for a name: a sender may be "Bank" or "106-BANK". */
internal fun digits(text: String): String? = text.takeIf { t -> t.all { it.isDigit() || it in "+-() ./" } }?.filter(Char::isDigit)?.takeIf { it.length >= 3 }

/** The same line, one written with its country and one without ("+81 90 1234 5678", "090-1234-5678"). */
internal fun sameNumber(a: String, b: String): Boolean {
    val x = digits(a) ?: return a.equals(b, ignoreCase = true)
    val y = digits(b) ?: return false
    if (x == y) return true
    val (short, long) = listOf(x, y).sortedBy { it.length }
    val own = short.trimStart('0')
    return own.length >= 7 && long.endsWith(own)
}

/** Numbers that may be the same line have this in common: [sameNumber] is asked only of those. */
internal fun lineKey(number: String): String = digits(number)?.takeLast(7) ?: number.lowercase()

/** One number, as the computer's tools take it (daemon/phonedata phoneNumber). Anything more could be a code that changes the line. */
internal fun oneNumber(text: String): String =
    text.takeIf { Regex("\\+?[0-9 ()./-]{3,30}").matches(it) } ?: throw Refused(Refused.FAILED, "Only one plain number will do")

/** One row of a newest-first list: where to go on from. */
internal data class Spot(val at: Long, val id: Long) {
    override fun toString() = "$at-$id"

    /** Whether this row comes after [last] in a list that is newest first. */
    fun after(last: Spot?): Boolean = last == null || at < last.at || (at == last.at && id < last.id)

    companion object {
        fun of(text: String?): Spot? = text?.split("-")?.takeIf { it.size == 2 }?.let { (at, id) -> Spot(at.toLongOrNull() ?: return null, id.toLongOrNull() ?: return null) }
    }
}

/** A page of a newest-first list: rows are handed over in that order, and only those of the page are written out. */
internal class Page(args: JSONObject, usual: Int = 30) {
    private val limit = args.optInt("limit", usual).coerceIn(1, 200)
    private val last = Spot.of(args.text("after"))
    private val items = JSONArray()
    private var spot: Spot? = null
    private var more = false
    private var total = 0

    fun add(at: Spot, item: () -> JSONObject) {
        total++
        if (!at.after(last)) return
        if (items.length() >= limit) {
            more = true
            return
        }
        items.put(item())
        spot = at
    }

    fun answer(name: String): JSONObject = JSONObject().put(name, items).put("total", total).apply { if (more) put("next", spot.toString()) }
}

/** A page of a list in an order of its own: `after` is how many came before. */
internal fun <T> paged(name: String, rows: List<T>, args: JSONObject, usual: Int, item: (T) -> JSONObject): JSONObject {
    val from = args.text("after")?.toIntOrNull()?.coerceAtLeast(0) ?: 0
    val limit = args.optInt("limit", usual).coerceIn(1, 200)
    val page = rows.drop(from).take(limit)
    return JSONObject().put(name, JSONArray(page.map(item))).put("total", rows.size).apply { if (from + page.size < rows.size) put("next", (from + page.size).toString()) }
}

/** These makers' phones can hand an app an empty list, or leave out sign-in codes, although the permission is given. */
private val WITHHOLDERS = setOf("oppo", "oneplus", "realme", "xiaomi", "redmi", "poco")

/** Nothing found on such a phone is not proof that there is nothing: said with the answer. */
internal fun JSONObject.orWithheld(maker: String? = Build.MANUFACTURER): JSONObject = apply {
    if (optInt("total") == 0 && maker.orEmpty().lowercase() in WITHHOLDERS) {
        put("note", "Mewla found none. $maker phones can keep some from other apps, sign-in codes above all, or show them an empty list, without saying so: say that none was found, not that there is none, and that the phone's own privacy settings may hold it back.")
    }
}

/** What goes with every answer from the messages, also a full one: on these phones the newest code may be the missing one. */
internal fun JSONObject.codesHeldBack(maker: String? = Build.MANUFACTURER, sdk: Int = Build.VERSION.SDK_INT): JSONObject = apply {
    if (maker.orEmpty().lowercase() !in WITHHOLDERS && sdk < 37) return@apply
    put("codes", "This phone can hold sign-in codes back from other apps, some for hours, without saying so. A code that is not here may still have arrived, and an older one is not the new one: then the person reads it on the phone.")
}

/** A piece of one file; [size] is the whole file's (daemon/phonedata/came.go). */
internal fun filePart(name: String, type: String, size: Long, bytes: ByteArray, length: Int): JSONObject =
    JSONObject().put("name", name).put("type", type).put("size", size).put("bytes", Base64.encodeToString(bytes, 0, length, Base64.NO_WRAP))
