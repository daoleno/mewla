package com.daoleno.mewla.phonedata

import org.json.JSONArray
import org.json.JSONObject
import java.time.Duration
import java.time.LocalDate
import java.time.ZonedDateTime
import java.time.format.DateTimeFormatter
import kotlin.math.roundToInt

/** What the computer asked about health (daemon/phonedata/health.go healthArgs). */
data class HealthAsk(val kinds: List<String>, val from: LocalDate, val to: LocalDate, val samples: Boolean) {
    companion object {
        fun of(args: JSONObject): HealthAsk {
            val kinds = args.optJSONArray("kinds")?.let { list -> (0 until list.length()).map { list.getString(it) } }.orEmpty()
            return HealthAsk(kinds, LocalDate.parse(args.getString("from")), LocalDate.parse(args.getString("to")), args.optString("detail") == "samples")
        }
    }
}

/** A night or a workout one app wrote, on the clock where it happened. */
data class Span(
    val app: String,
    val start: ZonedDateTime,
    val end: ZonedDateTime,
    /** A workout's kind. */
    val type: String = "",
    /** A night's stages: name, start, end. */
    val stages: List<Stage> = emptyList(),
) {
    val minutes: Int get() = Duration.between(start, end).toMinutes().toInt()
}

data class Stage(val name: String, val start: ZonedDateTime, val end: ZonedDateTime) {
    val minutes: Double get() = Duration.between(start, end).seconds / 60.0
}

/**
 * Turns what Health Connect holds into the days that go to the computer: only sums, first and last times, no record
 * ids. A day is the phone's calendar day where it happened. Pure, so its rules have tests.
 */
class HealthDays(private val ask: HealthAsk) {
    private val days = sortedMapOf<LocalDate, JSONObject>()

    fun put(day: LocalDate, kind: String, value: Any) {
        if (day < ask.from || day > ask.to) return
        days.getOrPut(day) { JSONObject().put("date", day.toString()) }.put(kind, value)
    }

    /** The nights, each on the day it ended. Two apps that recorded the same night count once. */
    fun sleep(nights: List<Span>): List<Span> {
        val shown = once(nights)
        for ((day, all) in shown.groupBy { it.end.toLocalDate() }) {
            val main = all.maxBy { asleep(it) }
            val value = JSONObject().put("asleep_min", asleep(main)).put("from", time(main.start)).put("to", time(main.end))
            for (name in listOf("deep", "light", "rem", "awake")) {
                val minutes = main.stages.filter { it.name == name }.sumOf { it.minutes }.roundToInt()
                if (minutes > 0) value.put("${name}_min", minutes)
            }
            val naps = all.filter { it !== main }.sortedBy { it.start }
            if (naps.isNotEmpty()) {
                value.put("also", JSONArray(naps.map { JSONObject().put("from", time(it.start)).put("to", time(it.end)).put("asleep_min", asleep(it)) }))
            }
            put(day, "sleep", value)
        }
        return shown
    }

    fun workouts(workouts: List<Span>) {
        for ((day, all) in once(workouts).groupBy { it.start.toLocalDate() }) {
            put(day, "workouts", JSONArray(all.sortedBy { it.start }.map { JSONObject().put("type", it.type).put("start", time(it.start)).put("min", it.minutes) }))
        }
    }

    /** Blood oxygen readings in percent. Nothing adds these up in Health Connect itself. */
    fun oxygen(readings: List<Pair<ZonedDateTime, Double>>) {
        for ((day, all) in readings.groupBy { it.first.toLocalDate() }) {
            put(day, "oxygen", JSONObject().put("avg", one(all.map { it.second }.average())).put("min", one(all.minOf { it.second })))
        }
    }

    fun has(kind: String): Boolean = days.values.any { it.has(kind) }

    fun json(): JSONArray = JSONArray(days.values.toList())

    companion object {
        private val CLOCK = DateTimeFormatter.ofPattern("HH:mm")
        private val ASLEEP = setOf("deep", "light", "rem", "asleep")

        fun time(at: ZonedDateTime): String = at.format(CLOCK)

        fun one(value: Double): Double = (value * 10).roundToInt() / 10.0

        /** Minutes asleep: the sleeping stages, or without any the whole night less the time awake. */
        fun asleep(night: Span): Int {
            val sleeping = night.stages.filter { it.name in ASLEEP }.sumOf { it.minutes }
            if (sleeping > 0) return sleeping.roundToInt()
            return (night.minutes - night.stages.filter { it.name == "awake" }.sumOf { it.minutes }).roundToInt()
        }

        /**
         * Each stretch of time once: of spans from different apps that overlap by more than half of the shorter, the
         * one with the most stages stays, then the longest. One app's own spans all stay.
         */
        fun once(spans: List<Span>): List<Span> {
            val kept = mutableListOf<Span>()
            for (span in spans.sortedWith(compareByDescending<Span> { it.stages.size }.thenByDescending { it.minutes })) {
                if (kept.none { it.app != span.app && overlap(it, span) * 2 > minOf(it.minutes, span.minutes) }) kept += span
            }
            return kept.sortedBy { it.start }
        }

        private fun overlap(a: Span, b: Span): Long {
            val start = maxOf(a.start.toInstant(), b.start.toInstant())
            val end = minOf(a.end.toInstant(), b.end.toInstant())
            return Duration.between(start, end).toMinutes().coerceAtLeast(0)
        }
    }
}
