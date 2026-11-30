package com.daoleno.mewla.update

import android.app.Activity
import android.os.Handler
import android.os.Looper
import android.util.Log
import com.daoleno.mewla.BuildConfig
import com.daoleno.mewla.appupdate.AppUpdater
import com.daoleno.mewla.appupdate.SilentUpdate
import com.daoleno.mewla.appupdate.UpdateRequest
import com.longbridge.nsh.NshHostReply
import com.longbridge.nsh.NshView
import java.util.concurrent.Executors

/**
 * `update.*`, the GitHub APK's own update (client/ui/update): what this build is, the verified download
 * of the release APK with its progress as the event `update.progress {received, total}`, cancelling it,
 * whether it may install packages, the "install unknown apps" settings, and the system installer.
 * The app checks the release manifest's signature; this checks the file against it.
 *
 * On Android 12+ with "install unknown apps" allowed, `update.auto` hands the verified release to the silent path
 * (appupdate's SilentUpdate), which installs it with no tap once the person has left the app; `update.silent`
 * says where that stands. A proof build's test channel (`-Pmewla.updateChannel`) is named in `update.info`.
 */
class UpdateHost(private val activity: Activity, private val nsh: NshView) {
  private val updater = AppUpdater(activity)
  private val worker = Executors.newSingleThreadExecutor { Thread(it, "mewla-app-update") }
  private val main = Handler(Looper.getMainLooper())
  // A cancelled download still answers; nothing may reach the NshView once the activity destroyed it.
  @Volatile private var destroyed = false

  init {
    // The version that just started settles an install it committed (and logs it).
    SilentUpdate.settle(activity)
    nsh.handle("update.info") { _, reply ->
      answer(reply) {
        val test = BuildConfig.UPDATE_CHANNEL.split('|').takeIf { it.size == 2 }
        buildMap {
          put("distribution", "github-apk")
          put("appId", activity.packageName)
          put("version", BuildConfig.VERSION_NAME)
          put("build", BuildConfig.VERSION_CODE.toString())
          // A test channel serves an APK for this device whatever its ABI (the emulator's).
          put("arm64", test != null || AppUpdater.deviceTakesReleaseApk())
          if (test != null) {
            put("releases", test[0])
            put("publicKey", test[1])
          }
        }
      }
    }
    // Quick (preferences and the package's info): answered at once, never behind a download on the worker.
    nsh.handle("update.silent") { _, reply -> answer(reply) { silentMap(SilentUpdate.status(activity)) } }
    nsh.handle("update.auto") { data, reply ->
      answer(reply) {
        val request = request(data)
        SilentUpdate.want(activity, field(data, "version"), request)
        null
      }
    }
    nsh.handle("update.download") { data, reply ->
      val request = try {
        request(data)
      } catch (error: IllegalArgumentException) {
        reply.reject(error.message ?: "The update request is invalid.")
        return@handle
      }
      worker.execute {
        try {
          val file = updater.download(request) { received, total ->
            onMain { nsh.send("update.progress", mapOf("received" to received, "total" to total)) }
          }
          onMain { reply.resolve(mapOf("fileName" to file.name)) }
        } catch (error: Exception) {
          Log.w(TAG, "download failed", error)
          onMain { reply.reject(error.message ?: error.javaClass.simpleName) }
        }
      }
    }
    nsh.handle("update.cancel") { _, reply -> answer(reply) { updater.cancel() } }
    nsh.handle("update.canInstall") { _, reply -> answer(reply) { updater.canInstallPackages() } }
    nsh.handle("update.openInstallSettings") { _, reply ->
      onMain { answer(reply) { activity.startActivity(updater.installSettingsIntent()); null } }
    }
    nsh.handle("update.install") { data, reply ->
      onMain { answer(reply) { activity.startActivity(updater.installIntent(field(data, "fileName"))); null } }
    }
  }

  fun onStop() {
    SilentUpdate.schedule(activity, SilentUpdate.LEAVE_DELAY_MS)
  }

  fun onDestroy() {
    // A download in progress goes on (the silent path's job may be the one waiting for it); only the replies stop.
    destroyed = true
    worker.shutdownNow()
  }

  private fun silentMap(status: SilentUpdate.Status): Map<String, Any?> = buildMap {
    put("capable", status.capable)
    status.wanted?.let { put("wanted", it) }
    status.staged?.let { put("staged", it) }
    status.needsTap?.let { put("needsTap", it) }
    status.failed?.let { put("failed", mapOf("version" to it.version, "reason" to it.reason, "permanent" to it.permanent, "at" to it.at)) }
    status.updated?.let { put("updated", mapOf("from" to it.from, "to" to it.to, "at" to it.at)) }
  }

  private fun onMain(work: () -> Unit) {
    main.post { if (!destroyed) work() }
  }

  private fun request(data: Any?): UpdateRequest {
    val map = data as? Map<*, *> ?: throw IllegalArgumentException("The update request is missing.")
    val size = (map["size"] as? Number)?.toLong() ?: throw IllegalArgumentException("size is required")
    return UpdateRequest(field(data, "url"), field(data, "fileName"), field(data, "sha256"), size)
  }

  private fun field(data: Any?, name: String): String =
    (data as? Map<*, *>)?.get(name) as? String ?: throw IllegalArgumentException("$name is required")

  private fun answer(reply: NshHostReply, work: () -> Any?) {
    try {
      reply.resolve(work())
    } catch (error: Exception) {
      Log.w(TAG, "update call failed", error)
      reply.reject(error.message ?: error.javaClass.simpleName)
    }
  }

  private companion object {
    const val TAG = "MewlaUpdate"
  }
}
