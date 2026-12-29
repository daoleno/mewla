package com.daoleno.mewla.phonedata

/** One of the app's own services, as the system lists it. */
internal data class Running(val service: String, val foreground: Boolean, val started: Boolean, val clients: Int)

/**
 * The pushes being handled just now. Firebase binds its message service at the first push or new token and never lets go
 * of it, so for the rest of the process that service is bound and has nothing to do: it says itself when it has.
 */
internal class Pushes {
    private var service: String? = null
    private var underWay = 0

    fun handling(service: String, push: () -> Unit) {
        synchronized(this) {
            this.service = service
            underWay++
        }
        try {
            push()
        } finally {
            synchronized(this) { underWay-- }
        }
    }

    /** Whether a push is being handled, or one of [services] is at work. */
    @Synchronized fun atWork(services: List<Running>): Boolean =
        underWay > 0 || services.any { it.foreground || it.started || (it.clients > 0 && it.service != service) }
}
