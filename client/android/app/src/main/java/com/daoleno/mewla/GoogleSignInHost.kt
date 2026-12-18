package com.daoleno.mewla

import android.net.Uri
import androidx.activity.ComponentActivity
import androidx.browser.auth.AuthTabIntent
import com.longbridge.nsh.NshHostReply
import com.longbridge.nsh.NshView
import kotlin.concurrent.thread

/** Auth Tab cannot capture http. The temporary local receiver gets the return, even on browsers
 * that fall back to Custom Tabs. Only the system browser sees Google's sign-in page. */
internal class GoogleSignInHost(private val activity: ComponentActivity, nsh: NshView) {
  private class Session(val id: String, val receiver: GoogleLoopback, val reply: NshHostReply)
  private var current: Session? = null
  private val handler = android.os.Handler(android.os.Looper.getMainLooper())
  private val launcher = AuthTabIntent.registerActivityResultLauncher(activity) {
    // If the tab has just followed our redirect, allow the receiver's reply to reach the main queue first.
    current?.let { session -> handler.postDelayed({ finish(session, "") }, 500) }
  }

  init {
    nsh.handle("app.googleSignIn") { data, reply ->
      val args = data as? Map<*, *>
      val id = args?.get("id") as? String
      val url = args?.get("url") as? String
      val port = (args?.get("port") as? Number)?.toInt()
      if (id == null || url == null || port == null) reply.resolve(null)
      else activity.runOnUiThread {
        close()
        val receiver = GoogleLoopback(port, args["localhost"] == true)
        val session = Session(id, receiver, reply)
        current = session
        handler.postDelayed({ finish(session, "") }, 600_000)
        thread(name = "google-bind", isDaemon = true) {
          val ready = runCatching {
            receiver.start { callback -> activity.runOnUiThread { finish(session, callback) } }
          }.isSuccess
          activity.runOnUiThread launch@{
            if (current !== session) return@launch
            if (!ready) return@launch finish(session, null)
            val google = Uri.parse(url).buildUpon().appendQueryParameter("state", receiver.state).build()
            runCatching { AuthTabIntent.Builder().build().launch(launcher, google, "mewla") }
              .onFailure { finish(session, null) }
          }
        }
      }
    }
    nsh.handle("app.googleStop") { data, reply ->
      activity.runOnUiThread {
        if (current?.id == (data as? Map<*, *>)?.get("id")) close()
        reply.resolve(null)
      }
    }
  }

  private fun finish(session: Session, callback: String?) {
    if (current !== session) return
    current = null
    handler.removeCallbacksAndMessages(null)
    session.receiver.close()
    session.reply.resolve(callback)
  }

  fun close() { current?.let { finish(it, "") } }
}
