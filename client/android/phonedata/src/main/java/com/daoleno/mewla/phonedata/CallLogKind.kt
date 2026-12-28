package com.daoleno.mewla.phonedata

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import android.provider.CallLog.Calls
import androidx.activity.ComponentActivity
import org.json.JSONObject
import java.time.ZoneId

/** The phone's call log. Mirrors daemon/phonedata/records.go callLogTools. */
class CallLogKind(private val contacts: () -> Boolean) : PermissionKind("call_log", "calls", Manifest.permission.READ_CALL_LOG) {
    override fun offered(context: Context): Boolean = context.packageManager.hasSystemFeature(PackageManager.FEATURE_TELEPHONY)

    override suspend fun answer(context: Context, op: String, args: JSONObject, screen: ComponentActivity?): JSONObject {
        if (op != "find") unknown()
        val zone = ZoneId.systemDefault()
        val days = daysOf(args, zone)
        val names = Names(context, contacts())
        val who = args.text("who")?.let(names::only)
        val page = Page(args)
        val wanted = args.optString("kind", "all")
        context.contentResolver.query(
            Calls.CONTENT_URI, arrayOf(Calls._ID, Calls.NUMBER, Calls.DATE, Calls.TYPE, Calls.DURATION, Calls.CACHED_NAME, Calls.NUMBER_PRESENTATION),
            "${Calls.DATE} >= ? AND ${Calls.DATE} <= ?", arrayOf(days.first.toString(), days.last.toString()), "${Calls.DATE} DESC, ${Calls._ID} DESC",
        )?.use { c ->
            while (c.moveToNext()) {
                val kind = KINDS[c.getInt(3)] ?: "other"
                if (wanted != "all" && wanted != kind) continue
                val number = c.getString(1).orEmpty()
                val name = c.getString(5)?.takeIf { it.isNotBlank() }
                if (who?.isOne(number, name) == false) continue
                page.add(Spot(c.getLong(2), c.getLong(0))) {
                    JSONObject().put("at", moment(c.getLong(2), zone)).put("kind", kind).put("seconds", c.getLong(4)).apply {
                        if (c.getInt(6) == Calls.PRESENTATION_ALLOWED && number.isNotEmpty()) put("number", number) else put("hidden", true)
                        (name ?: names.of(number))?.let { put("name", it) }
                    }
                }
            }
        } ?: throw Refused(Refused.FAILED, "The phone's call log could not be read")
        return page.answer("calls").orWithheld()
    }

    private companion object {
        val KINDS = mapOf(Calls.INCOMING_TYPE to "incoming", Calls.OUTGOING_TYPE to "outgoing", Calls.MISSED_TYPE to "missed", Calls.REJECTED_TYPE to "rejected", Calls.BLOCKED_TYPE to "blocked", Calls.VOICEMAIL_TYPE to "voicemail", Calls.ANSWERED_EXTERNALLY_TYPE to "incoming")
    }
}
