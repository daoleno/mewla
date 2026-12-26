package com.daoleno.mewla.band

import android.content.Context
import android.os.Handler
import android.os.Looper
import com.longbridge.nsh.NshView

/**
 * `band.*`: the switch that sends the two counts to a Xiaomi band (client/band/README.md).
 * `band.state` → `{shown, on, problem}`; `band.show`: this phone may have the switch; `band.set {on}` → the problem, "" when it is done.
 */
internal class BandHost(context: Context, nsh: NshView) {
  private val app = context.applicationContext
  private val main = Handler(Looper.getMainLooper())

  init {
    nsh.handle("band.state") { _, reply ->
      BandSender.of(app).state { state -> main.post { reply.resolve(mapOf("shown" to state.shown, "on" to state.on, "problem" to state.problem)) } }
    }
    nsh.handle("band.show") { _, reply ->
      BandSender.show(app)
      reply.resolve(null)
    }
    nsh.handle("band.set") { data, reply ->
      val sender = BandSender.of(app)
      if ((data as? Map<*, *>)?.get("on") == true) sender.turnOn { problem -> main.post { reply.resolve(problem) } }
      else sender.turnOff { main.post { reply.resolve("") } }
    }
  }
}
