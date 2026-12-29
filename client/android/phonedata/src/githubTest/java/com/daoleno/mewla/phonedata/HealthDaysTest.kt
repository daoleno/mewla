package com.daoleno.mewla.phonedata

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Test
import java.time.LocalDate
import java.time.ZoneOffset
import java.time.ZonedDateTime

/** Invented nights and workouts. */
class HealthDaysTest {
    private val ask = HealthAsk(listOf("sleep"), LocalDate.of(2026, 3, 2), LocalDate.of(2026, 3, 4), false)

    private fun at(day: Int, hour: Int, minute: Int = 0) = ZonedDateTime.of(2026, 3, day, hour, minute, 0, 0, ZoneOffset.ofHours(1))
    private fun days(fill: HealthDays.() -> Unit) = HealthDays(ask).apply(fill).json()
    private fun assertJson(expected: String, actual: Any) = assertEquals(JSONObject(expected).toString(), actual.toString().let { JSONObject(it).toString() })

    @Test
    fun aNightBelongsToTheDayItEnded() {
        val list = days { sleep(listOf(Span("band", at(2, 23, 30), at(3, 7)))) }
        assertEquals(1, list.length())
        assertJson("""{"date":"2026-03-03","sleep":{"asleep_min":450,"from":"23:30","to":"07:00"}}""", list.getJSONObject(0))
    }

    @Test
    fun stagesSayHowLongThePersonSlept() {
        val night = Span("band", at(2, 23), at(3, 3), stages = listOf(
            Stage("light", at(2, 23), at(3, 0, 30)), Stage("awake", at(3, 0, 30), at(3, 1)), Stage("deep", at(3, 1), at(3, 3)),
        ))
        val sleep = days { sleep(listOf(night)) }.getJSONObject(0).getJSONObject("sleep")
        assertEquals(210, sleep.getInt("asleep_min"))
        assertEquals(120, sleep.getInt("deep_min"))
        assertEquals(30, sleep.getInt("awake_min"))
        assertFalse(sleep.has("rem_min"))
    }

    @Test
    fun aNightTwoAppsRecordedCountsOnceAndTheOneWithStagesStays() {
        val phone = Span("phone", at(2, 22, 50), at(3, 7, 20))
        val band = Span("band", at(2, 23, 10), at(3, 7), stages = listOf(Stage("light", at(2, 23, 10), at(3, 7))))
        assertEquals(listOf(band), HealthDays.once(listOf(phone, band)))
    }

    @Test
    fun aNapTheSameDayCountsAndIsSaidBesideTheNight() {
        val sleep = days { sleep(listOf(Span("band", at(3, 13), at(3, 13, 40)), Span("band", at(2, 23), at(3, 7)))) }.getJSONObject(0).getJSONObject("sleep")
        assertEquals(520, sleep.getInt("asleep_min"))
        assertEquals(40, sleep.getJSONArray("also").getJSONObject(0).getInt("asleep_min"))
    }

    @Test
    fun aNightInTwoPartsIsOneTotal() {
        val sleep = days { sleep(listOf(Span("band", at(2, 23), at(3, 3)), Span("band", at(3, 4), at(3, 7)))) }.getJSONObject(0).getJSONObject("sleep")
        assertEquals(420, sleep.getInt("asleep_min"))
        assertEquals("23:00", sleep.getString("from"))
        assertEquals("04:00", sleep.getJSONArray("also").getJSONObject(0).getString("from"))
    }

    @Test
    fun aWatchThatStoppedDoesNotBeatTheWholeNight() {
        val stopped = Span("watch", at(2, 23), at(3, 3), stages = listOf(Stage("light", at(2, 23), at(3, 1)), Stage("deep", at(3, 1), at(3, 3))))
        val whole = Span("phone", at(2, 23), at(3, 7))
        assertEquals(listOf(whole), HealthDays.once(listOf(stopped, whole)))
    }

    private fun total(vararg nights: Span) = days { sleep(nights.toList()) }.getJSONObject(0).getJSONObject("sleep")

    @Test
    fun timeInBedDoesNotBeatTheSleepAWatchSaw() {
        val bed = Span("phone", at(2, 22), at(3, 8))
        val slept = Span("watch", at(2, 23), at(3, 6, 30), stages = listOf(Stage("light", at(2, 23), at(3, 3)), Stage("deep", at(3, 3), at(3, 6)), Stage("awake", at(3, 6), at(3, 6, 30))))
        val sleep = total(bed, slept)
        assertEquals(420, sleep.getInt("asleep_min"))
        assertFalse(sleep.has("also"))
        // Also where the watch wrote the night in two parts.
        val parts = total(bed, Span("watch", at(2, 23), at(3, 3), stages = listOf(Stage("light", at(2, 23), at(3, 3)))), Span("watch", at(3, 4), at(3, 7), stages = listOf(Stage("rem", at(3, 4), at(3, 7)))))
        assertEquals(420, parts.getInt("asleep_min"))
    }

    @Test
    fun anHourTwoAppsShareCountsOnce() {
        val sleep = total(Span("a", at(2, 23), at(3, 3)), Span("b", at(3, 2), at(3, 7)))
        assertEquals(480, sleep.getInt("asleep_min"))
        assertEquals(240, sleep.getJSONArray("also").getJSONObject(0).getInt("asleep_min"))
    }

    @Test
    fun timeAwakeIsNoSleepWithoutStagesEither() {
        val night = Span("band", at(2, 23), at(3, 7), stages = listOf(Stage("awake", at(3, 2), at(3, 2, 45))))
        assertEquals(435, HealthDays.asleep(night))
    }

    @Test
    fun aNightOneAppWroteTwiceCountsOnce() {
        val twice = listOf(Span("band", at(2, 23), at(3, 7)), Span("band", at(2, 23), at(3, 7, 1)))
        val sleep = days { sleep(twice) }.getJSONObject(0).getJSONObject("sleep")
        assertEquals(481, sleep.getInt("asleep_min"))
        assertFalse(sleep.has("also"))
    }

    @Test
    fun workoutsOfADayAreListedAndTheSameRunFromTwoAppsOnce() {
        val list = days {
            workouts(listOf(
                Span("watch", at(3, 18, 5), at(3, 18, 37), "running"), Span("strava", at(3, 18, 5), at(3, 18, 36), "running"),
                Span("watch", at(3, 7), at(3, 7, 20), "yoga"),
            ))
        }
        assertEquals("""[{"min":20,"start":"07:00","type":"yoga"},{"min":32,"start":"18:05","type":"running"}]""",
            list.getJSONObject(0).getJSONArray("workouts").let { all -> (0 until all.length()).joinToString(",", "[", "]") { i -> all.getJSONObject(i).run { """{"min":${getInt("min")},"start":"${getString("start")}","type":"${getString("type")}"}""" } } })
    }

    @Test
    fun onlyTheDaysAskedForAndOnlyThoseWithSomething() {
        val list = days {
            put(LocalDate.of(2026, 3, 1), "steps", 1)
            put(LocalDate.of(2026, 3, 4), "steps", 40)
            put(LocalDate.of(2026, 3, 2), "steps", 20)
            put(LocalDate.of(2026, 3, 5), "steps", 5)
            oxygen(listOf(at(2, 3) to 96.0, at(2, 4) to 93.0))
        }
        assertEquals(2, list.length())
        assertJson("""{"date":"2026-03-02","steps":20,"oxygen":{"avg":94.5,"min":93}}""", list.getJSONObject(0))
        assertEquals("2026-03-04", list.getJSONObject(1).getString("date"))
    }

    @Test
    fun theComputersQuestionIsReadAsItWritesIt() {
        val asked = HealthAsk.of(JSONObject("""{"kinds":["steps","sleep"],"from":"2026-03-01","to":"2026-03-03","detail":"samples"}"""))
        assertEquals(HealthAsk(listOf("steps", "sleep"), LocalDate.of(2026, 3, 1), LocalDate.of(2026, 3, 3), true), asked)
    }
}
