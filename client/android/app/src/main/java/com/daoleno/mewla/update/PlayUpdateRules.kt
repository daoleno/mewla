package com.daoleno.mewla.update

/** Google Play's `updateAvailability`, by name: the Play build's host (src/play) translates Play's constants into these. */
enum class PlayAvailability { UNKNOWN, NOT_AVAILABLE, AVAILABLE, IN_PROGRESS }

/** Google Play's `installStatus`, by name. */
enum class PlayInstall { UNKNOWN, REQUIRES_UI, PENDING, DOWNLOADING, DOWNLOADED, INSTALLING, INSTALLED, FAILED, CANCELED }

/** How the person answered Play's update dialog. */
enum class PlayDialog { ACCEPTED, DECLINED, FAILED }

/** Why Play could not be asked. */
enum class PlayProblem {
  /** The install is not Play's (sideloaded, a preview or debug identity). */
  APP_NOT_OWNED,
  /** This phone has no Play Store, or one too old for In-App Updates. */
  PLAY_UNAVAILABLE,
  /** Anything else (busy, offline, an install not allowed right now): worth asking again. */
  OTHER,
}

/** What Play says of the update now: one `AppUpdateInfo`. */
data class PlaySnapshot(
  val availability: PlayAvailability,
  val install: PlayInstall,
  /** Whether Play allows the flexible flow for this update. */
  val flexibleAllowed: Boolean,
  val versionCode: Int,
  val received: Long,
  val total: Long,
)

/** What the app is told (client/core/update PlayStatus): `update.play.check`, `update.play.start` and the event `update.play`. */
data class PlayStatus(
  val status: String,
  val versionCode: Int? = null,
  val received: Long? = null,
  val total: Long? = null,
  val message: String? = null,
) {
  fun toMap(): Map<String, Any?> = buildMap {
    put("status", status)
    versionCode?.let { put("versionCode", it) }
    received?.let { put("received", it) }
    total?.let { put("total", it) }
    message?.let { put("message", it) }
  }
}

/**
 * Google Play's In-App Updates, said the way the app's update owner (client/core/update) reads it. Play only
 * reports; the app starts the flexible download and the person's "Restart to update" completes it. No Play types here
 * (the Play build's host in src/play translates them), so this is tested on every channel.
 */
object PlayUpdateRules {
  /** A fresh `AppUpdateInfo`: nothing, an update to offer, one downloading, or one already downloaded. */
  fun status(snapshot: PlaySnapshot): PlayStatus {
    val code = snapshot.versionCode.takeIf { it > 0 }
    when (snapshot.install) {
      PlayInstall.DOWNLOADED, PlayInstall.INSTALLING -> return PlayStatus("downloaded", code)
      PlayInstall.PENDING, PlayInstall.DOWNLOADING -> return downloading(code, snapshot.received, snapshot.total)
      PlayInstall.INSTALLED -> return PlayStatus("none")
      PlayInstall.FAILED -> return PlayStatus("failed", code, message = FAILED)
      else -> Unit
    }
    return when (snapshot.availability) {
      PlayAvailability.AVAILABLE ->
        // An update Play will not hand over as a flexible one is not one to offer.
        if (snapshot.flexibleAllowed && code != null) PlayStatus("available", code) else PlayStatus("none")
      PlayAvailability.IN_PROGRESS -> downloading(code, snapshot.received, snapshot.total)
      PlayAvailability.NOT_AVAILABLE, PlayAvailability.UNKNOWN -> PlayStatus("none")
    }
  }

  /** An install-status event while Play downloads; `versionCode` is the build the last check found (events carry none). */
  fun status(install: PlayInstall, received: Long, total: Long, versionCode: Int?, errorCode: Int = 0): PlayStatus {
    val code = versionCode?.takeIf { it > 0 }
    return when (install) {
      PlayInstall.PENDING, PlayInstall.DOWNLOADING -> downloading(code, received, total)
      PlayInstall.DOWNLOADED, PlayInstall.INSTALLING -> PlayStatus("downloaded", code)
      PlayInstall.INSTALLED -> PlayStatus("none")
      PlayInstall.FAILED -> PlayStatus("failed", code, message = if (errorCode != 0) "$FAILED ($errorCode)" else FAILED)
      // Play's own notification cancelled the download: the update is there to start again.
      PlayInstall.CANCELED -> if (code != null) PlayStatus("available", code) else PlayStatus("none")
      PlayInstall.REQUIRES_UI, PlayInstall.UNKNOWN -> PlayStatus("none")
    }
  }

  /** What Play's update dialog answered: accepted starts the download, declining is the update again, never a failure. */
  fun afterDialog(answer: PlayDialog, versionCode: Int?): PlayStatus {
    val code = versionCode?.takeIf { it > 0 }
    return when (answer) {
      PlayDialog.ACCEPTED -> PlayStatus("downloading", code, received = 0, total = 0)
      PlayDialog.DECLINED -> if (code != null) PlayStatus("available", code) else PlayStatus("none")
      PlayDialog.FAILED -> PlayStatus("failed", code, message = "Google Play couldn't start the update.")
    }
  }

  /** The installer Play itself is. */
  const val PLAY_INSTALLER = "com.android.vending"

  /**
   * An install Play did not make (sideloaded, a preview or debug build, another store) is not Play's to update, and
   * Play often says only "no update" for it rather than an error: nothing to offer there is nothing to show.
   * An update Play really does offer still shows, whoever installed the app.
   */
  fun forInstaller(status: PlayStatus, installer: String?): PlayStatus =
    if (installer != PLAY_INSTALLER && status.status == "none") unsupported() else status

  /** A failed ask: a build Play does not own or a phone without Play shows nothing; anything else is a failed check. */
  fun hides(problem: PlayProblem): Boolean = problem != PlayProblem.OTHER

  fun unsupported(): PlayStatus = PlayStatus("unsupported")

  private fun downloading(code: Int?, received: Long, total: Long): PlayStatus =
    if (code != null) PlayStatus("downloading", code, received, total) else PlayStatus("none")

  private const val FAILED = "The update failed."
}
