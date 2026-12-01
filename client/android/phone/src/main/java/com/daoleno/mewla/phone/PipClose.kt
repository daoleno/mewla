package com.daoleno.mewla.phone

/** When the floating window goes away by itself. */
internal object PipClose {
    /** How long after the agent lets go the window is checked: a queued agent that takes the phone next keeps it. */
    const val GRACE_MS = 3_000L

    /** The window is floating and no agent holds the phone: close it. The app in front, or an agent on the phone, leaves it be. */
    fun due(floating: Boolean, held: Boolean): Boolean = floating && !held
}
