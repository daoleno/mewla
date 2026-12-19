package com.daoleno.mewla.genui

import android.app.Activity
import android.content.Context
import android.os.SystemClock
import android.util.Log
import android.view.View
import android.view.WindowInsets
import android.widget.FrameLayout
import com.longbridge.nsh.NshComponent
import com.longbridge.nsh.NshComponentContext
import com.longbridge.nsh.NshView
import java.io.File
import java.security.MessageDigest

/**
 * `mewla.genuiCard` (client/ui/chat/genui/contract.ts): an agent's UI card, a TSX module the computer built
 * (daemon/genui), run in an NSH engine of its own inside a chat row. The card's VM is not the app's: it gets the limits
 * below, no network, no files, no native components, and of the host's functions only `genui.*`, which this answers:
 *
 * - `genui.size {height}`: the card's content height; the row takes it (`setSize`).
 * - `genui.send {label, context}`: the person pressed something meant for the agent (`send`).
 * - `genui.state {state}`: the card's state to keep (`state`), handed back in `host.params` on the next load.
 * - `genui.error {message}`: what the card's error boundary caught; what nothing caught stops the VM and comes from the
 *   error listener. Both are `error`.
 *
 * Props: `scheme` (`light` / `dark`: the app's, not the system's), `params` (`{state, answered}`, read at load),
 * `answered` (sent on as `genui.answered`) and `source` (the bundle's JS). Events: `size`, `send`, `state`, `error`,
 * `ready {ms}` (load to the first size).
 */
class GenuiCard(private val activity: Activity, private val ctx: NshComponentContext) : NshComponent {
  private val frame = Frame(activity)
  private var card: NshView? = null
  private var source: String? = null
  private var params: Map<*, *>? = null
  private var scheme = "light"
  private var sized = false
  private var loaded: String? = null
  private var started = 0L

  override fun view(): View = frame

  override fun setProp(name: String, value: Any?) {
    when (name) {
      "source" -> source = value as? String
      "params" -> params = value as? Map<*, *>
      "scheme" -> {
        scheme = if (value == "dark") "dark" else "light"
        card?.send("genui.scheme", scheme)
        return
      }
      "answered" -> {
        card?.send("genui.answered", value)
        return
      }
      else -> return
    }
    // Props arrive one by one as the element is made: load once the source is known, after the others of this batch.
    frame.post { load() }
  }

  private fun load() {
    val js = source ?: return
    val key = digest(js)
    if (key == loaded) return
    loaded = key
    card?.destroy()
    frame.removeAllViews()
    val dir = File(activity.cacheDir, "genui/$key").apply { mkdirs() }
    val bundle = File(dir, "bundle.js")
    if (!bundle.exists()) bundle.writeText(js)
    // What the card may declare: the host's genui.* functions and nothing else; the grant below says the same.
    File(dir, "capabilities.json").writeText(CAPABILITIES)
    val view = NshView(activity)
    view.setLimits(MEMORY_MB, 0, LOAD_MS, CALL_MS, NODES)
    view.setGrantedCapabilities(CAPABILITIES)
    view.setErrorListener { message ->
      Log.w(TAG, "card stopped: $message")
      ctx.emit("error", mapOf("message" to message))
    }
    view.handle("genui.size") { data, reply ->
      val height = ((data as? Map<*, *>)?.get("height") as? Number)?.toFloat() ?: 0f
      ctx.setSize(0f, height)
      if (!sized) {
        sized = true
        ctx.emit("ready", mapOf("ms" to (SystemClock.elapsedRealtime() - started)))
      }
      ctx.emit("size", mapOf("height" to height))
      reply.resolve(null)
    }
    view.handle("genui.send") { data, reply -> ctx.emit("send", data); reply.resolve(null) }
    view.handle("genui.state") { data, reply -> ctx.emit("state", data); reply.resolve(null) }
    view.handle("genui.error") { data, reply ->
      ctx.emit("error", mapOf("message" to ((data as? Map<*, *>)?.get("message") as? String ?: "the card failed")))
      reply.resolve(null)
    }
    view.setParams(mapOf("scheme" to scheme, "params" to (params ?: emptyMap<String, Any>())))
    frame.addView(view, FrameLayout.LayoutParams(FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT))
    card = view
    started = SystemClock.elapsedRealtime()
    // A frame to lay out in before the card says how tall it is: an engine does not start at no height.
    if (!sized) ctx.setSize(0f, PLACEHOLDER)
    if (!view.loadBundleFile(bundle)) ctx.emit("error", mapOf("message" to "the card could not be loaded"))
  }

  override fun destroy() {
    card?.destroy()
    card = null
  }

  /** The card's frame: the card sits inside a chat row, so the window's bars and cutout are not its safe area. */
  private class Frame(context: Context) : FrameLayout(context) {
    override fun dispatchApplyWindowInsets(insets: WindowInsets): WindowInsets {
      super.dispatchApplyWindowInsets(WindowInsets.Builder().build())
      return insets
    }
  }

  private companion object {
    const val TAG = "MewlaGenui"
    const val PLACEHOLDER = 120f
    const val MEMORY_MB = 64
    const val LOAD_MS = 5_000
    const val CALL_MS = 1_000
    const val NODES = 20_000
    const val CAPABILITIES = "{\"host\":[\"genui.*\"]}"

    fun digest(text: String): String =
      MessageDigest.getInstance("SHA-256").digest(text.toByteArray()).joinToString("") { "%02x".format(it) }.take(24)
  }
}
