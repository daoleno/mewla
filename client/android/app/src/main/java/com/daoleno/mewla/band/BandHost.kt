package com.daoleno.mewla.band

import android.content.Context
import android.os.Handler
import android.os.Looper
import com.longbridge.nsh.NshView

/**
 * `live.band*`: the extension that sends the two counts to a Xiaomi band (client/band/README.md).
 * `live.bandState` → `{there, added, on, problem, sentAt}`; `live.bandSet {on}` adds it too → the problem, "" when it is done; `live.bandRemove`.
 */
internal class BandHost(context: Context, nsh: NshView) {
  private val app = context.applicationContext
  private val main = Handler(Looper.getMainLooper())

  init {
    nsh.handle("live.bandState") { _, reply ->
      val state = BandSender.state(app)
      reply.resolve(mapOf("there" to state.there, "added" to state.added, "on" to state.on, "problem" to state.problem, "sentAt" to state.sentAt))
    }
    nsh.handle("live.bandSet") { data, reply ->
      val sender = BandSender.of(app)
      if ((data as? Map<*, *>)?.get("on") == true) sender.turnOn { problem -> main.post { reply.resolve(problem) } }
      else sender.turnOff { main.post { reply.resolve("") } }
    }
    nsh.handle("live.bandRemove") { _, reply -> BandSender.of(app).remove { main.post { reply.resolve(null) } } }
  }
}
