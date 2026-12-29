package com.daoleno.mewla.phone

import android.os.Handler
import android.os.Looper
import android.util.Log
import androidx.lifecycle.DefaultLifecycleObserver
import androidx.lifecycle.LifecycleOwner
import com.daoleno.mewla.MainActivity
import com.daoleno.mewla.phonedata.Assistant
import com.daoleno.mewla.phonedata.PhoneData
import com.longbridge.nsh.NshHostReply
import com.longbridge.nsh.NshView
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject

/**
 * `phoneData.*`: the phone's data (client/android/phonedata) for the Extensions > Phone page. The app says which
 * computer is current; the module asks the system, answers the computer and keeps what is connected. The event
 * `phoneData.changed` says to read the status again.
 */
class PhoneDataHost(private val activity: MainActivity, private val nsh: NshView) {
  private val main = Handler(Looper.getMainLooper())
  private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main)
  private val changed: () -> Unit = { main.post { nsh.send("phoneData.changed", null) } }

  init {
    PhoneData.init(activity)
    PhoneData.onChange = changed
    activity.lifecycle.addObserver(object : DefaultLifecycleObserver {
      override fun onStart(owner: LifecycleOwner) = PhoneData.foreground(activity, true)
      override fun onStop(owner: LifecycleOwner) = PhoneData.foreground(activity, false)
    })

    handle("phoneData.status") { background { PhoneData.status() } }
    // {target, paired}: the one current computer or null, and the ids of all this phone is paired with.
    handle("phoneData.follow") { data ->
      val paired = (data["paired"] as? List<*>)?.mapNotNull { it as? String }.orEmpty()
      background { PhoneData.follow(linkTarget(data["target"]), paired); null }
    }
    handle("phoneData.connect") { data -> PhoneData.connect(activity, text(data, "kind")) }
    handle("phoneData.disconnect") { data -> background { PhoneData.disconnect(text(data, "kind")) } }
    // Who shares this kind, and which apps could: read from the system, so asked for only while the page shows it.
    handle("phoneData.look") { data -> background { PhoneData.look(text(data, "kind")) } }
    // The system's page where the person makes Mewla the default assistant, or another app.
    handle("phoneData.assistant") { Assistant.open(activity); null }
    handle("phoneData.open") { data -> PhoneData.open(activity, text(data, "kind"), text(data, "page"), data["app"] as? String); null }
  }

  fun onDestroy() {
    if (PhoneData.onChange === changed) PhoneData.onChange = null
    scope.cancel()
  }

  private fun handle(name: String, work: suspend (Map<*, *>) -> JSONObject?) {
    nsh.handle(name) { data, reply: NshHostReply ->
      scope.launch {
        try {
          reply.resolve(plain(work(data as? Map<*, *> ?: emptyMap<String, Any?>())))
        } catch (error: Exception) {
          Log.w(TAG, "$name failed: ${error.javaClass.simpleName}")
          reply.reject(error.message ?: error.javaClass.simpleName)
        }
      }
    }
  }

  private suspend fun background(work: () -> JSONObject?): JSONObject? = withContext(Dispatchers.IO) { work() }

  private fun text(data: Map<*, *>, name: String): String =
    (data[name] as? String)?.takeIf { it.isNotBlank() } ?: throw IllegalArgumentException("$name is required")

  private companion object {
    const val TAG = "MewlaPhoneData"

    fun plain(value: Any?): Any? = when (value) {
      is JSONObject -> value.keys().asSequence().associateWith { plain(value.opt(it)) }
      is JSONArray -> (0 until value.length()).map { plain(value.opt(it)) }
      JSONObject.NULL -> null
      else -> value
    }
  }
}
