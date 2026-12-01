package com.daoleno.mewla.phone

/**
 * How long the link to the computer has been down. An agent acts on the phone only through that link, so once it
 * has stayed down for [graceMs] the agent holds nothing: the floating window closes and the app no longer shows
 * it as on the phone. A short blip (a restart of the computer's daemon, a Wi-Fi change) is shorter than the grace and
 * changes nothing; when the link is back the computer's own state decides again (a request or a release).
 */
internal class DeadLink(private val graceMs: Long) {
    @Volatile private var since: Long? = null

    /** The link's state changed; [now] is a monotonic clock in ms. Only the first moment of a stretch down counts. */
    fun changed(online: Boolean, now: Long) {
        if (online) since = null else if (since == null) since = now
    }

    /** Whether the link has been down for the whole grace. */
    fun dead(now: Long): Boolean = since?.let { now - it >= graceMs } == true

    /** The agent that holds the phone as far as the app is concerned: none once the link is dead. */
    fun holder(agent: String?, now: Long): String? = agent?.takeUnless { dead(now) }

    companion object {
        /** Longer than a daemon restart or a network change, short enough that a forgotten window does not outlive a lunch break. */
        const val GRACE_MS = 60_000L
    }
}
