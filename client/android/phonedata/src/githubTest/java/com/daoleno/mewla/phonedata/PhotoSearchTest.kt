package com.daoleno.mewla.phonedata

import org.json.JSONObject
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.ZoneId
import java.time.ZonedDateTime

class PhotoSearchTest {
    private fun ask(text: String) = PhotoAsk.of(JSONObject(text))
    private val library = listOf(
        Photo(1, false, 100, "Camera"), Photo(2, false, 300, "Camera"), Photo(3, true, 300, "Camera"),
        Photo(4, false, 200, "Screenshots", screenshot = true), Photo(5, false, 50, "Trip"),
    )

    @Test fun newestFirstAndPagesNeitherRepeatNorSkipPhotosOfTheSameMoment() {
        val seen = mutableListOf<Long>()
        var after = ""
        while (true) {
            val rest = PhotoSearch(ask("""{"limit":1,"after":"$after"}"""), library).rest()
            val photo = rest.firstOrNull() ?: break
            seen += photo.id
            after = PhotoSearch.next(photo)
        }
        assertEquals(listOf(3L, 2L, 4L, 1L, 5L), seen)
    }

    @Test fun kindsAndAlbumsNarrowTheAnswerButNotTheAlbumList() {
        fun ids(text: String) = PhotoSearch(ask(text), library).rest().map { it.id }
        assertEquals(listOf(2L, 1L, 5L), ids("""{"kind":"photos"}"""))
        assertEquals(listOf(3L), ids("""{"kind":"videos"}"""))
        assertEquals(listOf(4L), ids("""{"kind":"screenshots"}"""))
        val trip = PhotoSearch(ask("""{"album":"Trip"}"""), library)
        assertEquals(1, trip.total)
        assertEquals(listOf("Camera" to 3, "Screenshots" to 1), trip.albums(2))
    }

    @Test fun daysAreWholeDaysOnThePhonesCalendar() {
        val zone = ZoneId.of("Asia/Shanghai")
        fun at(text: String) = ZonedDateTime.parse(text).toInstant().toEpochMilli()
        val range = ask("""{"from":"2026-03-09","to":"2026-03-09"}""").range(zone)!!
        assertTrue(at("2026-03-09T00:00:00+08:00") in range)
        assertTrue(at("2026-03-09T23:59:59+08:00") in range)
        assertFalse(at("2026-03-10T00:00:00+08:00") in range)
        assertTrue(at("1999-01-01T00:00:00Z") in ask("""{"to":"2026-03-09"}""").range(zone)!!)
        assertNull(ask("{}").range(zone))
    }

    @Test fun nearIsADistanceAlsoAcrossTheDateLine() {
        val kyoto = Near(35.0116, 135.7681, 25.0)
        assertTrue(kyoto.has(doubleArrayOf(34.9671, 135.7727))) // Fushimi Inari
        assertFalse(kyoto.has(doubleArrayOf(34.6937, 135.5023))) // Osaka
        assertEquals(22.2, distanceKm(0.0, 179.9, 0.0, -179.9), 0.1)
    }

    @Test fun aSearchSaysAPlaceToAboutAHundredMetres() {
        assertEquals(listOf(35.012, -135.768, 0.0), listOf(35.011636, -135.768029, 0.0004).map(::about))
    }

    @Test fun aVideosPlaceIsReadAndNonsenseIsNone() {
        assertArrayEquals(doubleArrayOf(35.0116, 135.7681), videoPlace("+35.0116+135.7681/"), 1e-9)
        assertArrayEquals(doubleArrayOf(-33.86, 151.2), videoPlace("-33.86+151.20+12.5/"), 1e-9)
        for (none in listOf(null, "", "35,135", "+0.0000+0.0000/", "+95.0+10.0/")) assertNull(videoPlace(none))
    }

    @Test fun aPictureWithoutADateHasItsNames() {
        val zone = ZoneId.of("Asia/Shanghai")
        fun at(name: String) = takenByName(name, zone)?.let { java.time.Instant.ofEpochMilli(it).atZone(zone).toLocalDateTime().toString() }
        assertEquals("2025-11-05T09:00", at("IMG_20251105_090000.jpg"))
        assertEquals("2025-11-05T09:00:01", at("IMG_20251105_090001_1.jpg"))
        assertEquals("2025-11-05T10:00", at("Screenshot_2025-11-05-10-00-00-123_com.example.png"))
        assertEquals("2025-11-05T00:00", at("IMG-20251105-WA0001.jpg"))
        assertEquals("2025-11-05T09:00", at("mmexport1762304400000.jpg"))
        for (none in listOf("menu.jpg", "DSC_0042.JPG", "20251341.jpg", "IMG_2025110512345678.jpg", "photo-20250230.jpg")) assertNull(none, at(none))
    }

    @Test fun screenshotsAreKnownByTheirFolder() {
        for (folder in listOf("Pictures/Screenshots/", "DCIM/Screenshots/", "DCIM/ScreenShot")) assertTrue(isScreenshot(folder))
        assertFalse(isScreenshot("DCIM/Camera/"))
    }
}
