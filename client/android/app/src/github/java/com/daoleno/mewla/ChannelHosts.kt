package com.daoleno.mewla

import android.content.Intent
import android.content.res.Configuration
import com.longbridge.nsh.NshView

/**
 * What only the GitHub APK has, behind `nsh.handle` / `nsh.send`: Phone use (`phone.*`) and its own
 * in-app update (`update.*`), and the phone's data (`phoneData.*`) with every kind. The Play build's ChannelHosts (src/play) has no `phone.*`, so
 * the app sees that call fail and hides the feature. MainActivity forwards the lifecycle it needs.
 */
class ChannelHosts(private val activity: MainActivity, private val nsh: NshView) {
  val channel = "github"
  // update.*: the in-app update (update/UpdateHost.kt).
  private val update = com.daoleno.mewla.update.UpdateHost(activity, nsh)
  // phone.*: Phone use (phone/PhoneHost.kt over the phone module).
  private val phone = com.daoleno.mewla.phone.PhoneHost(activity, nsh)
  // phoneData.*: what the person connected for the computer to ask about, health first (phone/PhoneDataHost.kt).
  private val phoneData = com.daoleno.mewla.phone.PhoneDataHost(activity, nsh)

  fun onResume() {
    phone.onResume()
  }

  fun onNewIntent(intent: Intent) {
    phone.onNewIntent(intent)
  }

  fun onUserLeaveHint() {
    phone.onUserLeaveHint()
  }

  fun onPictureInPictureModeChanged(inPip: Boolean, config: Configuration) {
    phone.onPictureInPictureModeChanged(inPip)
  }

  fun onDestroy() {
    update.onDestroy()
    phone.onDestroy()
    phoneData.onDestroy()
  }

  companion object {
    /** The computer's push asks for the phone's data with the app closed. Returns at once: other pushes are waiting. */
    fun dataAsked(context: android.content.Context) = com.daoleno.mewla.phonedata.AskService.start(context)

    /** [service] handles a push: the phone's data does not end the app meanwhile. */
    fun handlingPush(service: android.app.Service, push: () -> Unit) = com.daoleno.mewla.phonedata.PhoneData.handling(service, push)
  }
}
