package com.daoleno.mewla.phonedata

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/** When a disconnected kind's permission may go back to Android: that ends the app, so never in the middle of something. */
class PushesTest {
    private val firebase = "com.example.Messages"
    private val bound = Running(firebase, foreground = false, started = false, clients = 1)

    @Test fun firebasesServiceStaysBoundAfterAPushAndIsNotAtWork() {
        val pushes = Pushes()
        assertFalse(pushes.atWork(emptyList()))
        pushes.handling(firebase) { assertTrue(pushes.atWork(listOf(bound))) }
        assertFalse(pushes.atWork(listOf(bound)))
        runCatching { pushes.handling(firebase) { error("a push that failed") } }
        assertFalse(pushes.atWork(listOf(bound)))
    }

    @Test fun everyOtherServiceInUseIsAtWork() {
        val pushes = Pushes().apply { handling(firebase) {} }
        assertTrue(pushes.atWork(listOf(bound.copy(service = "com.example.PhoneUse"))))
        assertTrue(pushes.atWork(listOf(bound.copy(foreground = true))))
        assertTrue(pushes.atWork(listOf(bound.copy(clients = 0, started = true))))
        assertFalse(pushes.atWork(listOf(bound.copy(service = "com.example.PhoneUse", clients = 0))))
    }
}
