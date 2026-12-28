package com.daoleno.mewla.phonedata

import android.Manifest
import android.app.Activity
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.PackageManager
import android.os.Build
import android.provider.Telephony.Sms
import android.telephony.SmsManager
import android.telephony.SubscriptionManager
import androidx.activity.ComponentActivity
import androidx.core.content.ContextCompat
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.withTimeoutOrNull
import org.json.JSONObject
import java.time.ZoneId

/** The phone's text messages. Mirrors daemon/phonedata/records.go smsTools. [contacts]: whether names may be shown too. */
class SmsKind(private val contacts: () -> Boolean) : PermissionKind("sms", "messages", Manifest.permission.READ_SMS, Manifest.permission.SEND_SMS) {
    override fun offered(context: Context): Boolean = context.packageManager.hasSystemFeature(PackageManager.FEATURE_TELEPHONY)

    override val lockedSince = 35

    override suspend fun answer(context: Context, op: String, args: JSONObject, screen: ComponentActivity?): JSONObject = when (op) {
        "find" -> find(context, args)
        "send" -> send(screen, args.getString("to"), args.getString("text"))
        else -> unknown()
    }

    private fun find(context: Context, args: JSONObject): JSONObject {
        val zone = ZoneId.systemDefault()
        val days = daysOf(args, zone)
        val names = Names(context, contacts())
        val who = args.text("who")?.let(names::only)
        val page = Page(args)
        val direction = args.optString("direction", "all")
        val kinds = when {
            direction == "received" || args.optBoolean("unread") -> "${Sms.TYPE} = ${Sms.MESSAGE_TYPE_INBOX}"
            direction == "sent" -> "${Sms.TYPE} != ${Sms.MESSAGE_TYPE_INBOX} AND ${Sms.TYPE} != ${Sms.MESSAGE_TYPE_DRAFT}"
            else -> "${Sms.TYPE} != ${Sms.MESSAGE_TYPE_DRAFT}"
        } + if (args.optBoolean("unread")) " AND ${Sms.READ} = 0" else ""
        context.contentResolver.query(
            Sms.CONTENT_URI, arrayOf(Sms._ID, Sms.ADDRESS, Sms.DATE, Sms.TYPE, Sms.READ, Sms.BODY),
            "$kinds AND ${Sms.DATE} >= ? AND ${Sms.DATE} <= ?", arrayOf(days.first.toString(), days.last.toString()), "${Sms.DATE} DESC, ${Sms._ID} DESC",
        )?.use { c ->
            while (c.moveToNext()) {
                val other = c.getString(1).orEmpty()
                val body = c.getString(5).orEmpty()
                if (args.text("query")?.let { !saysAll(it, body) } == true) continue
                if (who?.isOne(other) == false) continue
                page.add(Spot(c.getLong(2), c.getLong(0))) {
                    val received = c.getInt(3) == Sms.MESSAGE_TYPE_INBOX
                    JSONObject().put("at", moment(c.getLong(2), zone)).put(if (received) "from" else "to", other).put("text", body.take(TEXT)).apply {
                        names.of(other)?.let { put("name", it) }
                        if (received && c.getInt(4) == 0) put("unread", true)
                        if (c.getInt(3) == Sms.MESSAGE_TYPE_FAILED) put("failed", true)
                    }
                }
            }
        } ?: throw Refused(Refused.FAILED, "The phone's messages could not be read")
        return page.answer("messages").orWithheld().codesHeldBack()
    }

    private suspend fun send(screen: ComponentActivity?, to: String, text: String): JSONObject {
        oneNumber(to)
        // Before the question: a yes that cannot be kept is not asked for.
        val sim = SubscriptionManager.getDefaultSmsSubscriptionId()
        if (sim == SubscriptionManager.INVALID_SUBSCRIPTION_ID) {
            throw Refused(Refused.FAILED, "Nothing was sent: the phone has no SIM set for messages. With two SIMs, the person chooses one in the phone's settings, under SIMs.")
        }
        val name = screen?.let { Names(it, contacts()).beside(to) }
        if (!agreed(screen, "Send this SMS?", listOf("To" to listOfNotNull(name, to).joinToString("\n"), "Message" to text), "Send")) return notDone()
        mayAct(screen!!)
        @Suppress("DEPRECATION")
        val sms = if (Build.VERSION.SDK_INT >= 31) screen.getSystemService(SmsManager::class.java).createForSubscriptionId(sim) else SmsManager.getSmsManagerForSubscriptionId(sim)
        val parts = sms.divideMessage(text)
        val results = Channel<Int>(Channel.UNLIMITED)
        val action = "${screen.packageName}.SMS_SENT.${System.nanoTime()}"
        val heard = object : BroadcastReceiver() {
            override fun onReceive(context: Context, intent: Intent) {
                results.trySend(resultCode)
            }
        }
        ContextCompat.registerReceiver(screen.applicationContext, heard, IntentFilter(action), ContextCompat.RECEIVER_NOT_EXPORTED)
        try {
            val told = parts.indices.map { PendingIntent.getBroadcast(screen, it, Intent(action).setPackage(screen.packageName), PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_ONE_SHOT) }
            sms.sendMultipartTextMessage(to, null, parts, ArrayList(told), null)
            val sent = withTimeoutOrNull(SENT_MS) { parts.map { results.receive() } }
            val answer = JSONObject().put("done", true)
            if (sent == null) return answer.put("note", "Handed to the phone, which has not said yet that it went out.")
            if (sent.any { it != Activity.RESULT_OK }) throw Refused(Refused.FAILED, "The phone could not send it. It is in the phone's messages, marked as not sent.")
            return answer
        } finally {
            screen.applicationContext.unregisterReceiver(heard)
        }
    }

    private companion object {
        const val TEXT = 2000
        const val SENT_MS = 25_000L
    }
}
