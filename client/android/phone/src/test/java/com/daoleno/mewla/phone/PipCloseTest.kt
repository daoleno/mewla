package com.daoleno.mewla.phone

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class PipCloseTest {
    @Test
    fun aFloatingWindowWithNobodyOnThePhoneCloses() {
        assertTrue(PipClose.due(floating = true, held = false))
    }

    @Test
    fun theAppFullScreenIsLeftAlone() {
        assertFalse(PipClose.due(floating = false, held = false))
    }

    @Test
    fun anAgentStillOnThePhoneKeepsTheWindow() {
        assertFalse(PipClose.due(floating = true, held = true))
        assertFalse(PipClose.due(floating = false, held = true))
    }
}
