package com.daoleno.mewla.genui

import android.annotation.SuppressLint
import android.app.Activity
import android.content.Context
import android.graphics.Color
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.util.Log
import android.view.MotionEvent
import android.view.View
import android.view.ViewGroup
import android.view.WindowInsets
import android.webkit.PermissionRequest
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.FrameLayout
import com.longbridge.nsh.NshComponent
import com.longbridge.nsh.NshComponentContext
import com.longbridge.nsh.NshView
import java.io.ByteArrayInputStream
import java.io.File
import java.security.MessageDigest

/**
 * `mewla.genuiCard` (client/ui/chat/genui/contract.ts): an agent's UI card, a TSX module or an answer the computer built
 * (daemon/genui), run in an NSH engine of its own inside a chat row. The card's VM is not the app's: it gets the limits
 * below, no network, no files, no native components, and of the host's functions only `genui.*`, which this answers:
 *
 * - `genui.size {height}`: the card's content height; the row takes it (`setSize`).
 * - `genui.send {label, context}`: the person pressed something meant for the agent (`send`).
 * - `genui.state {state}`: the card's state to keep (`state`), handed back in `host.params` on the next load, and to the
 *   next version of a card still being written.
 * - `genui.image {query}`: the card wants a picture for its words (`image`); the app sends pictures as `genui.images`.
 * - `genui.html {id, html, x, y, width, height}`: an `<Html>` part, drawn here in a web view of its own (`HtmlPart`).
 * - `genui.error {message}`: what the card's error boundary caught; what nothing caught stops the VM and comes from the
 *   error listener. Both are `error`.
 *
 * A new `source` is a newer version of the card (an answer still being written): it loads in an engine behind the one
 * shown, starts from the state the person left, and takes its place once it has laid out, never while a finger is on
 * the card. A row drawn again (the same `slot`) takes its card's engine as the last row left it (`parked`).
 */
class GenuiCard(private val activity: Activity, private val ctx: NshComponentContext) : NshComponent {
  private val frame = Frame(activity)
  private var shown: Engine? = null
  private var next: Engine? = null
  private var source: String? = null
  private var params: Map<*, *>? = null
  private var pictures: Any? = null
  private var htmlPage: String = ""
  private var slot = ""
  private var scheme = "light"
  private var sized = false
  private var loadPending = false
  private var started = 0L

  /** The card's state as its engines last told it: a new version starts from it. */
  private var kept: Map<*, *> = emptyMap<String, Any>()
  private val parts = HashMap<String, HtmlPart>()

  override fun view(): View = frame

  override fun setProp(name: String, value: Any?) {
    when (name) {
      "source" -> source = value as? String
      "params" -> params = value as? Map<*, *>
      "slot" -> slot = value as? String ?: ""
      "htmlPage" -> {
        htmlPage = value as? String ?: ""
        parts.values.forEach { it.page(htmlPage) }
        return
      }
      "pictures" -> {
        pictures = value
        engines().forEach { it.view.send("genui.images", value) }
        return
      }
      "scheme" -> {
        scheme = if (value == "dark") "dark" else "light"
        engines().forEach { it.view.send("genui.scheme", scheme) }
        return
      }
      "answered" -> {
        engines().forEach { it.view.send("genui.answered", value) }
        return
      }
      else -> return
    }
    // Props arrive one by one as the element is made: load once the source is known, after the others of this batch.
    if (!loadPending) {
      loadPending = true
      frame.post {
        loadPending = false
        load()
      }
    }
  }

  private fun engines() = listOfNotNull(shown, next)

  private fun load() {
    val js = source ?: return
    val key = digest(js)
    if (shown == null && slot.isNotEmpty()) adopt()
    if (key == shown?.key || key == next?.key) return
    next?.let { drop(it) }
    val engine = start(js, key)
    if (shown == null) {
      shown = engine
      started = SystemClock.elapsedRealtime()
      // A frame to lay out in before the card says how tall it is: an engine does not start at no height.
      if (!sized) ctx.setSize(0f, PLACEHOLDER)
    } else {
      // Behind the one shown, unseen, until it has laid out.
      engine.view.alpha = 0f
      next = engine
    }
  }

  private fun start(js: String, key: String): Engine {
    val dir = File(activity.cacheDir, "genui/$key").apply { mkdirs() }
    val bundle = File(dir, "bundle.js")
    if (!bundle.exists()) bundle.writeText(js)
    // What the card may declare: the host's genui.* functions and nothing else; the grant below says the same.
    File(dir, "capabilities.json").writeText(CAPABILITIES)
    val engine = Engine(key, NshView(activity), this)
    engine.from = kept
    // The state the person left: what the app knew when it gave this version, and what the engines told since.
    val given = (params?.get("state") as? Map<*, *>) ?: emptyMap<String, Any>()
    val state = HashMap<Any?, Any?>(given).apply { putAll(kept) }
    val input = HashMap<Any?, Any?>(params ?: emptyMap<String, Any>()).apply {
      put("state", state)
      if (pictures != null) put("images", pictures)
    }
    engine.view.setParams(mapOf("scheme" to scheme, "params" to input))
    frame.addView(engine.view, 0, FrameLayout.LayoutParams(FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT))
    if (!engine.view.loadBundleFile(bundle)) ctx.emit("error", mapOf("message" to "the card could not be loaded"))
    return engine
  }

  // What an engine tells the card that holds it now.

  private fun sized(engine: Engine, height: Float) {
    engine.height = height
    engine.laidOut = true
    if (engine === shown) shownSize(height) else if (engine === next) swapSoon()
  }

  private fun stateOf(engine: Engine, data: Any?) {
    val state = (data as? Map<*, *>)?.get("state") as? Map<*, *> ?: return
    // Only the version shown speaks for the person: one loading behind it starts from this.
    if (engine !== shown) return
    kept = state
    ctx.emit("state", data)
  }

  private fun said(engine: Engine, event: String, data: Any?) {
    if (engine === shown) ctx.emit(event, data)
  }

  private fun htmlOf(engine: Engine, data: Any?) {
    if (engine === shown) html(data as? Map<*, *>)
  }

  private fun shownSize(height: Float) {
    ctx.setSize(0f, height)
    if (!sized) {
      sized = true
      ctx.emit("ready", mapOf("ms" to (SystemClock.elapsedRealtime() - started)))
    }
    ctx.emit("size", mapOf("height" to height))
  }

  private val swap = Runnable { swapNow() }

  private fun swapSoon() {
    main.removeCallbacks(swap)
    if (!frame.touching) main.post(swap) // else when the finger lifts (Frame)
  }

  private fun swapNow() {
    val incoming = next ?: return
    if (!incoming.laidOut || frame.touching) return
    if (!incoming.again && incoming.from != kept) {
      // The person moved the card after this version started (a drag the swap waited for): it starts again from that,
      // once (a card whose own timer moves its state would otherwise start every version again and never show one).
      next = null
      drop(incoming)
      load()
      next?.again = true
      return
    }
    val outgoing = shown
    next = null
    shown = incoming
    incoming.view.alpha = 1f
    shownSize(incoming.height)
    outgoing?.let { drop(it) }
  }

  private fun drop(engine: Engine) {
    frame.removeView(engine.view)
    engine.view.destroy()
  }

  /** An `<Html>` part's place and HTML: a web view of its own over it (made, moved or given new HTML). */
  private fun html(data: Map<*, *>?) {
    data ?: return
    val id = data["id"] as? String ?: return
    val density = activity.resources.displayMetrics.density
    fun px(key: String) = (((data[key] as? Number)?.toFloat() ?: 0f) * density).toInt()
    val part = parts.getOrPut(id) { HtmlPart(activity).also { frame.addView(it.web) } }
    part.web.layoutParams = FrameLayout.LayoutParams(px("width"), px("height")).apply {
      leftMargin = px("x")
      topMargin = px("y")
    }
    part.page(htmlPage)
    part.html(data["html"] as? String ?: "")
  }

  /** A row drawn again takes its card's engine (and HTML parts) as the last row left it. */
  private fun adopt() {
    val found = parked.remove(slot) ?: return
    if (SystemClock.elapsedRealtime() - found.at > PARK_MS) {
      found.dispose()
      return
    }
    kept = found.kept
    sized = true
    val engine = found.engine
    engine.owner = this
    (engine.view.parent as? ViewGroup)?.removeView(engine.view)
    frame.addView(engine.view, 0, FrameLayout.LayoutParams(FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT))
    shown = engine
    for ((id, part) in found.parts) {
      (part.web.parent as? ViewGroup)?.removeView(part.web)
      frame.addView(part.web, part.web.layoutParams)
      parts[id] = part
    }
    if (engine.height > 0) shownSize(engine.height)
  }

  override fun destroy() {
    main.removeCallbacks(swap)
    next?.let { drop(it) }
    next = null
    val engine = shown
    shown = null
    if (engine != null && slot.isNotEmpty()) {
      // The row may be drawn again in a moment (a reply's text grew): its card waits for it a little while.
      frame.removeView(engine.view)
      parts.values.forEach { frame.removeView(it.web) }
      val keep = Parked(engine, HashMap(parts), kept, SystemClock.elapsedRealtime())
      parts.clear()
      parked.put(slot, keep)?.dispose()
      val key = slot
      main.postDelayed({ if (parked[key] === keep) parked.remove(key)?.dispose() }, PARK_MS + 100)
      return
    }
    engine?.view?.destroy()
    parts.values.forEach { it.web.destroy() }
    parts.clear()
  }

  /** The card's frame: the card sits inside a chat row, so the window's bars and cutout are not its safe area. It
   * also knows when a finger is on the card: a new version waits for it to lift. */
  private inner class Frame(context: Context) : FrameLayout(context) {
    var touching = false

    override fun dispatchApplyWindowInsets(insets: WindowInsets): WindowInsets {
      super.dispatchApplyWindowInsets(WindowInsets.Builder().build())
      return insets
    }

    override fun dispatchTouchEvent(event: MotionEvent): Boolean {
      when (event.actionMasked) {
        MotionEvent.ACTION_DOWN -> touching = true
        MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL -> {
          touching = false
          main.postDelayed(swap, SWAP_AFTER_TOUCH_MS)
        }
      }
      return super.dispatchTouchEvent(event)
    }
  }

  /**
   * An engine of a card: its view and the digest of the bundle it runs. Its handlers answer whichever card holds it
   * now (`owner`): a row drawn again takes the engine over without loading it anew.
   */
  private class Engine(val key: String, val view: NshView, var owner: GenuiCard) {
    var height = 0f
    var laidOut = false
    /** The card's state this engine started from, and whether it is a version started again for a newer one. */
    var from: Map<*, *> = emptyMap<String, Any>()
    var again = false

    init {
      view.setLimits(MEMORY_MB, 0, LOAD_MS, CALL_MS, NODES)
      view.setGrantedCapabilities(CAPABILITIES)
      view.setErrorListener { message ->
        Log.w(TAG, "card stopped: $message")
        owner.ctx.emit("error", mapOf("message" to message))
      }
      view.handle("genui.size") { data, reply ->
        owner.sized(this, ((data as? Map<*, *>)?.get("height") as? Number)?.toFloat() ?: 0f)
        reply.resolve(null)
      }
      view.handle("genui.send") { data, reply -> owner.said(this, "send", data); reply.resolve(null) }
      view.handle("genui.state") { data, reply -> owner.stateOf(this, data); reply.resolve(null) }
      view.handle("genui.image") { data, reply -> owner.ctx.emit("image", data); reply.resolve(null) }
      view.handle("genui.html") { data, reply -> owner.htmlOf(this, data); reply.resolve(null) }
      view.handle("genui.error") { data, reply ->
        owner.said(this, "error", mapOf("message" to ((data as? Map<*, *>)?.get("message") as? String ?: "the card failed")))
        reply.resolve(null)
      }
    }
  }

  /** A card's engine and HTML parts while no row shows it. */
  private class Parked(val engine: Engine, val parts: Map<String, HtmlPart>, val kept: Map<*, *>, val at: Long) {
    fun dispose() {
      engine.view.destroy()
      parts.values.forEach { it.web.destroy() }
    }
  }

  private companion object {
    const val TAG = "MewlaGenui"
    const val PLACEHOLDER = 120f
    const val MEMORY_MB = 64
    const val LOAD_MS = 5_000
    const val CALL_MS = 1_000
    const val NODES = 20_000
    const val PARK_MS = 3_000L
    const val SWAP_AFTER_TOUCH_MS = 150L
    const val CAPABILITIES = "{\"host\":[\"genui.*\"]}"
    val parked = HashMap<String, Parked>()
    val main = Handler(Looper.getMainLooper())

    fun digest(text: String): String =
      MessageDigest.getInstance("SHA-256").digest(text.toByteArray()).joinToString("") { "%02x".format(it) }.take(24)
  }
}

/**
 * A card's `<Html>` part: a web view of its own showing the app's page (core/genui/htmlPage.ts) with the agent's HTML
 * in its sandboxed frame. Its own walls: no network loads (every request answered empty here), no navigation, no file
 * or content access, no storage, no windows, no permissions, and nothing of the app's reachable from it (no JS bridge).
 */
@SuppressLint("SetJavaScriptEnabled")
private class HtmlPart(context: Context) {
  val web = WebView(context)
  private var page = ""
  private var html: String? = null

  init {
    web.setBackgroundColor(Color.TRANSPARENT)
    web.isVerticalScrollBarEnabled = false
    web.settings.apply {
      javaScriptEnabled = true
      blockNetworkLoads = true
      blockNetworkImage = true
      allowFileAccess = false
      allowContentAccess = false
      domStorageEnabled = false
      databaseEnabled = false
      setGeolocationEnabled(false)
      javaScriptCanOpenWindowsAutomatically = false
      setSupportMultipleWindows(false)
      mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
      cacheMode = WebSettings.LOAD_NO_CACHE
      mediaPlaybackRequiresUserGesture = true
    }
    web.webViewClient = object : WebViewClient() {
      // Nothing leaves: a request for anything but the page's own data is answered empty, here.
      override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse? {
        val scheme = request.url.scheme ?: ""
        if (scheme == "data" || scheme == "about" || scheme == "blob") return null
        Log.w("MewlaGenui", "html part request refused: $scheme")
        return WebResourceResponse("text/plain", "utf-8", 403, "Blocked", emptyMap(), ByteArrayInputStream(ByteArray(0)))
      }

      // It never goes anywhere: no link, form, location change or refresh is followed.
      override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean = true
    }
    web.webChromeClient = object : WebChromeClient() {
      override fun onPermissionRequest(request: PermissionRequest) = request.deny()
    }
  }

  fun page(template: String) {
    if (template == page) return
    page = template
    html?.let { load(it) }
  }

  fun html(text: String) {
    if (text == html) return
    html = text
    load(text)
  }

  private fun load(text: String) {
    if (page.isEmpty()) return
    val escaped = text.replace("&", "&amp;").replace("\"", "&quot;")
    web.loadDataWithBaseURL(null, page.replace(MARK, escaped), "text/html", "utf-8", null)
  }

  private companion object {
    const val MARK = "<!--mewla-card-html-->"
  }
}
