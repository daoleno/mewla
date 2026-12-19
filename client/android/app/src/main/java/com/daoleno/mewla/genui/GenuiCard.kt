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
 * `mewla.genuiCard` (client/ui/chat/genui/contract.ts): an agent's UI card, a TSX module the computer compiled, run in an
 * NSH engine of its own inside a chat row. The card's VM is not the app's: it gets the limits below, no network, no
 * files, no native components, and of the host's functions only `genui.*`, which this component answers:
 *
 * - `genui.size {height}`: the card's content height; the row takes it (`setSize`).
 * - `genui.send {name, context, label}`: the person pressed something meant for the agent (`send`).
 * - `genui.state {state}`: the card's state to keep (`state`), handed back as `host.params.state` on the next load.
 *
 * Props: `source` (the bundle's JS), `params` (what the card reads at start), `scheme` (`light` / `dark`: the app's, not
 * the system's). Events: `size`, `send`, `state`, `ready {ms}` (creation to the first size), `error {message}`.
 */
class GenuiCard(private val activity: Activity, private val ctx: NshComponentContext) : NshComponent {
  private val frame = Frame(activity)
  private var card: NshView? = null
  private var source: String? = null
  private var params: Map<*, *>? = null
  private var scheme = "light"
  private val made = SystemClock.elapsedRealtime()
  private var sized = false
  private var loaded: String? = null
  private var started = 0L

  override fun view(): View = frame

  override fun setProp(name: String, value: Any?) {
    Log.i(TAG, "prop $name ${(value as? String)?.length ?: value}")
    when (name) {
      "source" -> source = value as? String
      "params" -> params = value as? Map<*, *>
      "scheme" -> {
        scheme = if (value == "dark") "dark" else "light"
        card?.send("genui.scheme", scheme)
      }
    }
    // Props arrive one by one as the element is made: load once the source is known, after the others of this batch.
    frame.post { load() }
  }

  private fun load() {
    val js = source ?: return
    val key = digest(js)
    if (key == loaded) return
    loaded = key
    Log.i(TAG, "load $key attached=${frame.isAttachedToWindow} ${frame.width}x${frame.height}")
    if (card != null) live.decrementAndGet()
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
    view.setStorageDirectory(File(activity.filesDir, "genui-storage"))
    view.setErrorListener { message ->
      Log.w(TAG, "card error: $message")
      ctx.emit("error", mapOf("message" to message))
    }
    view.handle("genui.size") { data, reply ->
      val height = ((data as? Map<*, *>)?.get("height") as? Number)?.toFloat() ?: 0f
      Log.i(TAG, "size $height frame=${frame.width}x${frame.height}")
      ctx.setSize(0f, height)
      if (!sized) {
        sized = true
        val ms = SystemClock.elapsedRealtime() - started
        Log.i(TAG, "first size after ${ms} ms (made ${SystemClock.elapsedRealtime() - made} ms ago)")
        ctx.emit("ready", mapOf("ms" to ms))
      }
      ctx.emit("size", mapOf("height" to height))
      reply.resolve(null)
    }
    view.handle("genui.send") { data, reply -> ctx.emit("send", data); reply.resolve(null) }
    view.handle("genui.state") { data, reply -> ctx.emit("state", data); reply.resolve(null) }
    view.setParams(mapOf("scheme" to scheme, "params" to (params ?: emptyMap<String, Any>())))
    frame.addView(view, FrameLayout.LayoutParams(FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT))
    card = view
    started = SystemClock.elapsedRealtime()
    Log.i(TAG, "loading ${bundle.length()} bytes live=${live.incrementAndGet()}")
    // A frame to lay out in before the card says how tall it is (an engine does not start at 0 height).
    if (!sized) ctx.setSize(0f, PLACEHOLDER)
    if (!view.loadBundleFile(bundle)) ctx.emit("error", mapOf("message" to "the card could not be loaded"))
  }

  override fun destroy() {
    if (card != null) Log.i(TAG, "destroy live=${live.decrementAndGet()}")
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
    val live = java.util.concurrent.atomic.AtomicInteger()
    const val PLACEHOLDER = 300f
    const val MEMORY_MB = 64
    const val LOAD_MS = 5_000
    const val CALL_MS = 1_000
    const val NODES = 20_000
    const val CAPABILITIES = "{\"host\":[\"genui.*\"]}"

    fun digest(text: String): String =
      MessageDigest.getInstance("SHA-256").digest(text.toByteArray()).joinToString("") { "%02x".format(it) }.take(24)
  }
}
