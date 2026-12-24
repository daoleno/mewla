package com.daoleno.mewla

import android.content.Context
import android.os.SystemClock
import android.util.Log
import com.longbridge.nsh.NshView
import org.json.JSONObject
import java.io.File

/**
 * Starts the app's code (docs/ci-release.md#ota-updates): `loadAssetBundle` runs a newer OTA package when one verifies,
 * else the bundled code. A package on its first run is on trial: when its code fails to load, NSH deletes it and the
 * next launch goes back to the code before it. That next launch is now, once, so the person never sits in front of an
 * empty screen until they kill the app. The app is told (`host.params.packageFailed`), and does not fetch that build
 * again (client/core/update/packageUpdate.ts). [restart] starts a package downloaded meanwhile without a cold start: the
 * app asks for it (`update.restart`) when the person does, or when it costs them nothing. The iPhone's twin is client/ios/Sources/OtaLaunch.swift.
 */
class OtaLaunch(
  context: Context,
  private val view: NshView,
  /** The launch parameters the view has (MainActivity). */
  private val params: Map<String, Any>,
) {
  private val updates = File(context.filesDir, "nsh/${appId(context)}/updates")
  private var trialStartedAt = 0L
  private var reloaded = false

  fun load() {
    trialStartedAt = 0L
    reloaded = false
    if (!view.loadAssetBundle(DIR)) return
    // The launcher renamed the downloaded package to trying.nshpkg before it ran it.
    if (File(updates, TRYING).exists()) trialStartedAt = SystemClock.elapsedRealtime()
  }

  /**
   * Why the downloaded package cannot start now, or null. Not while the running one is on its own trial: the launcher
   * picks the next package before NSH stops the app, and a trial it finds unfinished then counts as a crash.
   */
  fun cannotRestart(): String? = when {
    cannotRelease() != null -> cannotRelease()
    !File(updates, NEXT).exists() -> "no package waits"
    else -> null
  }

  /** Why the packages cannot go now, or null. */
  fun cannotRelease(): String? = if (File(updates, TRYING).exists()) "the running package is on trial" else null

  /** Starts the app's code again in this process, as the downloaded package; the old screen stays until the new one draws. */
  fun restart() {
    if (cannotRestart() != null) return
    Log.i(TAG, "OTA: starting the downloaded package")
    view.setParams(params)
    load()
  }

  /**
   * Early updates turned off (client/ui/update/early.ts): every package goes, and with it NSH's note of the newest build
   * it ran (it never runs an older one), so the app's own code starts now and takes the released line from there. The
   * app's data is elsewhere and stays. Not during a trial, as [cannotRestart].
   */
  fun release() {
    if (cannotRelease() != null) return
    updates.deleteRecursively()
    Log.i(TAG, "OTA: back to the released line, from the app's own code")
    view.setParams(params)
    load()
  }

  /** Every error the app reports (NshView's error listener): a trial that NSH just ended as failed starts again. */
  fun onAppError() {
    if (trialStartedAt == 0L || reloaded || SystemClock.elapsedRealtime() - trialStartedAt > TRIAL_MS) return
    view.postDelayed({
      // Gone within the trial: NSH ended it as failed (a healthy one becomes current.nshpkg only after the trial).
      if (reloaded || File(updates, TRYING).exists()) return@postDelayed
      reloaded = true
      Log.w(TAG, "OTA: the package on trial failed to load; starting again on the code before it")
      view.setParams(params + ("packageFailed" to true))
      view.loadAssetBundle(DIR)
    }, 300)
  }

  companion object {
    private const val TAG = "mewla"
    private const val DIR = "nsh"
    private const val MANIFEST = "/latest.json"
    private const val TRYING = "trying.nshpkg"
    private const val NEXT = "next.nshpkg"
    // NSH's trial: healthy 10 s past the first frame.
    private const val TRIAL_MS = 10_000L

    /**
     * The feed of early updates beside the released one this app reads (scripts/lib/ota.py `feed_tag`), or null in a
     * build that takes no packages.
     */
    fun earlyFeed(context: Context): String? = try {
      context.assets.open("$DIR/assets/nsh-updater.json").use { JSONObject(it.readBytes().decodeToString()).getString("url") }
        .takeIf { it.endsWith(MANIFEST) }?.let { it.removeSuffix(MANIFEST) + "-early" + MANIFEST }
    } catch (e: Exception) {
      null
    }

    /** The app's NSH id (client/ui/nsh.json, as `nsh build` wrote it into assets/nsh/app.json): its data directory. */
    private fun appId(context: Context): String = try {
      context.assets.open("$DIR/app.json").use { JSONObject(it.readBytes().decodeToString()).getString("id") }
    } catch (e: Exception) {
      "com.daoleno.mewla"
    }
  }
}
