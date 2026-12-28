package com.daoleno.mewla.phonedata

import android.app.AlarmManager
import android.app.NotificationManager
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.media.AudioManager
import android.media.MediaMetadata
import android.media.session.MediaController
import android.media.session.MediaSessionManager
import android.media.session.PlaybackState
import android.provider.AlarmClock
import android.provider.Settings
import androidx.activity.ComponentActivity
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.time.ZoneId
import java.util.Calendar
import java.util.Locale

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
        if (op != "press") unknown()
        val named = args.text("app")?.let { app -> all.filter { saysAll(app, it.app, it.from) } } ?: all
        val one = named.firstOrNull { it.control.playbackState?.state == PlaybackState.STATE_PLAYING } ?: named.firstOrNull() ?: throw Refused(Refused.FAILED, "Nothing plays on the phone")
        val button = args.getString("button")
        val label = mapOf("play" to "Play", "pause" to "Pause", "next" to "Next", "previous" to "Previous")[button] ?: unknown()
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
        if (op == "find") return next(context)
        if (op != "set") unknown()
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
        delay(1_500) // Android knows the next alarm once the clock app has set it
        return next(context).put("done", true).put("note", "Handed to the phone's clock app, which does not say whether it took it.")
    }

    private fun next(context: Context): JSONObject =
        JSONObject().put("next", context.getSystemService(AlarmManager::class.java).nextAlarmClock?.let { moment(it.triggerTime, ZoneId.systemDefault()) } ?: JSONObject.NULL)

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
        if (op != "set") unknown()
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
