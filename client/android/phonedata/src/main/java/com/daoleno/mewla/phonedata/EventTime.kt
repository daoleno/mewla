package com.daoleno.mewla.phonedata

import java.time.Duration
import java.time.Instant
import java.time.LocalDate
import java.time.LocalDateTime
import java.time.OffsetDateTime
import java.time.ZoneId
import java.time.ZoneOffset
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import java.util.Locale

/**
 * When an event is, as Android's calendar keeps it: milliseconds, and for whole days midnight in UTC with the end left
 * out. To the computer a whole day is its date, and its end the last day of it.
 */
data class EventTime(val start: Long, val end: Long, val allDay: Boolean) {
    fun firstDay(zone: ZoneId): LocalDate = Instant.ofEpochMilli(start).atZone(if (allDay) ZoneOffset.UTC else zone).toLocalDate()

    /** The last day it touches; one that ends at midnight does not touch the next. */
    fun lastDay(zone: ZoneId): LocalDate = maxOf(firstDay(zone), Instant.ofEpochMilli(end - 1).atZone(if (allDay) ZoneOffset.UTC else zone).toLocalDate())

    fun startText(zone: ZoneId): String = if (allDay) firstDay(zone).toString() else moment(start, zone)

    fun endText(zone: ZoneId): String = if (allDay) lastDay(zone).toString() else moment(end, zone)

    /** For the person, in their own way of writing days and hours. */
    fun shown(zone: ZoneId, locale: Locale): String {
        val day = DateTimeFormatter.ofLocalizedDate(FormatStyle.FULL).withLocale(locale)
        val hour = DateTimeFormatter.ofLocalizedTime(FormatStyle.SHORT).withLocale(locale)
        val (first, last) = firstDay(zone) to lastDay(zone)
        if (allDay) return if (first == last) "${day.format(first)}, all day" else "${day.format(first)} – ${day.format(last)}"
        val (from, to) = Instant.ofEpochMilli(start).atZone(zone) to Instant.ofEpochMilli(end).atZone(zone)
        return if (from.toLocalDate() == to.toLocalDate()) "${day.format(from)}, ${hour.format(from)} – ${hour.format(to)}" else "${day.format(from)}, ${hour.format(from)} – ${day.format(to)}, ${hour.format(to)}"
    }

    companion object {
        /**
         * What the computer asks for: a day, or a time with or without its zone (the phone's own when left out). [old] is
         * what the event had: only the start moved keeps its length, only the end changed keeps its start.
         */
        fun of(start: String?, end: String?, zone: ZoneId, old: EventTime? = null): EventTime {
            val allDay = (start ?: end)?.let { it.length == 10 } ?: old?.allDay ?: throw Refused(Refused.FAILED, "An event needs a start")
            if (start != null && end != null && (start.length == 10) != (end.length == 10)) throw Refused(Refused.FAILED, "start and end are both days, or both times")
            val had = old?.takeIf { it.allDay == allDay }
            val from = start?.let { read(it, zone) } ?: had?.start ?: throw Refused(Refused.FAILED, "Give the start too")
            val until = when {
                end != null -> read(end, zone) + if (allDay) DAY else 0
                had != null -> from + (had.end - had.start)
                else -> from + if (allDay) DAY else HOUR
            }
            if (until < from || (allDay && until == from)) throw Refused(Refused.FAILED, "The event would end before it starts")
            return EventTime(from, until, allDay)
        }

        private fun read(text: String, zone: ZoneId): Long = try {
            when {
                text.length == 10 -> LocalDate.parse(text).atStartOfDay(ZoneOffset.UTC).toInstant()
                Regex("(Z|[+-]\\d{2}:\\d{2})$").containsMatchIn(text) -> OffsetDateTime.parse(text).toInstant()
                else -> LocalDateTime.parse(text).atZone(zone).toInstant()
            }.toEpochMilli()
        } catch (e: java.time.format.DateTimeParseException) {
            throw Refused(Refused.FAILED, "$text is no time")
        }

        private val DAY = Duration.ofDays(1).toMillis()
        private val HOUR = Duration.ofHours(1).toMillis()
    }
}
