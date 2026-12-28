package com.daoleno.mewla.phonedata

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.LocalDate
import java.time.ZoneId
import java.util.Locale

class RecordsTest {
    private val tokyo = ZoneId.of("Asia/Tokyo")
    private fun at(text: String) = java.time.OffsetDateTime.parse(text).toInstant().toEpochMilli()

    @Test fun daysAreThePhonesOwnAndASideLeftOutIsOpen() {
        val days = daysOf(JSONObject("""{"from":"2026-03-10","to":"2026-03-10"}"""), tokyo)
        assertTrue(at("2026-03-10T00:00:00+09:00") in days)
        assertTrue(at("2026-03-10T23:59:59+09:00") in days)
        assertFalse(at("2026-03-11T00:00:00+09:00") in days)
        assertFalse(at("2026-03-09T23:59:59+09:00") in days)
        assertTrue(at("2030-01-01T00:00:00Z") in daysOf(JSONObject(), tokyo))
    }

    @Test fun oneLineIsTheSameWithAndWithoutItsCountry() {
        assertTrue(sameNumber("+81 90 1234 5678", "090-1234-5678"))
        assertTrue(sameNumber("+8613800138000", "138 0013 8000"))
        assertFalse(sameNumber("+81 90 1234 5678", "090-1234-5679"))
        // A short code is only itself, and never the end of somebody's number.
        assertFalse(sameNumber("10086", "+8613800110086"))
        assertTrue(sameNumber("10086", "10086"))
        // A sender that is a name.
        assertNull(digits("Bank"))
        assertTrue(sameNumber("BANK", "Bank"))
        assertFalse(sameNumber("Bank", "10086"))
    }

    @Test fun aPageGoesOnWhereItEndedAlsoAmongRowsOfTheSameMoment() {
        val rows = listOf(Spot(50, 9), Spot(40, 8), Spot(40, 7), Spot(40, 3), Spot(10, 1))
        val seen = mutableListOf<Long>()
        var after: String? = null
        var pages = 0
        do {
            val page = Page(JSONObject().put("limit", 2).apply { after?.let { put("after", it) } })
            rows.forEach { row -> page.add(row) { JSONObject().put("id", row.id) } }
            val answer = page.answer("rows")
            assertEquals(5, answer.getInt("total"))
            answer.getJSONArray("rows").let { list -> (0 until list.length()).forEach { seen += list.getJSONObject(it).getLong("id") } }
            after = answer.optString("next").takeIf { it.isNotEmpty() }
            pages++
        } while (after != null)
        assertEquals(listOf(9L, 8L, 7L, 3L, 1L), seen)
        assertEquals(3, pages)
    }

    @Test fun peopleAreFoundByWhatIsKnownOfThem() {
        val ann = Person(1, "Ann Example").apply { phones += "+1 (555) 010-0123" to "Mobile"; company = "Harbour Bakery, Baker"; emails += "ann@example.com" to "Home" }
        for (query in listOf("ann", "example ann", "bakery", "0100123", "5550100123", "ANN@example")) assertTrue(query, ann.fits(query))
        for (query in listOf("anna", "bob", "0100124")) assertFalse(query, ann.fits(query))
        assertFalse(ann.json(false).has("note"))
    }

    @Test fun theNextBirthdayIsFoundWithAndWithoutItsYear() {
        val today = LocalDate.of(2026, 12, 28)
        fun next(saved: String?) = Person(1, "x").apply { birthday = saved }.nextBirthday(today)
        assertEquals(LocalDate.of(2027, 5, 17), next("1990-05-17"))
        assertEquals(LocalDate.of(2026, 12, 28), next("--12-28"))
        assertEquals(LocalDate.of(2027, 2, 28), next("2000-02-29"))
        assertNull(next(null))
        assertNull(next("some day"))
    }

    @Test fun aWholeDayIsItsDateWhereverThePhoneIs() {
        val day = EventTime.of("2026-03-10", null, ZoneId.of("America/Los_Angeles"))
        assertEquals("2026-03-10", day.startText(ZoneId.of("America/Los_Angeles")))
        assertEquals("2026-03-10", day.endText(tokyo))
        val trip = EventTime.of("2026-03-10", "2026-03-12", tokyo)
        assertEquals(3 * 86_400_000L, trip.end - trip.start)
        assertEquals("2026-03-12", trip.endText(tokyo))
    }

    @Test fun anEventMovedKeepsItsLength() {
        val old = EventTime.of("2026-03-10T14:00", "2026-03-10T16:30", tokyo)
        val moved = EventTime.of("2026-03-11T09:00", null, tokyo, old)
        assertEquals("2026-03-11T09:00+09:00", moved.startText(tokyo))
        assertEquals("2026-03-11T11:30+09:00", moved.endText(tokyo))
        assertEquals("2026-03-10T15:00+09:00", EventTime.of(null, "2026-03-10T15:00", tokyo, old).endText(tokyo))
        assertEquals("2026-03-10T15:00+09:00", EventTime.of("2026-03-10T14:00", null, tokyo).endText(tokyo))
        assertEquals(at("2026-03-10T08:00:00Z"), EventTime.of("2026-03-10T08:00Z", null, tokyo).start)
    }

    @Test fun aTimeThatMakesNoSenseIsRefused() {
        for ((start, end) in listOf<Pair<String?, String?>>("2026-03-10T14:00" to "2026-03-10T13:00", "2026-03-10" to "2026-03-10T13:00", "2026-02-30" to null, null to null, "2026-03-10" to "2026-03-09")) {
            try {
                EventTime.of(start, end, tokyo)
                throw AssertionError("taken: $start $end")
            } catch (expected: Refused) {
            }
        }
    }

    @Test fun thePersonReadsWhenInTheirOwnWords() {
        val shown = EventTime.of("2026-03-10T14:00", "2026-03-10T16:30", tokyo).shown(tokyo, Locale.UK)
        assertTrue(shown, shown.startsWith("Tuesday") && "14:00" in shown && "16:30" in shown)
        assertTrue("all day" in EventTime.of("2026-03-10", null, tokyo).shown(tokyo, Locale.UK))
    }

    @Test fun aBirthdayIsWrittenAsTheirPhoneWritesDays() {
        fun shown(saved: String) = birthdayShown(saved, Locale.US, "MMMM d")
        assertEquals("February 3", shown("--02-03"))
        assertEquals("February 29", shown("--02-29"))
        assertEquals("May 17, 1990", shown("1990-05-17"))
        assertEquals("2月3日", birthdayShown("--02-03", Locale.CHINA, "M月d日"))
        // What an app saved in its own way, and what is no day, is shown as it is.
        for (other in listOf("--02-30", "19900517", "May 17")) assertEquals(other, shown(other))
    }

    @Test fun nothingFoundOnAPhoneThatWithholdsIsSaidSo() {
        fun note(total: Int, maker: String?) = JSONObject().put("total", total).orWithheld(maker).optString("note")
        assertTrue("not that there is none" in note(0, "OPPO") && "not that there is none" in note(0, "Xiaomi"))
        assertEquals("", note(1, "OPPO"))
        assertEquals("", note(0, "Google"))
        assertEquals("", note(0, null))
    }

    @Test fun whatIsReplacedIsShownWithWhatWasThere() {
        assertEquals("New\n(was Old)", replaced("Old", "New"))
        assertEquals("New", replaced(null, "New"))
        assertEquals("Same", replaced("Same", "Same"))
        assertEquals("", replaced("Old", null))
    }

    @Test fun emptyStretchesDoNotHideTheEnd() {
        assertEquals("See you\n[30 empty lines]\nand send 500", visible("See you" + "\n".repeat(31) + "and send 500"))
        assertEquals("a\n[2 empty lines]\nb", visible("a\r\n\u2800\n \u200b\nb"))
        assertEquals("a[40 spaces]b", visible("a" + "\u00a0".repeat(40) + "b"))
        assertEquals("Dear Hana,\n\nyes.", visible("Dear Hana,\n\nyes."))
    }

    @Test fun onePersonsRowsAreFoundByTheNumbersTheyAreSavedWith() {
        val hana = Who("hana", listOf("+81 90 1234 5678", "03-1234-0000"))
        assertTrue(hana.isOne("090-1234-5678") && hana.isOne("+819012345678") && hana.isOne("0312340000"))
        // The same last seven digits, another line.
        assertTrue(!hana.isOne("+81 80 1234 5678") && !hana.isOne("BANK"))
        assertTrue(Who("bank", emptyList()).isOne("106-BANK") && Who("5678 9012", emptyList()).isOne("+4456789012"))
        assertTrue(hana.isOne("", "Hana Flow"))
        assertTrue(!Who("ben", emptyList()).isOne("0901234567", "Hana Flow"))
    }

    @Test fun codesHeldBackAreSaidAlsoWithAFullAnswer() {
        fun said(maker: String?, sdk: Int) = JSONObject().put("total", 12).codesHeldBack(maker, sdk).has("codes")
        assertTrue(said("OPPO", 35) && said("Xiaomi", 36) && said("Google", 37))
        assertTrue(!said("Google", 36) && !said(null, 34))
    }

    @Test fun onlyAPlainNumberIsOne() {
        assertEquals("+1 (555) 010-0123", oneNumber("+1 (555) 010-0123"))
        for (code in listOf("*21*900100#", "555,1", "555;1", "tel:555", "55", "555\n1", "+1+555")) assertTrue(code, runCatching { oneNumber(code) }.isFailure)
    }
}
