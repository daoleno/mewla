package com.daoleno.mewla.band

import android.content.Context
import android.os.Handler
import android.os.Looper
import com.longbridge.nsh.NshView

/**
 * `live.band*`: the switch that sends the two counts to a Xiaomi band (client/band/README.md).
 * `live.bandState` → `{shown, on, problem}`; `live.bandShow`: this phone may have the switch; `live.bandSet {on}` → the problem, "" when it is done.
 */
internal class BandHost(context: Context, nsh: NshView) {
  private val app = context.applicationContext
  private val main = Handler(Looper.getMainLooper())

  init {
    nsh.handle("live.bandState") { _, reply ->
      BandSender.of(app).state { state -> main.post { reply.resolve(mapOf("shown" to state.shown, "on" to state.on, "problem" to state.problem)) } }
    }
    nsh.handle("live.bandShow") { _, reply ->
      BandSender.show(app)
      reply.resolve(null)
    }
    nsh.handle("live.bandSet") { data, reply ->
      val sender = BandSender.of(app)
      if ((data as? Map<*, *>)?.get("on") == true) sender.turnOn { problem -> main.post { reply.resolve(problem) } }
      else sender.turnOff { main.post { reply.resolve("") } }
    }
  }
}
