package com.daoleno.mewla.phonedata

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.currentCoroutineContext
import kotlin.coroutines.AbstractCoroutineContextElement
import kotlin.coroutines.CoroutineContext

/** What a computer's request stands on: its line, its kind and its computer. Once one of them is gone, nobody waits for the answer. */
internal class Asked(val stands: () -> Boolean) : AbstractCoroutineContextElement(Asked) {
    companion object Key : CoroutineContext.Key<Asked>
}

/**
 * What the person is asked for an agent: one question at a time, so that no tap meant for one answers another, and gone
 * from the screen as soon as nobody waits for it. A yes counts only while what it was asked for still stands.
 */
internal object Questions {
    private class Open(val stands: () -> Boolean) {
        var question: Deferred<*>? = null
        var closed = false
    }

    private var open: Open? = null

    suspend fun <T> ask(show: suspend () -> T): T {
        val mine = Open(currentCoroutineContext()[Asked]?.stands ?: { true })
        synchronized(this) {
            if (open != null) throw Refused(Refused.FAILED, "The phone is asking the person something else and shows one question at a time. Nothing was done. Call again once that one is answered.")
            open = mine
        }
        try {
            val answer = coroutineScope {
                val question = async(start = CoroutineStart.LAZY) { show() }
                synchronized(Questions) { mine.question = question }
                if (!mine.stands()) question.cancel()
                question.await()
            }
            // Closed also when it stands again: a new line to the same computer does not wait for what the old one asked.
            if (synchronized(this) { mine.closed } || !mine.stands()) throw Refused(Refused.NOT_CONNECTED)
            return answer
        } catch (e: CancellationException) {
            // Closed by [recheck]; anything else (its time is over) goes on up.
            if (synchronized(this) { mine.closed } || !mine.stands()) throw Refused(Refused.NOT_CONNECTED)
            throw e
        } finally {
            synchronized(this) { open = null }
        }
    }

    /** A line, a kind or the computer changed: a question that lost its own goes. */
    fun recheck() {
        val now = synchronized(this) { open } ?: return
        if (now.stands()) return
        synchronized(this) {
            now.closed = true
            now.question
        }?.cancel()
    }
}
