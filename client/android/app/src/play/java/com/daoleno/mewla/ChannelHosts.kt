package com.daoleno.mewla

import android.content.Intent
import android.content.res.Configuration
import com.longbridge.nsh.NshView

/**
 * The Play build: no Phone use, no phone data, and the in-app update is Google Play's (`update.*`, update/UpdateHost.kt: In-App
 * Updates, flexible flow); the GitHub APK's own download and installer are not in it. Keep in step with src/github.
 */
@Suppress("UNUSED_PARAMETER")
class ChannelHosts(activity: MainActivity, nsh: NshView) {
  val channel = "play"
  // update.*: Google Play's In-App Updates.
  private val update = com.daoleno.mewla.update.UpdateHost(activity, nsh)

  fun onResume() {}

  fun onNewIntent(intent: Intent) {}

  fun onUserLeaveHint() {}

  fun onPictureInPictureModeChanged(inPip: Boolean, config: Configuration) {}

  fun onDestroy() {
    update.onDestroy()
  }

  companion object {
    /** The phone's data is in the GitHub APK alone: nothing is ever connected here, and nothing asks. */
    fun dataAsked(context: android.content.Context) {}

    /** Nothing here ends the app, so nothing has to know. */
    @Suppress("UNUSED_PARAMETER")
    fun handlingPush(service: android.app.Service, push: () -> Unit) = push()
  }
}
