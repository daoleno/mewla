package com.daoleno.mewla.phonedata

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ConnectionsTest {
    private var kept: String? = null
    private fun open() = Connections({ kept }, { kept = it })

    @Test
    fun aKindIsConnectedToOneComputerAloneAndSurvivesARestart() {
        open().connect("home", "health", 5)
        assertEquals(mapOf("health" to 5L), open().of("home"))
        assertTrue(open().of("work").isEmpty())
    }

    @Test
    fun connectingAgainIsNewerButTheFirstTimeStays() {
        val c = open()
        c.connect("home", "health", 5)
        c.connect("home", "health", 9)
        assertEquals(9L, c.of("home")["health"])
        assertEquals(5L, c.first("health"))
    }

    @Test
    fun thePermissionStaysWhileAnotherComputerHasTheKind() {
        val c = open()
        c.connect("home", "health", 5)
        c.connect("work", "health", 6)
        assertTrue(c.disconnect("home", "health"))
        assertTrue(c.anywhere("health"))
        assertTrue(c.disconnect("work", "health"))
        assertFalse(c.anywhere("health"))
        assertNull(c.first("health"))
        assertFalse(c.disconnect("work", "health"))
    }

    @Test
    fun whatHungOnTheAssistantIsGoneFromEveryComputerAndTheRestStays() {
        val c = open()
        c.connect("home", "sms", 5)
        c.connect("home", "contacts", 5)
        c.connect("work", "sms", 6)
        c.told("work")
        assertTrue(c.disconnectEverywhere("sms"))
        assertFalse(c.anywhere("sms"))
        assertEquals(setOf("contacts"), c.of("home").keys)
        assertTrue(c.owesNews("work"))
        assertFalse(c.disconnectEverywhere("sms"))
    }

    @Test
    fun aComputerThatWasToldHasToHearOfTheLastDisconnect() {
        val c = open()
        c.connect("home", "health", 5)
        c.disconnect("home", "health")
        assertFalse("never told, so nothing to take back", c.owesNews("home"))
        c.connect("home", "health", 6)
        c.told("home")
        assertFalse(c.owesNews("home"))
        c.disconnect("home", "health")
        assertTrue(open().owesNews("home"))
        c.told("home")
        assertFalse(open().owesNews("home"))
    }

    @Test
    fun aComputerThatIsNoLongerPairedLosesItsKinds() {
        val c = open()
        c.connect("home", "health", 5)
        c.connect("work", "health", 6)
        assertEquals(emptyList<String>(), c.keep(listOf("work", "new")))
        assertTrue(c.of("home").isEmpty())
        assertEquals(listOf("health"), c.keep(listOf("new")))
        assertFalse(open().anywhere("health"))
    }

    @Test
    fun abrokenRecordIsNothingConnected() {
        kept = "{not json"
        assertTrue(open().of("home").isEmpty())
    }

    @Test fun whatTheComputerKnowsIsBelievedUntilItSaysMore() {
        var kept: String? = null
        val c = Connections({ kept }, { kept = it })
        c.connect("one", "sms", 1)
        assertTrue("unheard, it is not said to be old", c.knows("one", "sms"))
        assertTrue(c.known("one", listOf("health", "photos"), false))
        assertFalse(c.knows("one", "sms"))
        assertFalse("said twice is no news", c.known("one", listOf("health", "photos"), false))
        assertTrue(c.known("one", listOf("health", "photos", "sms"), true))
        assertTrue(c.knows("one", "sms") && c.said("one"))
        assertTrue(Connections({ kept }, { kept = it }).said("one"))
    }

    @Test fun turnedOffOnTheComputerNothingIsKeptForIt() {
        var kept: String? = null
        val c = Connections({ kept }, { kept = it })
        c.connect("one", "notifications", 1)
        assertTrue(c.inUse("notifications") && !c.inUse("sms"))
        assertTrue(c.turned("one", true))
        assertFalse(c.turned("one", true))
        // Still connected, also after a restart: only not in use.
        val again = Connections({ kept }, { kept = it })
        assertTrue("notifications" in again.of("one") && again.anywhere("notifications") && !again.inUse("notifications"))
        again.connect("two", "notifications", 2)
        assertTrue("another computer uses it", again.inUse("notifications"))
        assertTrue(again.turned("one", false) && again.inUse("notifications"))
    }
}
