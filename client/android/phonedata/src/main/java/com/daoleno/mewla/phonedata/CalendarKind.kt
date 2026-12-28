package com.daoleno.mewla.phonedata

import android.Manifest
import android.content.ContentUris
import android.content.ContentValues
import android.content.Context
import android.provider.CalendarContract.Attendees
import android.provider.CalendarContract.Calendars
import android.provider.CalendarContract.Events
import android.provider.CalendarContract.Instances
import android.provider.CalendarContract.Reminders
import androidx.activity.ComponentActivity
import org.json.JSONArray
import org.json.JSONObject
import java.time.LocalDate
import java.time.ZoneId
import java.time.temporal.ChronoUnit
import java.util.Locale

/** The calendars the phone shows, whichever account they are of. Mirrors daemon/phonedata/records.go calendarTools. */
class CalendarKind : PermissionKind("calendar", "events", Manifest.permission.READ_CALENDAR, Manifest.permission.WRITE_CALENDAR) {
    override suspend fun answer(context: Context, op: String, args: JSONObject, screen: ComponentActivity?): JSONObject = when (op) {
        "find" -> find(context, args)
        "save" -> save(screen, args)
        "delete" -> delete(screen, args.getString("id").toLong())
        else -> unknown()
    }

    private class Shown(val id: Long, val name: String, val account: String, val main: Boolean, val writable: Boolean)

    /** One event of one day; a repeating one has a row for each time. */
    private class Row(val id: Long, val time: EventTime, val title: String, val place: String, val notes: String, val calendar: String, val repeats: Boolean, val status: String?)

    private fun calendars(context: Context): List<Shown> {
        val found = mutableListOf<Shown>()
        context.contentResolver.query(
            Calendars.CONTENT_URI, arrayOf(Calendars._ID, Calendars.CALENDAR_DISPLAY_NAME, Calendars.ACCOUNT_NAME, Calendars.IS_PRIMARY, Calendars.CALENDAR_ACCESS_LEVEL, Calendars.OWNER_ACCOUNT),
            "${Calendars.VISIBLE} = 1", null, null,
        )?.use { c ->
            while (c.moveToNext()) {
                val main = c.getInt(3) == 1 || (c.getString(2) != null && c.getString(2) == c.getString(5))
                found += Shown(c.getLong(0), c.getString(1).orEmpty(), c.getString(2).orEmpty(), main, c.getInt(4) >= Calendars.CAL_ACCESS_CONTRIBUTOR)
            }
        }
        return found
    }

    private fun find(context: Context, args: JSONObject): JSONObject {
        val zone = ZoneId.systemDefault()
        val from = args.day("from") ?: args.day("to")?.let { minOf(it, LocalDate.now(zone)) } ?: LocalDate.now(zone)
        val to = args.day("to") ?: from.plusDays(6)
        if (ChronoUnit.DAYS.between(from, to) > 400) throw Refused(Refused.FAILED, "Ask for at most 400 days at a time")
        // Whole days are kept in UTC, so a day more on either side is read and what is not of these days is left out.
        val start = from.minusDays(1).atStartOfDay(zone).toInstant().toEpochMilli()
        val end = to.plusDays(2).atStartOfDay(zone).toInstant().toEpochMilli()
        val uri = Instances.CONTENT_URI.buildUpon().let { ContentUris.appendId(it, start); ContentUris.appendId(it, end); it.build() }
        val rows = mutableListOf<Row>()
        context.contentResolver.query(
            uri,
            arrayOf(Instances.EVENT_ID, Instances.BEGIN, Instances.END, Instances.ALL_DAY, Instances.TITLE, Instances.EVENT_LOCATION, Instances.DESCRIPTION, Instances.CALENDAR_DISPLAY_NAME, Instances.RRULE, Instances.STATUS, Instances.SELF_ATTENDEE_STATUS),
            "${Instances.VISIBLE} = 1", null, null,
        )?.use { c ->
            while (c.moveToNext()) {
                val time = EventTime(c.getLong(1), c.getLong(2), c.getInt(3) == 1)
                if (time.lastDay(zone) < from || time.firstDay(zone) > to) continue
                val status = if (c.getInt(9) == Events.STATUS_CANCELED) "cancelled" else ANSWERS[c.getInt(10)]
                val row = Row(c.getLong(0), time, c.getString(4).orEmpty(), c.getString(5).orEmpty(), c.getString(6).orEmpty(), c.getString(7).orEmpty(), !c.getString(8).isNullOrEmpty(), status)
                if (args.text("calendar")?.let { it != row.calendar } == true) continue
                if (args.text("query")?.let { !saysAll(it, row.title, row.place, row.notes) } == true) continue
                rows += row
            }
        } ?: throw Refused(Refused.FAILED, "The phone's calendars could not be read")
        val sorted = rows.sortedWith(compareBy({ it.time.firstDay(zone) }, { !it.time.allDay }, { it.time.start }, { it.id }))
        return paged("events", sorted, args, 100) { row ->
            JSONObject().put("id", row.id.toString()).put("title", row.title).put("start", row.time.startText(zone)).put("end", row.time.endText(zone)).put("calendar", row.calendar).apply {
                if (row.time.allDay) put("all_day", true)
                if (row.place.isNotBlank()) put("place", row.place.take(500))
                if (row.notes.isNotBlank()) put("notes", row.notes.take(NOTES))
                if (row.repeats) put("repeats", true)
                row.status?.let { put("status", it) }
                val guests = guests(context, row.id)
                if (guests.isNotEmpty()) put("guests", JSONArray(guests.take(GUESTS))).put("guest_count", guests.size)
            }
        }.orWithheld().put("from", from.toString()).put("to", to.toString()).put(
            "calendars",
            JSONArray(calendars(context).map { JSONObject().put("name", it.name).put("account", it.account).put("can_change", it.writable).apply { if (it.main) put("main", true) } }),
        )
    }

    private fun guests(context: Context, event: Long): List<String> {
        val found = mutableListOf<String>()
        context.contentResolver.query(Attendees.CONTENT_URI, arrayOf(Attendees.ATTENDEE_NAME, Attendees.ATTENDEE_EMAIL), "${Attendees.EVENT_ID} = $event", null, null)?.use { c ->
            while (c.moveToNext()) found += c.getString(0)?.takeIf { it.isNotBlank() } ?: c.getString(1).orEmpty()
        }
        return found.filter { it.isNotBlank() }.distinct()
    }

    // ---- changing, each time after a yes ---------------------------------------------------------

    private class Kept(val title: String, val time: EventTime, val place: String, val notes: String, val calendar: Long, val repeats: Boolean)

    private fun event(context: Context, id: Long): Kept =
        context.contentResolver.query(
            ContentUris.withAppendedId(Events.CONTENT_URI, id),
            arrayOf(Events.TITLE, Events.DTSTART, Events.DTEND, Events.ALL_DAY, Events.EVENT_LOCATION, Events.DESCRIPTION, Events.CALENDAR_ID, Events.RRULE), "${Events.DELETED} = 0", null, null,
        )?.use { c ->
            if (!c.moveToFirst()) null
            else Kept(c.getString(0).orEmpty(), EventTime(c.getLong(1), maxOf(c.getLong(1), c.getLong(2)), c.getInt(3) == 1), c.getString(4).orEmpty(), c.getString(5).orEmpty(), c.getLong(6), !c.getString(7).isNullOrEmpty())
        } ?: throw Refused(Refused.FAILED, "That event is not on the phone any more")

    private fun changeable(calendars: List<Shown>, id: Long): Shown =
        calendars.find { it.id == id }?.takeIf { it.writable } ?: throw Refused(Refused.FAILED, "That calendar is only shown on this phone and cannot be changed")

    private suspend fun save(screen: ComponentActivity?, args: JSONObject): JSONObject {
        if (screen == null) throw Refused(Refused.OPEN_APP)
        val zone = ZoneId.systemDefault()
        val id = args.text("id")?.toLong()
        val old = id?.let { event(screen, it) }
        val calendars = calendars(screen)
        val named = args.text("calendar")?.let { name -> calendars.find { it.name == name } ?: throw Refused(Refused.FAILED, "This phone shows no calendar named $name") }
        if (old != null && named != null && named.id != old.calendar) throw Refused(Refused.FAILED, "An event cannot be moved to another calendar this way")
        val home = when {
            old != null -> changeable(calendars, old.calendar)
            named != null -> changeable(calendars, named.id)
            else -> calendars.filter { it.writable }.let { all -> all.find { it.main } ?: all.firstOrNull() } ?: throw Refused(Refused.FAILED, "This phone has no calendar that can be changed")
        }
        val (start, end) = args.text("start") to args.text("end")
        val timed = old == null || start != null || end != null
        if (old?.repeats == true && timed) throw Refused(Refused.FAILED, "This event repeats: its time can only be changed in the phone's own calendar app")
        val time = if (timed) EventTime.of(start, end, zone, old?.time) else null
        val title = args.text("title") ?: if (old == null) throw Refused(Refused.FAILED, "An event needs a title") else null
        val reminder = if (args.has("reminder_minutes")) args.getInt("reminder_minutes") else null
        if (listOfNotNull(title, time, args.text("place"), args.text("notes"), reminder).isEmpty()) throw Refused(Refused.FAILED, "Nothing to change was given")

        val locale = Locale.getDefault()
        fun change(before: String?, after: String?): String = if (after == null) "" else if (before.isNullOrBlank() || before == after) after else "$after\n(was $before)"
        val guests = id?.let { guests(screen, it).size } ?: 0
        val lines = listOf(
            "Title" to (if (title != null) change(old?.title, title) else old?.title.orEmpty()),
            "When" to (time?.let { change(old?.time?.shown(zone, locale), it.shown(zone, locale)) } ?: old!!.time.shown(zone, locale)),
            "Repeats" to if (old?.repeats == true) "All of them change" else "",
            "Place" to change(old?.place, args.text("place")),
            "Notes" to change(old?.notes, args.text("notes")),
            "Reminder" to (reminder?.let { if (it == 0) "When it starts" else "$it minutes before" }.orEmpty()),
            "Calendar" to listOf(home.name, home.account).filter { it.isNotBlank() }.distinct().joinToString("\n"),
            "Guests" to if (guests > 0) "$guests, who may be told" else "",
        )
        if (!agreed(screen, if (old == null) "Add this event?" else "Change this event?", lines, if (old == null) "Add" else "Change")) return notDone()
        mayAct(screen)
        val values = ContentValues().apply {
            title?.let { put(Events.TITLE, it) }
            args.text("place")?.let { put(Events.EVENT_LOCATION, it) }
            args.text("notes")?.let { put(Events.DESCRIPTION, it) }
            time?.let {
                put(Events.DTSTART, it.start)
                put(Events.DTEND, it.end)
                put(Events.ALL_DAY, if (it.allDay) 1 else 0)
                put(Events.EVENT_TIMEZONE, if (it.allDay) "UTC" else zone.id)
            }
        }
        val saved = if (id == null) {
            values.put(Events.CALENDAR_ID, home.id)
            screen.contentResolver.insert(Events.CONTENT_URI, values)?.let(ContentUris::parseId) ?: throw Refused(Refused.FAILED, "The phone did not take the event")
        } else {
            if (values.size() > 0 && screen.contentResolver.update(ContentUris.withAppendedId(Events.CONTENT_URI, id), values, null, null) == 0) throw Refused(Refused.FAILED, "That event is not on the phone any more")
            id
        }
        if (reminder != null) {
            screen.contentResolver.delete(Reminders.CONTENT_URI, "${Reminders.EVENT_ID} = $saved", null)
            screen.contentResolver.insert(Reminders.CONTENT_URI, ContentValues().apply {
                put(Reminders.EVENT_ID, saved)
                put(Reminders.MINUTES, reminder)
                put(Reminders.METHOD, Reminders.METHOD_ALERT)
            })
        }
        return JSONObject().put("done", true).put("id", saved.toString())
    }

    private suspend fun delete(screen: ComponentActivity?, id: Long): JSONObject {
        if (screen == null) throw Refused(Refused.OPEN_APP)
        val zone = ZoneId.systemDefault()
        val old = event(screen, id)
        val home = changeable(calendars(screen), old.calendar)
        val guests = guests(screen, id).size
        val lines = listOf(
            "Title" to old.title, "When" to old.time.shown(zone, Locale.getDefault()), "Repeats" to if (old.repeats) "All of them go" else "", "Place" to old.place,
            "Calendar" to home.name, "Guests" to if (guests > 0) "$guests, who may be told" else "",
        )
        if (!agreed(screen, "Delete this event?", lines, "Delete")) return notDone()
        mayAct(screen)
        val deleted = screen.contentResolver.delete(ContentUris.withAppendedId(Events.CONTENT_URI, id), null, null)
        return JSONObject().put("done", deleted > 0)
    }

    private companion object {
        const val NOTES = 1000
        const val GUESTS = 20
        /** What the person answered to an invitation. */
        val ANSWERS = mapOf(Attendees.ATTENDEE_STATUS_DECLINED to "declined", Attendees.ATTENDEE_STATUS_TENTATIVE to "maybe", Attendees.ATTENDEE_STATUS_INVITED to "not answered")
    }
}
