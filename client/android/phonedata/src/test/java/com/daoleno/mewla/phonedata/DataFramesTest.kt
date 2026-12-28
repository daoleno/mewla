package com.daoleno.mewla.phonedata

import org.junit.Assert.assertEquals
import org.junit.Test

/** The same frames daemon/phonedata/protocol.go reads. */
class DataFramesTest {
    private val health = KindState("health", 1_700_000_000_000, listOf("steps"), background = true)

    @Test
    fun helloSaysWhatIsConnectedAndSinceWhen() {
        val hello = DataFrames.hello("Pixel 8", 36, "0.5.22", "Europe/Paris", listOf(health))
        assertEquals("hello", hello.getString("type"))
        assertEquals(1, hello.getInt("version"))
        assertEquals("Europe/Paris", hello.getString("timezone"))
        val kind = hello.getJSONArray("kinds").getJSONObject(0)
        assertEquals("health", kind.getString("kind"))
        assertEquals(1_700_000_000_000, kind.getLong("since"))
        assertEquals("steps", kind.getJSONArray("allowed").getString(0))
        assertEquals(true, kind.getBoolean("background"))
    }

    @Test
    fun nothingConnectedIsSaidToo() = assertEquals(0, DataFrames.kinds(emptyList()).getJSONArray("kinds").length())

    @Test
    fun aRefusalNamesItsReason() {
        val r = DataFrames.refusal("7", Refused.OPEN_APP, "")
        assertEquals(false, r.getBoolean("ok"))
        assertEquals("open_app", r.getString("code"))
        assertEquals("7", r.getString("id"))
    }
}
