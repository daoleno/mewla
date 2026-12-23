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
 * again (client/core/update/packageUpdate.ts). The iPhone's twin is client/ios/Sources/OtaLaunch.swift.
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
    if (!view.loadAssetBundle(DIR)) return
    // The launcher renamed the downloaded package to trying.nshpkg before it ran it.
    if (File(updates, TRYING).exists()) trialStartedAt = SystemClock.elapsedRealtime()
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

  private companion object {
    const val TAG = "mewla"
    const val DIR = "nsh"
    const val TRYING = "trying.nshpkg"
    // NSH's trial: healthy 10 s past the first frame.
    const val TRIAL_MS = 10_000L

    /** The app's NSH id (client/ui/nsh.json, as `nsh build` wrote it into assets/nsh/app.json): its data directory. */
    fun appId(context: Context): String = try {
      context.assets.open("$DIR/app.json").use { JSONObject(it.readBytes().decodeToString()).getString("id") }
    } catch (e: Exception) {
      "com.daoleno.mewla"
    }
  }
}
