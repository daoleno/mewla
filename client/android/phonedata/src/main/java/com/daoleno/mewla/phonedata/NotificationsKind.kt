package com.daoleno.mewla.phonedata

import android.app.Notification
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.RemoteInput
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.os.Build
import android.os.Bundle
import android.os.SystemClock
import android.provider.Settings
import android.service.notification.NotificationListenerService
import android.service.notification.StatusBarNotification
import androidx.activity.ComponentActivity
import kotlinx.coroutines.delay
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.time.ZoneId
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit

/** What the phone's apps told the person. Mirrors daemon/phonedata/phone.go notificationsTools. */
class NotificationsKind : SettingsKind("notifications", "notifications", lockedSince = 33) {
    override fun allowed(context: Context): Boolean = context.getSystemService(NotificationManager::class.java).isNotificationListenerAccessGranted(NotificationListener.name(context))

    override fun pages(context: Context): List<Intent> = listOfNotNull(
        if (Build.VERSION.SDK_INT >= 30) {
            Intent(Settings.ACTION_NOTIFICATION_LISTENER_DETAIL_SETTINGS).putExtra(Settings.EXTRA_NOTIFICATION_LISTENER_COMPONENT_NAME, NotificationListener.name(context).flattenToString())
        } else null,
        Intent(Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS),
    )

    override suspend fun answer(context: Context, op: String, args: JSONObject, screen: ComponentActivity?): JSONObject = when (op) {
        "find" -> find(context, args)
        "answer" -> reply(context, args, screen)
        "dismiss" -> dismiss(context, args, screen)
        else -> throw Refused(Refused.FAILED, "This Mewla app cannot do that yet; update it")
    }

    /** Android binds the listener by itself, but not always again after the app was updated or put to sleep. */
    private suspend fun listener(context: Context): NotificationListener? {
        if (NotificationListener.current == null) NotificationListenerService.requestRebind(NotificationListener.name(context))
        for (i in 0 until 25) NotificationListener.current?.let { return it } ?: delay(200)
        return null
    }

    private suspend fun find(context: Context, args: JSONObject): JSONObject {
        val zone = ZoneId.systemDefault()
        val listener = listener(context)
        val showing = listener?.showing(context).orEmpty().associateBy { it.id }
        val kept = NotificationStore.of(context).all(System.currentTimeMillis())
        val all = (showing.values + kept.filter { it.id !in showing }).sortedWith(compareByDescending<Note> { it.at }.thenByDescending { it.order })
        val page = Page(args)
        for (note in all) {
            if (args.optBoolean("showing") && note.id !in showing) continue
            if (args.text("app")?.let { !saysAll(it, note.app, note.from) } == true) continue
            if (args.text("query")?.let { !saysAll(it, note.title, note.text) } == true) continue
            page.add(Spot(note.at, note.order)) {
                JSONObject().put("id", note.id).put("app", note.app).put("at", moment(note.at, zone)).put("title", note.title).put("text", note.text).apply {
                    if (note.id in showing) {
                        put("showing", true)
                        if (note.canReply) put("can_reply", true)
                        if (note.buttons.isNotEmpty()) put("buttons", JSONArray(note.buttons))
                    }
                }
            }
        }
        return page.answer("notifications").orWithheld().apply {
            if (listener == null) put("late", "Android has not handed Mewla the phone's notifications since it was last opened or updated. These are the ones from before; opening Mewla on the phone usually brings the rest.")
        }
    }

    private suspend fun shown(context: Context, id: String): Pair<NotificationListener, StatusBarNotification> {
        val listener = listener(context) ?: throw Refused(Refused.FAILED, "The phone does not hand Mewla its notifications right now; opening Mewla on it usually helps")
        val one = listener.find(id) ?: throw Refused(Refused.FAILED, "That notification does not show on the phone any more")
        return listener to one
    }

    private suspend fun reply(context: Context, args: JSONObject, screen: ComponentActivity?): JSONObject {
        val (_, one) = shown(context, args.getString("id"))
        val note = Note.of(context, one) ?: throw Refused(Refused.FAILED, "That notification cannot be answered")
        val text = args.text("text")
        val button = args.text("button")
        if ((text == null) == (button == null)) throw Refused(Refused.FAILED, "Give either text or one of its buttons")
        val actions = one.notification.actions.orEmpty()
        val action = (if (text != null) actions.find { it.takesText() } else actions.find { it.title?.toString() == button })
            ?: throw Refused(Refused.FAILED, if (text != null) "That notification takes no reply" else "That notification has no button $button")
        val lines = listOf("App" to note.app, "Notification" to listOf(note.title, note.text.take(300)).filter { it.isNotBlank() }.joinToString("\n"), "Reply" to text.orEmpty(), "Button" to button.orEmpty())
        if (!agreed(screen, if (text != null) "Send this reply?" else "Press this button?", lines, if (text != null) "Send" else "Press")) return notDone()
        val filled = Intent()
        if (text != null) {
            val inputs = action.remoteInputs.filter { it.allowFreeFormInput }.toTypedArray()
            RemoteInput.addResultsToIntent(inputs, filled, Bundle().apply { inputs.forEach { putCharSequence(it.resultKey, text) } })
        }
        try {
            action.actionIntent.send(screen!!, 0, filled)
        } catch (e: PendingIntent.CanceledException) {
            throw Refused(Refused.FAILED, "The app took that notification back meanwhile; nothing was sent")
        }
        return JSONObject().put("done", true)
    }

    private suspend fun dismiss(context: Context, args: JSONObject, screen: ComponentActivity?): JSONObject {
        val ids = args.getJSONArray("ids").let { list -> (0 until list.length()).map { list.getString(it) } }.distinct()
        val listener = listener(context) ?: throw Refused(Refused.FAILED, "The phone does not hand Mewla its notifications right now; opening Mewla on it usually helps")
        val found = ids.mapNotNull(listener::find)
        if (found.isEmpty()) throw Refused(Refused.FAILED, "Those notifications do not show on the phone any more")
        val names = found.mapNotNull { Note.of(context, it) }.joinToString("\n") { "${it.app}: ${it.title}" }
        if (!agreed(screen, if (found.size == 1) "Clear this notification?" else "Clear ${found.size} notifications?", listOf("From the phone's screen" to names), "Clear")) return notDone()
        listener.cancelNotifications(found.map { it.key }.toTypedArray())
        return JSONObject().put("done", true).put("cleared", found.size)
    }
}

private fun Notification.Action.takesText(): Boolean = actionIntent != null && remoteInputs?.any { it.allowFreeFormInput } == true

/** One notification as the computer gets it. [order] keeps those of one moment apart. */
data class Note(val key: String, val at: Long, val app: String, val from: String, val title: String, val text: String, val canReply: Boolean = false, val buttons: List<String> = emptyList()) {
    val id: String get() = java.lang.Long.toString(hash and Long.MAX_VALUE, 36)
    val order: Long get() = hash and 0xffffff

    private val hash: Long get() = key.fold(1125899906842597L) { h, c -> 31 * h + c.code }

    companion object {
        /** Null for one that is no news: Mewla's own, a call or download under way, a group's cover. */
        fun of(context: Context, one: StatusBarNotification): Note? {
            val n = one.notification
            if (one.packageName == context.packageName || one.isOngoing || n.flags and Notification.FLAG_GROUP_SUMMARY != 0) return null
            val extras = n.extras
            val title = extras.getCharSequence(Notification.EXTRA_TITLE)?.toString().orEmpty()
            @Suppress("DEPRECATION")
            val messages = Notification.MessagingStyle.Message.getMessagesFromBundleArray(extras.getParcelableArray(Notification.EXTRA_MESSAGES)).orEmpty()
            val text = if (messages.isNotEmpty()) messages.takeLast(10).joinToString("\n") { m -> listOfNotNull(sender(m)?.takeIf { it != title }, m.text).joinToString(": ") }
            else (extras.getCharSequence(Notification.EXTRA_BIG_TEXT) ?: extras.getCharSequence(Notification.EXTRA_TEXT) ?: extras.getCharSequenceArray(Notification.EXTRA_TEXT_LINES)?.joinToString("\n")).toString().takeIf { it != "null" }.orEmpty()
            if (title.isBlank() && text.isBlank()) return null
            val app = runCatching { context.packageManager.run { getApplicationLabel(getApplicationInfo(one.packageName, 0)).toString() } }.getOrDefault(one.packageName)
            val actions = n.actions.orEmpty()
            return Note(one.key, one.postTime, app, one.packageName, title.take(300), text.take(2000), actions.any { it.takesText() }, actions.filter { !it.takesText() }.mapNotNull { it.title?.toString()?.takeIf(String::isNotBlank) })
        }

        private fun sender(m: Notification.MessagingStyle.Message): String? = m.senderPerson?.name?.toString()
    }
}

/** Those of the last day, on this phone alone, while the person has the kind connected: what was swiped away is still "what did I miss". */
class NotificationStore(private val file: File) {
    private val next = File(file.path + ".next")
    private val notes: MutableList<Note> = runCatching {
        val list = JSONArray(file.readText())
        (0 until list.length()).map { list.getJSONObject(it) }.map { Note(it.getString("key"), it.getLong("at"), it.getString("app"), it.getString("from"), it.getString("title"), it.getString("text")) }.toMutableList()
    }.getOrElse { mutableListOf() }

    @Synchronized
    fun add(note: Note) {
        // An app says the same again, or a chat with one message more: the newer one says it all.
        notes.removeAll { it.key == note.key && it.text in note.text }
        notes += note
        // One that changes all the time (a delivery, a score) does not push the others out.
        val same = notes.filter { it.key == note.key }
        if (same.size > MOST_OF_ONE) notes.remove(same.first())
        prune(note.at)
    }

    @Synchronized
    fun all(now: Long): List<Note> {
        prune(now)
        // One key may have said several things; each has its own row, and only the last may still show.
        return notes.groupBy { it.key }.flatMap { (_, same) -> same.sortedBy { it.at }.let { list -> list.dropLast(1).mapIndexed { i, n -> n.copy(key = "${n.key}#$i") } + list.last() } }
    }

    private fun prune(now: Long) {
        notes.removeAll { it.at < now - DAY }
        while (notes.size > MOST) notes.removeAt(0)
    }

    @Synchronized
    fun write() {
        if (notes.isEmpty()) return forget()
        val text = JSONArray(notes.map { JSONObject().put("key", it.key).put("at", it.at).put("app", it.app).put("from", it.from).put("title", it.title).put("text", it.text) }).toString()
        next.writeText(text)
        next.renameTo(file)
    }

    @Synchronized
    fun forget() {
        notes.clear()
        file.delete()
        next.delete() // left when the process ended while it was written
    }

    companion object {
        private const val DAY = 24 * 3_600_000L
        private const val MOST = 500
        private const val MOST_OF_ONE = 20
        private var store: NotificationStore? = null

        @Synchronized
        fun of(context: Context): NotificationStore = store ?: NotificationStore(File(context.noBackupFilesDir, "phone-notifications.json")).also { store = it }
    }
}

/** Android's own line to every notification, once the person switched it on in its settings. It keeps nothing unless the kind is connected. */
class NotificationListener : NotificationListenerService() {
    private val writer = Executors.newSingleThreadScheduledExecutor { Thread(it, "mewla-notifications").apply { isDaemon = true } }
    @Volatile private var writing = false
    private var wroteAt = 0L

    override fun onCreate() {
        super.onCreate()
        PhoneData.init(this)
    }

    override fun onListenerConnected() {
        current = this
        if (!PhoneData.inUse("notifications")) return rest()
        runCatching { activeNotifications }.getOrNull()?.forEach(::keep)
    }

    override fun onListenerDisconnected() {
        current = null
    }

    override fun onDestroy() {
        if (current === this) current = null
        writer.shutdown()
        super.onDestroy()
    }

    /** Until Android has ended the service, a moment later, a second time is refused with an exception. */
    private fun rest() {
        runCatching { requestUnbind() }
    }

    override fun onNotificationPosted(sbn: StatusBarNotification) = keep(sbn)

    private fun keep(one: StatusBarNotification) {
        if (!PhoneData.inUse("notifications")) return
        NotificationStore.of(this).add(Note.of(this, one) ?: return)
        if (writing || writer.isShutdown) return
        writing = true
        val wait = maxOf(SOON_MS, wroteAt + APART_MS - SystemClock.elapsedRealtime())
        writer.schedule({
            writing = false
            wroteAt = SystemClock.elapsedRealtime()
            if (PhoneData.inUse("notifications")) NotificationStore.of(this).write()
        }, wait, TimeUnit.MILLISECONDS)
    }

    fun showing(context: Context): List<Note> = runCatching { activeNotifications }.getOrNull().orEmpty().mapNotNull { Note.of(context, it) }

    fun find(id: String): StatusBarNotification? = runCatching { activeNotifications }.getOrNull().orEmpty().find { Note.of(this, it)?.id == id }

    companion object {
        private const val SOON_MS = 3_000L
        /** The whole day is written each time. */
        private const val APART_MS = 60_000L

        /** Bound by the system right now. */
        @Volatile var current: NotificationListener? = null

        /** Android brings every notification only while a computer uses them. */
        fun settle(context: Context) {
            // Also while [current] is there: it may be on its way out. Android ignores it for one that stays.
            if (PhoneData.inUse("notifications")) runCatching { requestRebind(name(context)) } else current?.rest()
        }

        fun name(context: Context) = ComponentName(context, NotificationListener::class.java)
    }
}
