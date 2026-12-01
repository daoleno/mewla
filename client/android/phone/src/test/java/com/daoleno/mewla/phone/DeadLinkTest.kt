package com.daoleno.mewla.phone

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class DeadLinkTest {
    private val grace = 60_000L
    private fun link() = DeadLink(grace)

    @Test
    fun aLinkThatHasNeverBeenDownIsNotDead() {
        assertFalse(link().dead(10_000_000))
    }

    @Test
    fun aShortBlipChangesNothing() {
        val l = link()
        l.changed(online = false, now = 1_000)
        assertFalse(l.dead(1_000 + grace - 1))
        assertEquals("Writer", l.holder("Writer", 1_000 + grace - 1))
        l.changed(online = true, now = 1_000 + grace - 1)
        assertFalse(l.dead(1_000 + 10 * grace))
    }

    @Test
    fun downForTheWholeGraceIsDeadAndTheAgentHoldsNothing() {
        val l = link()
        l.changed(online = false, now = 5_000)
        assertTrue(l.dead(5_000 + grace))
        assertNull(l.holder("Writer", 5_000 + grace))
    }

    @Test
    fun flappingBetweenOfflineAndConnectingKeepsTheFirstMoment() {
        val l = link()
        l.changed(online = false, now = 0)
        l.changed(online = false, now = 40_000)
        l.changed(online = false, now = 59_000)
        assertTrue(l.dead(grace))
    }

    @Test
    fun theLinkComingBackGivesTheComputersStateTheSayAgain() {
        val l = link()
        l.changed(online = false, now = 0)
        assertNull(l.holder("Writer", 2 * grace))
        l.changed(online = true, now = 2 * grace)
        assertEquals("Writer", l.holder("Writer", 2 * grace + 1))
        l.changed(online = false, now = 3 * grace)
        assertFalse(l.dead(3 * grace + 1))
    }

    @Test
    fun noAgentIsNoHolderWhateverTheLink() {
        assertNull(link().holder(null, 0))
    }
}
