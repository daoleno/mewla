package com.daoleno.mewla

import android.content.Intent
import android.os.Bundle
import android.provider.Settings
import android.util.Log
import androidx.activity.ComponentActivity
import androidx.core.view.WindowCompat
import com.daoleno.mewla.live.LiveHost
import com.daoleno.mewla.push.PushHost
import com.daoleno.mewla.terminal.TerminalComponent
import com.longbridge.nsh.NshHostReply
import com.longbridge.nsh.NshView

/**
 * The whole app is client/ui on NSH; this host gives it what only the platform has:
 * the secure store, the camera reader, the links the system opens and, in a debug
 * build, hot reload from `nsh dev`.
 */
class MainActivity : ComponentActivity() {
  private lateinit var nsh: NshView
  private val secure by lazy { SecureStore(this) }
  private val secureCalls = java.util.concurrent.Executors.newSingleThreadExecutor { task -> Thread(task, "secure-store").apply { isDaemon = true } }
  private val mainHandler = android.os.Handler(android.os.Looper.getMainLooper())
  private lateinit var push: PushHost
  private lateinit var channelHosts: ChannelHosts
  private lateinit var shareIn: com.daoleno.mewla.share.ShareIn
  private lateinit var google: GoogleSignInHost
  private lateinit var watchdog: JsWatchdog
  private lateinit var network: com.daoleno.mewla.link.NetworkWatch

  override fun onCreate(state: Bundle?) {
    super.onCreate(state)
    nsh = TextActionsView(this)
    val params = buildMap<String, Any> {
      put("deviceName", deviceName())
      put("googleLoopback", true)
      OtaLaunch.earlyFeed(this@MainActivity)?.let { put("earlyFeed", it) }
    }
    val launch = OtaLaunch(this, nsh, params)
    nsh.setErrorListener { Log.e(TAG, it); CrashLog.js(this, it); launch.onAppError() }
    CrashLog.register(this, nsh)
    watchdog = JsWatchdog(this, nsh)
    ScanHost(this, nsh)
    google = GoogleSignInHost(this, nsh)
    com.daoleno.mewla.link.LinkTransportHost(nsh)
    network = com.daoleno.mewla.link.NetworkWatch(this, nsh).also { it.start() }
    nsh.registerComponent("mewla.qrScanner") { events -> QrScanner(this, events) }
    nsh.registerComponent("mewla.terminal") { events -> TerminalComponent(this, events) }
    nsh.registerComponent("mewla.genuiCard") { events -> com.daoleno.mewla.genui.GenuiCard(this, events) }
    // Off the main thread: NSH delivers host calls there, and a Keystore decrypt behind a busy or just-thawed main
    // thread held a reconnect for the host call's 30 s limit (owner 12-11 19:53, `secure.get timed out`).
    nsh.handle("secure.get") { data, reply -> offMain(reply) { secure.get(key(data)) } }
    nsh.handle("secure.set") { data, reply -> offMain(reply) { secure.set(key(data), field(data, "value")); null } }
    nsh.handle("secure.remove") { data, reply -> offMain(reply) { secure.remove(key(data)); null } }
    // The navigation bar's buttons for the app's appearance (App.tsx); the theme sets them only at start.
    nsh.handle("app.navigationBar") { data, reply ->
      answer(reply) {
        val dark = (data as? Map<*, *>)?.get("dark") == true
        runOnUiThread { WindowCompat.getInsetsController(window, window.decorView).isAppearanceLightNavigationBars = !dark }
        null
      }
    }
    // The app's code again, as the package it downloaded (OtaLaunch.restart, client/ui/update/packageUpdate.ts). Answered
    // first: the code that asked ends with the restart.
    nsh.handle("update.restart") { _, reply ->
      mainHandler.post {
        val why = launch.cannotRestart()
        if (why != null) return@post reply.reject(why)
        reply.resolve(null)
        mainHandler.post {
          watchdog.restarted()
          launch.restart()
        }
      }
    }
    nsh.handle("update.release") { _, reply ->
      mainHandler.post {
        val why = launch.cannotRelease()
        if (why != null) return@post reply.reject(why)
        reply.resolve(null)
        mainHandler.post {
          watchdog.restarted()
          launch.release()
        }
      }
    }
    push = PushHost(this, nsh)
    LiveHost(this, nsh)
    com.daoleno.mewla.band.BandHost(this, nsh)
    com.daoleno.mewla.files.FilesHost(this, nsh)
    shareIn = com.daoleno.mewla.share.ShareIn(this, nsh)
    channelHosts = ChannelHosts(this, nsh)
    nsh.setParams(params)
    setContentView(nsh)
    // The Dev app runs from its `nsh dev` server when it answers (src/debug/DevBoot.kt); a release build has none.
    // Otherwise NSH's launcher runs a newer OTA package of the app's code when one verifies (release builds carry
    // assets/nsh/assets/nsh-updater.json, build.gradle.kts otaConfig), else the bundled code (OtaLaunch).
    if (!DevBoot.start(this, nsh, intent)) launch.load()
    // What other apps shared or opened with Mewla: copied now, handed to the app when it asks (share.take).
    shareIn.start(intent, state != null)
    openLink(intent)
    // Made anew by Android, or opened from the recent apps: the gesture was then.
    if (state == null && intent.flags and Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY == 0) openAssist(intent)
  }

  override fun onNewIntent(intent: Intent) {
    super.onNewIntent(intent)
    setIntent(intent)
    shareIn.receive(intent)
    channelHosts.onNewIntent(intent)
    openLink(intent)
    openAssist(intent)
  }

  override fun onResume() {
    super.onResume()
    channelHosts.onResume()
    DevBoot.resumed(this)
    watchdog.resumed()
  }

  override fun onPause() {
    watchdog.paused()
    super.onPause()
  }

  override fun onUserLeaveHint() {
    super.onUserLeaveHint()
    channelHosts.onUserLeaveHint()
  }

  override fun onPictureInPictureModeChanged(inPip: Boolean, config: android.content.res.Configuration) {
    super.onPictureInPictureModeChanged(inPip, config)
    channelHosts.onPictureInPictureModeChanged(inPip, config)
  }

  /** A `mewla://` link the system opened us with; the app holds the event until it listens. */
  private fun openLink(intent: Intent?) {
    push.opened(intent)
    val url = intent?.takeIf { it.action == Intent.ACTION_VIEW && it.data?.scheme == "mewla" }?.dataString ?: return
    nsh.send("links.open", mapOf("url" to url))
  }

  /** The default assistant's gesture. What Android tells with it, the app that was in front, is left unread. */
  private fun openAssist(intent: Intent) {
    if (intent.action == Intent.ACTION_ASSIST) nsh.send("assist.open", null)
  }

  override fun onDestroy() {
    network.stop()
    google.close()
    channelHosts.onDestroy()
    nsh.destroy()
    super.onDestroy()
  }

  /** What the person named the phone, as the computer lists it after pairing. */
  private fun deviceName(): String =
    Settings.Global.getString(contentResolver, Settings.Global.DEVICE_NAME)?.takeIf { it.isNotBlank() }
      ?: listOf(android.os.Build.MANUFACTURER.replaceFirstChar { it.uppercase() }, android.os.Build.MODEL).joinToString(" ")

  private fun key(data: Any?) = field(data, "key")

  private fun field(data: Any?, name: String): String =
    (data as? Map<*, *>)?.get(name) as? String ?: throw IllegalArgumentException("$name is required")

  /** Runs [work] on the secure store's own thread (in order, as the calls came) and answers on the main thread. */
  private fun offMain(reply: NshHostReply, work: () -> Any?) {
    secureCalls.execute {
      val result = runCatching(work)
      mainHandler.post {
        result.fold({ reply.resolve(it) }, { error ->
          Log.w(TAG, "host call failed", error)
          reply.reject(error.message ?: error.javaClass.simpleName)
        })
      }
    }
  }

  private fun answer(reply: NshHostReply, work: () -> Any?) {
    try {
      reply.resolve(work())
    } catch (error: Exception) {
      Log.w(TAG, "host call failed", error)
      reply.reject(error.message ?: error.javaClass.simpleName)
    }
  }

  private companion object {
    const val TAG = "Mewla"
  }
}
