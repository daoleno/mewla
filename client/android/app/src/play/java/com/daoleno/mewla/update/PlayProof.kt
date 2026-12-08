package com.daoleno.mewla.update

import com.google.android.play.core.appupdate.AppUpdateManager

/**
 * Play's side, played for a proof build (`-Pmewla.playUpdateFake=true`, src/playProof): the manager that stands in
 * for Google Play, and what the person's tap on Play's dialog sets going. The release has none (src/playStock), so
 * the fake manager is not in it.
 */
interface PlayProof {
  val manager: AppUpdateManager

  /** The person accepted Play's dialog: the download runs, `progress` says each tick. */
  fun accepted(progress: (PlayStatus) -> Unit)

  fun stop()
}
