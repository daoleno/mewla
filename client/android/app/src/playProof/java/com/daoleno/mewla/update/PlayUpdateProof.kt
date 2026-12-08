package com.daoleno.mewla.update

import android.content.Context
import android.os.Handler
import android.util.Log
import com.daoleno.mewla.BuildConfig
import com.google.android.play.core.appupdate.testing.FakeAppUpdateManager

/**
 * Play's side, played for a proof build (`-Pmewla.playUpdateFake=true`, compiled only then; never with the release keystore): Google's
 * FakeAppUpdateManager offers the next release, and once the person has started it the download goes on by itself,
 * a tick each 700 ms, then waits for "Restart to update". Real Play is not on a phone without a Play Store
 * account; this is what proves the hint, the download and the restart button on the lane phone.
 */
class PlayUpdateProof(context: Context, private val main: Handler) : PlayProof {
  override val manager = FakeAppUpdateManager(context).also {
    it.setTotalBytesToDownload(TOTAL)
    it.setUpdateAvailable(BuildConfig.VERSION_CODE + 100)
  }
  private var ticks: Runnable? = null

  /** The person tapped Update and accepted Play's dialog: the download runs, `progress` says each tick. */
  override fun accepted(progress: (PlayStatus) -> Unit) {
    manager.userAcceptsUpdate()
    manager.downloadStarts()
    val code = BuildConfig.VERSION_CODE + 100
    var received = 0L
    val tick = object : Runnable {
      override fun run() {
        received = minOf(received + TOTAL / STEPS, TOTAL)
        manager.setBytesDownloaded(received)
        if (received >= TOTAL) {
          manager.downloadCompletes()
          progress(PlayStatus("downloaded", code))
          Log.i(TAG, "download complete: waiting for Restart to update")
          return
        }
        progress(PlayStatus("downloading", code, received, TOTAL))
        main.postDelayed(this, TICK_MS)
      }
    }
    ticks = tick
    main.postDelayed(tick, TICK_MS)
  }

  override fun stop() {
    ticks?.let { main.removeCallbacks(it) }
  }

  private companion object {
    const val TAG = "MewlaUpdate"
    const val TOTAL = 60_000_000L
    const val STEPS = 10
    const val TICK_MS = 700L
  }
}
