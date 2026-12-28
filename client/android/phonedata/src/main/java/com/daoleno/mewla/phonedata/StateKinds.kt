package com.daoleno.mewla.phonedata

import android.Manifest
import android.app.AlarmManager
import android.app.NotificationManager
import android.bluetooth.BluetoothClass
import android.bluetooth.BluetoothDevice
import android.bluetooth.BluetoothManager
import android.bluetooth.BluetoothProfile
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.media.AudioManager
import android.media.MediaMetadata
import android.media.session.MediaController
import android.media.session.MediaSessionManager
import android.media.session.PlaybackState
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.os.BatteryManager
import android.os.Build
import android.os.Environment
import android.os.PowerManager
import android.os.StatFs
import android.provider.AlarmClock
import android.provider.Settings
import android.telephony.TelephonyManager
import androidx.activity.ComponentActivity
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import org.json.JSONArray
import org.json.JSONObject
import java.time.ZoneId
import java.util.Calendar
import java.util.Locale
import kotlin.coroutines.resume

// What the phone is doing, and its own small switches. All mirror daemon/phonedata/senses.go.

/** What plays. Android hands it to apps that may read notifications, so it is the same switch in its settings. */
class NowPlayingKind : SettingsKind("now_playing", "playing", lockedSince = 33) {
    private val access = NotificationsKind()

    override fun allowed(context: Context): Boolean = access.allowed(context)

    override fun pages(context: Context): List<Intent> = access.pages(context)

    private class Playing(val app: String, val from: String, val control: MediaController)

    private fun sessions(context: Context): List<Playing> =
        context.getSystemService(MediaSessionManager::class.java).getActiveSessions(NotificationListener.name(context)).filter { it.metadata != null || it.playbackState != null }.map { Playing(appName(context, it.packageName), it.packageName, it) }

    override suspend fun answer(context: Context, op: String, args: JSONObject, screen: ComponentActivity?): JSONObject {
        val all = sessions(context)
        if (op == "find") return JSONObject().put("playing", JSONArray(all.map { it.json() }))
        if (op != "press") tooNew()
        val named = args.text("app")?.let { app -> all.filter { saysAll(app, it.app, it.from) } } ?: all
        val one = named.firstOrNull { it.control.playbackState?.state == PlaybackState.STATE_PLAYING } ?: named.firstOrNull() ?: throw Refused(Refused.FAILED, "Nothing plays on the phone")
        val button = args.getString("button")
        val label = mapOf("play" to "Play", "pause" to "Pause", "next" to "Next", "previous" to "Previous")[button] ?: tooNew()
        if (!agreed(screen, "$label?", listOf(one.app to one.title()), label)) return notDone()
        one.control.transportControls.run { when (button) { "play" -> play(); "pause" -> pause(); "next" -> skipToNext(); else -> skipToPrevious() } }
        delay(600) // the player says what it made of it
        return JSONObject().put("done", true).put("now", one.json())
    }

    private fun Playing.title(): String = control.metadata?.run { listOfNotNull(getString(MediaMetadata.METADATA_KEY_TITLE), getString(MediaMetadata.METADATA_KEY_ARTIST)).joinToString("\n") }.orEmpty().ifBlank { from }

    private fun Playing.json(): JSONObject = JSONObject().put("app", app).put("playing", control.playbackState?.state == PlaybackState.STATE_PLAYING).apply {
        control.metadata?.let { data ->
            data.getString(MediaMetadata.METADATA_KEY_TITLE)?.let { put("title", it.take(300)) }
            data.getString(MediaMetadata.METADATA_KEY_ARTIST)?.let { put("artist", it.take(300)) }
            data.getString(MediaMetadata.METADATA_KEY_ALBUM)?.let { put("album", it.take(300)) }
            data.getLong(MediaMetadata.METADATA_KEY_DURATION).takeIf { it > 0 }?.let { put("seconds", it / 1000) }
        }
        control.playbackState?.position?.takeIf { it >= 0 }?.let { put("at_second", it / 1000) }
    }
}

internal fun appName(context: Context, app: String): String = runCatching { context.packageManager.run { getApplicationLabel(getApplicationInfo(app, 0)).toString() } }.getOrDefault(app)

/** The phone's own clock app. */
class AlarmsKind : OpenKind("alarms", "alarms") {
    override suspend fun answer(context: Context, op: String, args: JSONObject, screen: ComponentActivity?): JSONObject {
        if (op == "find") {
            val next = context.getSystemService(AlarmManager::class.java).nextAlarmClock
            return JSONObject().put("next", next?.let { moment(it.triggerTime, ZoneId.systemDefault()) } ?: JSONObject.NULL)
        }
        if (op != "set") tooNew()
        val time = args.text("time")
        val timer = args.optInt("timer_seconds")
        if ((time == null) == (timer == 0)) throw Refused(Refused.FAILED, "Give either time or timer_seconds")
        val days = args.optJSONArray("days")?.let { list -> (0 until list.length()).map { list.getString(it) } }.orEmpty()
        val label = args.text("label").orEmpty()
        val intent = if (time != null) {
            val (hour, minute) = time.split(":").map { it.toInt() }
            Intent(AlarmClock.ACTION_SET_ALARM).putExtra(AlarmClock.EXTRA_HOUR, hour).putExtra(AlarmClock.EXTRA_MINUTES, minute)
                .apply { if (days.isNotEmpty()) putExtra(AlarmClock.EXTRA_DAYS, ArrayList(days.map { DAYS.getValue(it) })) }
        } else {
            Intent(AlarmClock.ACTION_SET_TIMER).putExtra(AlarmClock.EXTRA_LENGTH, timer)
        }.putExtra(AlarmClock.EXTRA_MESSAGE, label).putExtra(AlarmClock.EXTRA_SKIP_UI, true)
        val lines = listOf("At" to time.orEmpty(), "Every" to days.joinToString(", ") { it.replaceFirstChar(Char::uppercase) }, "In" to if (timer > 0) "%d:%02d:%02d".format(Locale.ROOT, timer / 3600, timer / 60 % 60, timer % 60) else "", "Label" to label)
        if (!agreed(screen, if (time != null) "Set this alarm?" else "Start this timer?", lines, if (time != null) "Set" else "Start")) return notDone()
        withContext(Dispatchers.Main) {
            try {
                screen!!.startActivity(intent)
            } catch (e: ActivityNotFoundException) {
                throw Refused(Refused.FAILED, "This phone's clock takes no alarms from other apps")
            }
        }
        return JSONObject().put("done", true)
    }

    private companion object {
        val DAYS = mapOf("mon" to Calendar.MONDAY, "tue" to Calendar.TUESDAY, "wed" to Calendar.WEDNESDAY, "thu" to Calendar.THURSDAY, "fri" to Calendar.FRIDAY, "sat" to Calendar.SATURDAY, "sun" to Calendar.SUNDAY)
    }
}

/** Do Not Disturb. For an app like this Android makes it a rule of the app's own: it ends only what it began. */
class QuietKind : SettingsKind("quiet", "quiet") {
    override fun allowed(context: Context): Boolean = context.getSystemService(NotificationManager::class.java).isNotificationPolicyAccessGranted

    override fun pages(context: Context): List<Intent> = listOf(Intent(Settings.ACTION_NOTIFICATION_POLICY_ACCESS_SETTINGS))

    override suspend fun answer(context: Context, op: String, args: JSONObject, screen: ComponentActivity?): JSONObject {
        if (op == "find") return state(context)
        if (op != "set") tooNew()
        val on = args.getBoolean("on")
        if (!agreed(screen, if (on) "Turn on Do Not Disturb?" else "Turn off Do Not Disturb?", listOf("Until" to if (on) "It is turned off" else ""), if (on) "Turn on" else "Turn off")) return notDone()
        context.getSystemService(NotificationManager::class.java).setInterruptionFilter(if (on) NotificationManager.INTERRUPTION_FILTER_PRIORITY else NotificationManager.INTERRUPTION_FILTER_ALL)
        delay(500)
        return state(context).put("done", true).apply { if (!on && getBoolean("on")) put("note", "It is still on: the person or a schedule turned it on, and only they can end that.") }
    }

    private fun state(context: Context): JSONObject {
        val filter = context.getSystemService(NotificationManager::class.java).currentInterruptionFilter
        val ringer = when (context.getSystemService(AudioManager::class.java).ringerMode) { AudioManager.RINGER_MODE_SILENT -> "silent"; AudioManager.RINGER_MODE_VIBRATE -> "vibrates"; else -> "rings" }
        return JSONObject().put("on", filter != NotificationManager.INTERRUPTION_FILTER_ALL && filter != NotificationManager.INTERRUPTION_FILTER_UNKNOWN).put("phone", ringer)
    }
}

/** What is paired over Bluetooth, and connected now. Before Android 12 no permission of the person's is needed. */
class DevicesKind : PermissionKind("devices", "devices", if (Build.VERSION.SDK_INT >= 31) Manifest.permission.BLUETOOTH_CONNECT else Manifest.permission.BLUETOOTH) {
    override val returnable get() = Build.VERSION.SDK_INT >= 31

    override fun offered(context: Context): Boolean = context.packageManager.hasSystemFeature(PackageManager.FEATURE_BLUETOOTH)

    @android.annotation.SuppressLint("MissingPermission")
    override suspend fun answer(context: Context, op: String, args: JSONObject, screen: ComponentActivity?): JSONObject {
        if (op != "find") unknown()
        val bluetooth = context.getSystemService(BluetoothManager::class.java).adapter ?: throw Refused(Refused.UNSUPPORTED)
        if (!bluetooth.isEnabled) return JSONObject().put("bluetooth", "off").put("devices", JSONArray())
        val connected = mutableSetOf<BluetoothDevice>()
        for (profile in PROFILES) {
            withTimeoutOrNull(1_500) {
                suspendCancellableCoroutine { done ->
                    val listener = object : BluetoothProfile.ServiceListener {
                        override fun onServiceConnected(which: Int, proxy: BluetoothProfile) {
                            runCatching { connected += proxy.connectedDevices }
                            bluetooth.closeProfileProxy(which, proxy)
                            if (done.isActive) done.resume(Unit)
                        }
                        override fun onServiceDisconnected(which: Int) = Unit
                    }
                    if (!runCatching { bluetooth.getProfileProxy(context, listener, profile) }.getOrDefault(false)) done.resume(Unit)
                }
            }
        }
        runCatching { connected += context.getSystemService(BluetoothManager::class.java).getConnectedDevices(BluetoothProfile.GATT) }
        val all = bluetooth.bondedDevices.orEmpty()
        return JSONObject().put("bluetooth", "on").put("devices", JSONArray((all + connected).distinct().map { d ->
            JSONObject().put("name", (if (Build.VERSION.SDK_INT >= 30) d.alias else null) ?: d.name ?: "Without a name").put("kind", KINDS[d.bluetoothClass?.majorDeviceClass] ?: "other").put("connected", d in connected)
        }))
    }

    private companion object {
        val PROFILES = listOfNotNull(BluetoothProfile.HEADSET, BluetoothProfile.A2DP, if (Build.VERSION.SDK_INT >= 33) BluetoothProfile.LE_AUDIO else null)
        val KINDS = mapOf(BluetoothClass.Device.Major.AUDIO_VIDEO to "audio", BluetoothClass.Device.Major.WEARABLE to "wearable", BluetoothClass.Device.Major.COMPUTER to "computer", BluetoothClass.Device.Major.PHONE to "phone", BluetoothClass.Device.Major.PERIPHERAL to "keyboard or mouse", BluetoothClass.Device.Major.HEALTH to "health")
    }
}

/** What the phone says of itself to any app. */
class StatusKind : OpenKind("status", "status") {
    override suspend fun answer(context: Context, op: String, args: JSONObject, screen: ComponentActivity?): JSONObject {
        if (op != "find") tooNew()
        val battery = context.getSystemService(BatteryManager::class.java)
        val net = context.getSystemService(ConnectivityManager::class.java).run { getNetworkCapabilities(activeNetwork) }
        val disk = StatFs(Environment.getDataDirectory().path)
        val calls = context.getSystemService(TelephonyManager::class.java)
        return JSONObject().put("battery_percent", battery.getIntProperty(BatteryManager.BATTERY_PROPERTY_CAPACITY)).put("charging", battery.isCharging)
            .put("battery_saver", context.getSystemService(PowerManager::class.java).isPowerSaveMode)
            .put("network", when {
                net == null -> "none"
                net.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) -> "wifi"
                net.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR) -> "mobile"
                else -> "other"
            }).put("vpn", net?.hasTransport(NetworkCapabilities.TRANSPORT_VPN) == true)
            .put("storage_free_gb", disk.availableBytes / 1_000_000_000).put("storage_total_gb", disk.totalBytes / 1_000_000_000)
            .put("model", "${Build.MANUFACTURER} ${Build.MODEL}").put("android", Build.VERSION.RELEASE).put("security_update", Build.VERSION.SECURITY_PATCH)
            .put("language", Locale.getDefault().toLanguageTag()).put("time_zone", ZoneId.systemDefault().id).apply {
                runCatching { calls.networkOperatorName }.getOrNull()?.takeIf { it.isNotBlank() }?.let { put("operator", it).put("roaming", calls.isNetworkRoaming) }
            }
    }
}

/** Brightness and the like. */
class ScreenKind : SettingsKind("screen", "settings") {
    override fun allowed(context: Context): Boolean = Settings.System.canWrite(context)

    override fun pages(context: Context): List<Intent> = listOf(Intent(Settings.ACTION_MANAGE_WRITE_SETTINGS, ofThisApp(context)), Intent(Settings.ACTION_MANAGE_WRITE_SETTINGS))

    override suspend fun answer(context: Context, op: String, args: JSONObject, screen: ComponentActivity?): JSONObject {
        if (op == "find") return state(context)
        if (op != "set") tooNew()
        fun shown(name: String) = if (!args.has(name)) "" else if (args.getBoolean(name)) "On" else "Off"
        val lines = listOf("Brightness" to if (args.has("brightness")) "${args.getInt("brightness")} %" else "", "Automatic brightness" to shown("auto_brightness"), "Turns off after" to if (args.has("off_after_seconds")) "${args.getInt("off_after_seconds")} seconds" else "", "Automatic rotation" to shown("auto_rotate"))
        if (lines.all { it.second.isEmpty() }) throw Refused(Refused.FAILED, "Nothing to change was given")
        if (!agreed(screen, "Change the screen?", lines, "Change")) return notDone()
        val system = context.contentResolver
        fun put(name: String, value: Int) = Settings.System.putInt(system, name, value)
        if (args.has("brightness")) {
            put(Settings.System.SCREEN_BRIGHTNESS_MODE, Settings.System.SCREEN_BRIGHTNESS_MODE_MANUAL)
            put(Settings.System.SCREEN_BRIGHTNESS, (args.getInt("brightness").coerceIn(1, 100) * 255 / 100).coerceAtLeast(1))
        }
        if (args.has("auto_brightness")) put(Settings.System.SCREEN_BRIGHTNESS_MODE, if (args.getBoolean("auto_brightness")) 1 else 0)
        if (args.has("off_after_seconds")) put(Settings.System.SCREEN_OFF_TIMEOUT, args.getInt("off_after_seconds").coerceIn(15, 1800) * 1000)
        if (args.has("auto_rotate")) put(Settings.System.ACCELEROMETER_ROTATION, if (args.getBoolean("auto_rotate")) 1 else 0)
        return state(context).put("done", true)
    }

    private fun state(context: Context): JSONObject {
        fun of(name: String, usual: Int) = Settings.System.getInt(context.contentResolver, name, usual)
        return JSONObject().put("brightness", of(Settings.System.SCREEN_BRIGHTNESS, 128) * 100 / 255).put("auto_brightness", of(Settings.System.SCREEN_BRIGHTNESS_MODE, 0) == 1)
            .put("off_after_seconds", of(Settings.System.SCREEN_OFF_TIMEOUT, 60_000) / 1000).put("auto_rotate", of(Settings.System.ACCELEROMETER_ROTATION, 1) == 1)
    }
}
