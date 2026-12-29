package com.daoleno.mewla

import android.content.Intent
import android.content.res.Configuration
import com.longbridge.nsh.NshView

/**
 * The Play build: no Phone use, the phone's data (`phoneData.*`) with the kinds that need no approval of Google's, and
 * the in-app update is Google Play's (`update.*`, update/UpdateHost.kt: In-App Updates, flexible flow); the GitHub
 * APK's own download and installer are not in it. Keep in step with src/github.
 */
@Suppress("UNUSED_PARAMETER")
class ChannelHosts(activity: MainActivity, nsh: NshView) {
  val channel = "play"
  // update.*: Google Play's In-App Updates.
  private val update = com.daoleno.mewla.update.UpdateHost(activity, nsh)
  // phoneData.*: what the person connected for the computer to ask about (phone/PhoneDataHost.kt).
  private val phoneData = com.daoleno.mewla.phone.PhoneDataHost(activity, nsh)

  fun onResume() {}

  fun onNewIntent(intent: Intent) {}

  fun onUserLeaveHint() {}

  fun onPictureInPictureModeChanged(inPip: Boolean, config: Configuration) {}

  fun onDestroy() {
    update.onDestroy()
    phoneData.onDestroy()
  }

  companion object {
    /** The computer's push asks for the phone's data with the app closed. Returns at once: other pushes are waiting. */
    fun dataAsked(context: android.content.Context) = com.daoleno.mewla.phonedata.AskService.start(context)

    /** [service] handles a push: the phone's data does not end the app meanwhile. */
    fun handlingPush(service: android.app.Service, push: () -> Unit) = com.daoleno.mewla.phonedata.PhoneData.handling(service, push)
  }
}
