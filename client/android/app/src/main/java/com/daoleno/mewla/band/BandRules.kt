package com.daoleno.mewla.band

/** When the counts go to the band. */
internal object BandRules {
  const val MINUTE = 60_000L

  /** Every send brings the band's app to the front for a moment: never two within a minute. */
  const val APART = MINUTE

  /** A face takes the band's numbers for true this long after they came. */
  const val OPEN = 30 * MINUTE

  /** Unchanged counts go again from here on, to stay true: the computer says them again after 13 quiet minutes (live_refresh). */
  const val AGAIN = 15 * MINUTE

  /** Heard from the computer longer ago, they are not known to hold (it would have said them again), and never go out. */
  const val NEWS = 15 * MINUTE

  const val SEND = 0L
  const val NOTHING = -1L

  /** What the band last took, and when; `at` 0: never. */
  data class Sent(val needsYou: Int = 0, val inProgress: Int = 0, val at: Long = 0L)

  /** [SEND], [NOTHING], or how many ms to wait. `tried`: when the last attempt began. */
  fun decide(now: Long, needsYou: Int, inProgress: Int, asOf: Long, sent: Sent, tried: Long): Long {
    if (now - asOf > NEWS || asOf - now > MINUTE) return NOTHING
    val since = now - sent.at
    val open = sent.at > 0 && since in 0 until OPEN
    val shown = if (open) sent.needsYou to sent.inProgress else 0 to 0
    val changed = needsYou to inProgress != shown
    val again = needsYou + inProgress > 0 && open && since >= AGAIN
    if (!changed && !again) return NOTHING
    val apart = now - tried
    return if (apart in 0 until APART) APART - apart else SEND
  }

  /**
   * Why the band is left alone now, or null. It says false both for "no" and for "I can't tell", so "not worn" counts only once it has said
   * "worn", and until it has said "asleep" once the hours 0 to 7 stand in.
   */
  fun quiet(mayDisturb: Boolean, asleep: Boolean, worn: Boolean, everAsleep: Boolean, everWorn: Boolean, hour: Int): String? = when {
    !mayDisturb -> "do not disturb"
    asleep -> "asleep"
    !everAsleep && hour < 7 -> "night"
    everWorn && !worn -> "not worn"
    else -> null
  }
}
