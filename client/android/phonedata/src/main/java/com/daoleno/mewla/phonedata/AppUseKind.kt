package com.daoleno.mewla.phonedata

import android.app.AppOpsManager
import android.app.usage.UsageEvents
import android.app.usage.UsageStatsManager
import android.content.Context
import android.content.Intent
import android.os.Build
import android.os.Process
import android.provider.Settings
import androidx.activity.ComponentActivity
import org.json.JSONArray
import org.json.JSONObject
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId

/** Which apps were used and how long. Mirrors daemon/phonedata/phone.go appUseTools. */
class AppUseKind : SettingsKind("app_use", "use", lockedSince = 35) {
    @Suppress("DEPRECATION")
    override fun allowed(context: Context): Boolean = context.getSystemService(AppOpsManager::class.java).run {
        if (Build.VERSION.SDK_INT >= 29) unsafeCheckOpNoThrow(AppOpsManager.OPSTR_GET_USAGE_STATS, Process.myUid(), context.packageName) else checkOpNoThrow(AppOpsManager.OPSTR_GET_USAGE_STATS, Process.myUid(), context.packageName)
    } == AppOpsManager.MODE_ALLOWED

    override fun pages(context: Context): List<Intent> = listOf(Intent(Settings.ACTION_USAGE_ACCESS_SETTINGS, ofThisApp(context)), Intent(Settings.ACTION_USAGE_ACCESS_SETTINGS))

    override suspend fun answer(context: Context, op: String, args: JSONObject, screen: ComponentActivity?): JSONObject {
        if (op != "find") throw Refused(Refused.FAILED, "This Mewla app cannot do that yet; update it")
        val zone = ZoneId.systemDefault()
        val today = LocalDate.now(zone)
        val to = minOf(args.day("to") ?: today, today)
        val from = args.day("from") ?: to
        val now = System.currentTimeMillis()
        // An app may have been in front since before the first day began.
        val read = events(context, maxOf(from, to.minusDays(MOST_DAYS)).minusDays(1).atStartOfDay(zone).toInstant().toEpochMilli(), minOf(now, to.plusDays(1).atStartOfDay(zone).toInstant().toEpochMilli()))
        val use = useByDay(read, zone, minOf(now, to.plusDays(1).atStartOfDay(zone).toInstant().toEpochMilli()))
        val known = read.firstOrNull()?.let { Instant.ofEpochMilli(it.at).atZone(zone).toLocalDate() }
        val home = context.packageManager.resolveActivity(Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_HOME), 0)?.activityInfo?.packageName
        val names = HashMap<String, String>()
        fun name(app: String) = names.getOrPut(app) { runCatching { context.packageManager.run { getApplicationLabel(getApplicationInfo(app, 0)).toString() } }.getOrDefault(app) }
        val days = JSONArray()
        for (day in generateSequence(from) { it.plusDays(1) }.takeWhile { it <= to }) {
            val one = use[day] ?: continue
            val apps = one.apps.filterKeys { it != home }.filter { (app, _) -> args.text("app")?.let { saysAll(it, name(app), app) } ?: true }.entries.sortedByDescending { it.value.ms }
            days.put(
                JSONObject().put("date", day.toString()).put("minutes", apps.sumOf { it.value.ms } / 60_000).put("unlocks", one.unlocks).put(
                    "apps",
                    JSONArray(apps.take(args.optInt("apps", 15).coerceIn(1, 100)).map { (app, used) -> JSONObject().put("app", name(app)).put("package", app).put("minutes", used.ms / 60_000).put("opened", used.opened) }),
                ),
            )
        }
        return JSONObject().put("days", days).apply {
            if (to == today) put("today_so_far", true)
            if (known == null || known > from) put("known_from", known?.toString() ?: JSONObject.NULL)
        }
    }

    private fun events(context: Context, start: Long, end: Long): List<UseEvent> {
        val found = mutableListOf<UseEvent>()
        val read = context.getSystemService(UsageStatsManager::class.java).queryEvents(start, end) ?: return found
        val event = UsageEvents.Event()
        while (read.hasNextEvent()) {
            read.getNextEvent(event)
            val what = when (event.eventType) {
                UsageEvents.Event.ACTIVITY_RESUMED -> UseEvent.What.FRONT
                UsageEvents.Event.ACTIVITY_PAUSED -> UseEvent.What.LEFT
                UsageEvents.Event.SCREEN_NON_INTERACTIVE, UsageEvents.Event.DEVICE_SHUTDOWN -> UseEvent.What.DARK
                UsageEvents.Event.KEYGUARD_HIDDEN -> UseEvent.What.UNLOCKED
                else -> continue
            }
            found += UseEvent(event.timeStamp, what, event.packageName.orEmpty())
        }
        return found
    }

    private companion object {
        /** Android forgets the single events sooner; a longer question is answered with what there is. */
        const val MOST_DAYS = 31L
    }
}

data class UseEvent(val at: Long, val what: What, val app: String = "") {
    enum class What { FRONT, LEFT, DARK, UNLOCKED }
}

class Used(var ms: Long = 0, var opened: Int = 0)

class DayUse(val apps: MutableMap<String, Used> = HashMap(), var unlocks: Int = 0)

/**
 * Adds up what was in front, by day of [zone]; an hour over midnight belongs to both days. Going from one page of an app
 * to the next is not opening it again. [until]: what is in front at the end was so until then.
 */
fun useByDay(events: List<UseEvent>, zone: ZoneId, until: Long): Map<LocalDate, DayUse> {
    val days = HashMap<LocalDate, DayUse>()
    fun day(at: Long) = days.getOrPut(Instant.ofEpochMilli(at).atZone(zone).toLocalDate()) { DayUse() }
    fun add(app: String, from: Long, to: Long) {
        var start = from
        while (start < to) {
            val midnight = Instant.ofEpochMilli(start).atZone(zone).toLocalDate().plusDays(1).atStartOfDay(zone).toInstant().toEpochMilli()
            val end = minOf(to, midnight)
            day(start).apps.getOrPut(app) { Used() }.ms += end - start
            start = end
        }
    }
    var front: String? = null
    var since = 0L
    var last: String? = null
    for (e in events.sortedBy { it.at }) {
        when (e.what) {
            UseEvent.What.FRONT -> {
                if (front != e.app) {
                    front?.let { add(it, since, e.at) }
                    front = e.app
                    since = e.at
                }
                if (last != e.app) day(e.at).apps.getOrPut(e.app) { Used() }.opened++
                last = e.app
            }
            UseEvent.What.LEFT -> if (front == e.app) {
                add(e.app, since, e.at)
                front = null
            }
            UseEvent.What.DARK -> {
                front?.let { add(it, since, e.at) }
                front = null
                last = null
            }
            UseEvent.What.UNLOCKED -> day(e.at).unlocks++
        }
    }
    front?.let { add(it, since, until) }
    return days
}
