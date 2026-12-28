package com.daoleno.mewla.phonedata

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.async
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.coroutines.yield
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class QuestionsTest {
    private suspend fun refusal(work: suspend () -> Unit): Refused? = try { work(); null } catch (e: Refused) { e }

    @Test fun twoAtOnceShowOneAndTheOtherIsToldSo() = runBlocking {
        val yes = CompletableDeferred<Boolean>()
        var shown = 0
        val first = async { Questions.ask { shown++; yes.await() } }
        yield()
        val second = refusal { Questions.ask { shown++; true } }
        assertEquals(Refused.FAILED, second?.code)
        assertTrue(second!!.message!!.contains("Nothing was done"))
        yes.complete(true)
        assertTrue(first.await())
        assertEquals(1, shown)
        // Answered, the next one has its turn.
        assertTrue(Questions.ask { true })
    }

    @Test fun aQuestionGoesWithWhatItWasAskedFor() = runBlocking {
        var stands = true
        var gone = false
        val asked = async {
            refusal { withContext(Asked { stands }) { Questions.ask { try { CompletableDeferred<Boolean>().await() } finally { gone = true } } } }
        }
        yield()
        Questions.recheck()
        yield()
        assertTrue("still asked while it stands", !gone)
        stands = false
        Questions.recheck()
        assertEquals(Refused.NOT_CONNECTED, asked.await()?.code)
        assertTrue(gone)
        assertTrue(Questions.ask { true })
    }

    @Test fun aYesForSomethingThatWentMeanwhileIsNone() = runBlocking {
        var stands = true
        val late = refusal { withContext(Asked { stands }) { Questions.ask { stands = false; true } } }
        assertEquals(Refused.NOT_CONNECTED, late?.code)
        var shown = false
        assertEquals(Refused.NOT_CONNECTED, refusal { withContext(Asked { false }) { Questions.ask { shown = true } } }?.code)
        assertTrue(!shown)
    }

    @Test fun aQuestionWhoseTimeIsOverLeavesRoomForTheNext() = runBlocking {
        assertNull(withTimeoutOrNull(20) { Questions.ask { CompletableDeferred<Boolean>().await() } })
        assertTrue(Questions.ask { true })
    }
}
