package com.daoleno.mewla.update

import android.app.Activity
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.util.Log
import androidx.activity.ComponentActivity
import androidx.activity.result.IntentSenderRequest
import androidx.activity.result.contract.ActivityResultContracts
import com.daoleno.mewla.BuildConfig
import com.google.android.play.core.appupdate.AppUpdateInfo
import com.google.android.play.core.appupdate.AppUpdateManager
import com.google.android.play.core.appupdate.AppUpdateManagerFactory
import com.google.android.play.core.appupdate.AppUpdateOptions
import com.google.android.play.core.install.InstallException
import com.google.android.play.core.install.InstallState
import com.google.android.play.core.install.InstallStateUpdatedListener
import com.google.android.play.core.install.model.AppUpdateType
import com.google.android.play.core.install.model.InstallErrorCode
import com.google.android.play.core.install.model.InstallStatus
import com.google.android.play.core.install.model.UpdateAvailability
import com.longbridge.nsh.NshHostReply
import com.longbridge.nsh.NshView

/**
 * `update.*` of the Play build: Google Play's In-App Updates, flexible flow (client/core/update, the Play branch of
 * AppUpdateController). Play reports a newer build (`update.play.check`), `update.play.start` asks Play to download it
 * in the background, the event `update.play` follows the download, and `update.play.complete` installs it and starts
 * the app again: only the person's "Restart to update" calls that, the app never restarts itself.
 * `update.info` says "play-store"; an install Play does not own (sideloaded, a preview or debug identity) is
 * `unsupported`, which hides the update row. No permissions beyond what Play's service already has.
 */
class UpdateHost(private val activity: ComponentActivity, private val nsh: NshView) {
  private val main = Handler(Looper.getMainLooper())
  // A proof build (-Pmewla.playUpdateFake) plays Play's side itself (src/playProof); the store build has none.
  private val proof = playProof(activity, main)
  private val manager: AppUpdateManager = proof?.manager ?: AppUpdateManagerFactory.create(activity)
  // `update.play.start` waits for the person's answer to Play's own dialog; a flow can start only from a fresh AppUpdateInfo.
  private var starting: NshHostReply? = null
  // Install events carry no version; the last check's is the build they are about.
  private var versionCode: Int? = null
  private var destroyed = false

  // Registered while the activity is created: the registry refuses a launcher once it has started.
  private val flow = activity.registerForActivityResult(ActivityResultContracts.StartIntentSenderForResult()) { result ->
    answerDialog(
      when (result.resultCode) {
        Activity.RESULT_OK -> PlayDialog.ACCEPTED
        Activity.RESULT_CANCELED -> PlayDialog.DECLINED
        // ActivityResult.RESULT_IN_APP_UPDATE_FAILED, or anything Play did not mean.
        else -> PlayDialog.FAILED
      },
    )
  }

  private val listener = InstallStateUpdatedListener { state -> onInstallState(state) }

  init {
    manager.registerListener(listener)
    nsh.handle("update.info") { _, reply ->
      reply.resolve(
        mapOf(
          "distribution" to "play-store",
          "appId" to activity.packageName,
          "version" to BuildConfig.VERSION_NAME,
          "build" to BuildConfig.VERSION_CODE.toString(),
        ),
      )
    }
    nsh.handle("update.play.check") { _, reply -> check(reply) }
    nsh.handle("update.play.start") { _, reply -> start(reply) }
    nsh.handle("update.play.complete") { _, reply ->
      manager.completeUpdate()
        .addOnSuccessListener {
          Log.i(TAG, "completeUpdate: Play installs the downloaded update and starts the app again")
          reply.resolve(null)
        }
        .addOnFailureListener { error -> fail(reply, error) }
    }
  }

  fun onDestroy() {
    destroyed = true
    manager.unregisterListener(listener)
    starting = null
    proof?.stop()
  }

  private fun check(reply: NshHostReply) {
    manager.appUpdateInfo
      .addOnSuccessListener { info -> reply.resolve(statusOf(info).toMap()) }
      .addOnFailureListener { error -> ask(reply, error) }
  }

  private fun start(reply: NshHostReply) {
    if (starting != null) {
      reply.reject("The update is already starting.")
      return
    }
    manager.appUpdateInfo
      .addOnSuccessListener { info ->
        val status = statusOf(info)
        // Only an update to offer starts a flow; one that already downloads or waits for its restart is just said.
        if (status.status != "available") {
          reply.resolve(status.toMap())
          return@addOnSuccessListener
        }
        starting = reply
        val started = try {
          manager.startUpdateFlowForResult(info, flow, AppUpdateOptions.newBuilder(AppUpdateType.FLEXIBLE).build())
        } catch (error: Exception) {
          Log.w(TAG, "update flow", error)
          false
        }
        when {
          !started -> answerDialog(PlayDialog.FAILED)
          // Play's side is played by the proof build: the person's tap on its dialog, then its download.
          proof != null -> {
            answerDialog(PlayDialog.ACCEPTED)
            proof.accepted { status -> if (!destroyed) nsh.send("update.play", status.toMap()) }
          }
        }
      }
      .addOnFailureListener { error -> ask(reply, error) }
  }

  /** The person answered Play's dialog (or it could not be shown): `update.play.start` answers. */
  private fun answerDialog(answer: PlayDialog) {
    val reply = starting ?: return
    starting = null
    if (!destroyed) reply.resolve(PlayUpdateRules.afterDialog(answer, versionCode).toMap())
  }

  private fun onInstallState(state: InstallState) {
    if (destroyed) return
    val status = PlayUpdateRules.status(install(state.installStatus()), state.bytesDownloaded(), state.totalBytesToDownload(), versionCode, state.installErrorCode())
    main.post { if (!destroyed) nsh.send("update.play", status.toMap()) }
  }

  /** Who installed this app: Play, or something else (adb, a file manager, another store). The proof build is Play's by construction. */
  private fun installer(): String? {
    if (proof != null) return PlayUpdateRules.PLAY_INSTALLER
    val pm = activity.packageManager
    return try {
      if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) pm.getInstallSourceInfo(activity.packageName).installingPackageName
      else @Suppress("DEPRECATION") pm.getInstallerPackageName(activity.packageName)
    } catch (error: Exception) {
      null
    }
  }

  private fun statusOf(info: AppUpdateInfo): PlayStatus {
    versionCode = info.availableVersionCode().takeIf { it > 0 } ?: versionCode
    return PlayUpdateRules.forInstaller(playStatusOf(info), installer())
  }

  private fun playStatusOf(info: AppUpdateInfo): PlayStatus {
    return PlayUpdateRules.status(
      PlaySnapshot(
        availability = availability(info.updateAvailability()),
        install = install(info.installStatus()),
        flexibleAllowed = info.isUpdateTypeAllowed(AppUpdateType.FLEXIBLE),
        versionCode = info.availableVersionCode(),
        received = info.bytesDownloaded(),
        total = info.totalBytesToDownload(),
      ),
    )
  }

  /** A failed ask: Play does not own this install or is not on this phone (nothing to show), or it is busy (a failed check). */
  private fun ask(reply: NshHostReply, error: Exception) {
    if (PlayUpdateRules.hides(problem(error))) reply.resolve(PlayUpdateRules.unsupported().toMap()) else fail(reply, error)
  }

  private fun fail(reply: NshHostReply, error: Exception) {
    Log.w(TAG, "update call failed", error)
    reply.reject(error.message ?: error.javaClass.simpleName)
  }

  private fun problem(error: Exception): PlayProblem =
    when ((error as? InstallException)?.errorCode) {
      InstallErrorCode.ERROR_APP_NOT_OWNED -> PlayProblem.APP_NOT_OWNED
      InstallErrorCode.ERROR_API_NOT_AVAILABLE, InstallErrorCode.ERROR_PLAY_STORE_NOT_FOUND -> PlayProblem.PLAY_UNAVAILABLE
      else -> PlayProblem.OTHER
    }

  private fun availability(code: Int): PlayAvailability =
    when (code) {
      UpdateAvailability.UPDATE_AVAILABLE -> PlayAvailability.AVAILABLE
      UpdateAvailability.DEVELOPER_TRIGGERED_UPDATE_IN_PROGRESS -> PlayAvailability.IN_PROGRESS
      UpdateAvailability.UPDATE_NOT_AVAILABLE -> PlayAvailability.NOT_AVAILABLE
      else -> PlayAvailability.UNKNOWN
    }

  private fun install(code: Int): PlayInstall =
    when (code) {
      InstallStatus.PENDING -> PlayInstall.PENDING
      InstallStatus.DOWNLOADING -> PlayInstall.DOWNLOADING
      InstallStatus.DOWNLOADED -> PlayInstall.DOWNLOADED
      InstallStatus.INSTALLING -> PlayInstall.INSTALLING
      InstallStatus.INSTALLED -> PlayInstall.INSTALLED
      InstallStatus.FAILED -> PlayInstall.FAILED
      InstallStatus.CANCELED -> PlayInstall.CANCELED
      InstallStatus.REQUIRES_UI_INTENT -> PlayInstall.REQUIRES_UI
      else -> PlayInstall.UNKNOWN
    }

  private companion object {
    const val TAG = "MewlaUpdate"
  }
}
