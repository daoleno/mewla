package com.daoleno.mewla.band

import com.daoleno.mewla.band.BandRules.AGAIN
import com.daoleno.mewla.band.BandRules.MINUTE
import com.daoleno.mewla.band.BandRules.NOTHING
import com.daoleno.mewla.band.BandRules.OPEN
import com.daoleno.mewla.band.BandRules.SEND
import com.daoleno.mewla.band.BandRules.Sent
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class BandRulesTest {
  private val now = 1_798_000_000_000L
  private fun decide(needs: Int, running: Int, sent: Sent = Sent(), heard: Long = 0, tried: Long = sent.at) = BandRules.decide(now, needs, running, now - heard, sent, tried)

  @Test fun aChangeGoesAtOnce() {
    assertEquals(SEND, decide(1, 0))
    assertEquals(SEND, decide(0, 3))
    assertEquals(SEND, decide(2, 3, Sent(1, 3, now - 2 * MINUTE)))
    assertEquals(SEND, decide(1, 4, Sent(1, 3, now - 2 * MINUTE)))
    assertEquals(SEND, decide(0, 0, Sent(1, 0, now - 2 * MINUTE)))
  }

  @Test fun neverTwiceWithinAMinuteAndTheLastWaitsForIt() {
    assertEquals(40_000L, decide(2, 0, Sent(1, 0, now - 20_000)))
    // An attempt that failed counts too: the band's app came to the front all the same.
    assertEquals(50_000L, decide(2, 0, Sent(), tried = now - 10_000))
    // The clock was set back: no wait without end.
    assertEquals(SEND, decide(2, 0, Sent(), tried = now + 10 * MINUTE))
  }

  @Test fun unchangedCountsAreSaidAgainOnlyToStayTrue() {
    assertEquals(NOTHING, decide(1, 2, Sent(1, 2, now - 14 * MINUTE)))
    assertEquals(SEND, decide(1, 2, Sent(1, 2, now - AGAIN)))
    assertEquals(NOTHING, decide(0, 0, Sent(0, 0, now - AGAIN)))
    // The band has let go of them by itself.
    assertEquals(NOTHING, decide(0, 0, Sent(3, 0, now - OPEN)))
    assertEquals(SEND, decide(3, 0, Sent(3, 0, now - OPEN)))
  }

  @Test fun countsNobodyVouchesForDoNotGo() {
    assertEquals(SEND, decide(1, 0, heard = 14 * MINUTE)) // a waiting change that Android woke late
    assertEquals(NOTHING, decide(1, 0, heard = 16 * MINUTE))
    assertEquals(NOTHING, decide(1, 0, heard = -2 * MINUTE))
  }

  @Test fun quiet() {
    fun why(mayDisturb: Boolean = true, asleep: Boolean = false, worn: Boolean = true, everAsleep: Boolean = true, everWorn: Boolean = true, hour: Int = 12) =
      BandRules.quiet(mayDisturb, asleep, worn, everAsleep, everWorn, hour)
    assertNull(why())
    assertEquals("do not disturb", why(mayDisturb = false))
    assertEquals("asleep", why(asleep = true))
    assertEquals("not worn", why(worn = false))
    assertNull(why(worn = false, everWorn = false))
    assertEquals("night", why(everAsleep = false, hour = 3))
    assertNull(why(hour = 3))
  }
}
