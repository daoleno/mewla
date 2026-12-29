package com.daoleno.mewla.phonedata

import android.app.ActivityManager
import android.app.Service
import android.content.Context
import android.os.Build
import android.os.Process
import android.os.SystemClock
import android.provider.Settings
import android.util.Log
import androidx.activity.ComponentActivity
import com.daoleno.mewla.phone.link.DeviceIdentity
import com.daoleno.mewla.phone.link.DeviceKeys
import com.daoleno.mewla.phone.link.LinkTarget
import com.daoleno.mewla.phone.link.PhoneLink
import kotlinx.coroutines.TimeoutCancellationException
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeout
import org.json.JSONArray
import org.json.JSONObject
import java.time.ZoneId
import java.util.concurrent.Executors
import java.util.concurrent.ScheduledFuture
import java.util.concurrent.TimeUnit

/**
 * The phone's data for the one current computer. Each kind is connected by the person through the system's own sheet,
 * for that computer alone. The signed link to it (`/phone/data`) is up only while Mewla is in front and something is
 * connected; with Mewla closed, the computer's push ([answerAsk]) brings it up for one question and it goes again:
 * no service, no notification, nothing running in between.
 */
object PhoneData {
    private const val TAG = "MewlaPhoneData"
    /** A push's work has to end within 20 s. */
    internal const val ASK_MS = 18_000L
    /** After an answer to a push, how long the link waits for a next question. */
    private const val NEXT_MS = 3_000L
    private const val ANSWER_MS = 22_000L
    /** The network stays about this long for an app that left the front; a question under way ends in it. */
    private const val LEAVE_MS = 4_000L
    /** Then nothing of this app is under way any more, and the system has not yet frozen it (about 10 s). */
    private const val TIDY_MS = 6_500L
    /** How long the system takes to note that a permission is given back; it acts once the process ends. */
    private const val NOTED_MS = 1_500L
    /** A computer says what it knows as soon as the line is up. */
    private const val SAYS_MS = 5_000L

    private lateinit var app: Context
    private lateinit var connections: Connections
    private lateinit var kinds: List<DataKind>
    private val keys by lazy { DeviceKeys.load(app) }
    private val prefs by lazy { app.getSharedPreferences("mewla_phone_data", Context.MODE_PRIVATE) }
    private val timer = Executors.newSingleThreadScheduledExecutor { Thread(it, "mewla-phone-data").apply { isDaemon = true } }

    private val pushes = Pushes()
    private val lock = Object()
    private var link: PhoneLink? = null
    private var target: LinkTarget? = null
    private var foreground = false
    /** Mewla's screen while it is in front: a system question can be shown over it. */
    private var screen: ComponentActivity? = null
    private var asks = 0
    private var working = 0
    private var answeredAt = 0L
    /** Counts the times the line went: what was asked before is no longer waited for. */
    private var line = 0
    private var leaving: ScheduledFuture<*>? = null
    private var tidying: ScheduledFuture<*>? = null
    /** System sheets that are open: what they allowed so far belongs to a kind that is not connected yet. */
    private var sheets = 0
    /** A permission is on its way back to the system: it goes with this process, whatever is connected until then. */
    private var givingBack = false

    /** Told whenever what [status] says may have changed. */
    @Volatile var onChange: (() -> Unit)? = null

    fun init(context: Context) = synchronized(lock) {
        if (::app.isInitialized) return@synchronized
        app = context.applicationContext
        connections = Connections({ prefs.getString("connections", null) }, { prefs.edit().putString("connections", it).commit() })
        // Names beside numbers only while the contacts are connected to the same computer.
        val named = { synchronized(lock) { target?.daemonId }?.let { "contacts" in connections.of(it) } == true }
        kinds = listOf(
            ContactsKind(), CalendarKind(), LocationKind(), NotificationsKind(), AppUseKind(),
            CallingKind(named), AudioKind(), CameraKind(), MicrophoneKind(), NowPlayingKind(), AlarmsKind(), QuietKind(),
        ) + approvedKinds(named) { connections.first("health") }
        target = readTarget()
        Made.keepOnly(Made.folder(app)) { false }
        Assistant.watch(app) { timer.execute { runCatching { assistantChanged() } } }
        Unit
    }

    /** The app's one current computer, or null; [paired] are the ids of every computer this phone is paired with. */
    fun follow(next: LinkTarget?, paired: List<String>) {
        synchronized(lock) {
            val same = link != null && next != null && link?.linkTarget?.sameLink(next) == true
            target = next
            writeTarget(next)
            if (!same) stopLink()
        }
        connections.keep(paired)
        Questions.recheck()
        keepOnlyWhatIsInUse()
        settle()
    }

    /** [activity] came to the front, or left it. */
    fun foreground(activity: ComponentActivity, on: Boolean) {
        synchronized(lock) {
            foreground = on
            screen = activity.takeIf { on }
            leaving?.cancel(false)
            leaving = if (on) null else timer.schedule({ settle() }, LEAVE_MS, TimeUnit.MILLISECONDS)
            tidying?.cancel(false)
            tidying = if (on) null else timer.schedule({ tidy() }, TIDY_MS, TimeUnit.MILLISECONDS)
        }
        if (!on) return
        settle()
        val up = synchronized(lock) { link } ?: return
        up.retryNow()
        // The system's settings may have taken a permission back meanwhile.
        timer.execute { runCatching { up.relayStatus(connected()) } }
    }

    /** Every kind and its state on this phone for the current computer; the page's rows. Reads the system: not on the main thread. */
    fun status(): JSONObject {
        dropWithoutAssistant()
        val computer = synchronized(lock) { target?.daemonId }
        val since = computer?.let(connections::of).orEmpty()
        return JSONObject().put("assistant", Assistant.status(app) ?: JSONObject.NULL).put("computer", computer ?: JSONObject.NULL).put(
            "kinds",
            JSONArray(kinds.map { kind ->
                val access = access(kind)
                val state = when {
                    access.state != "ready" -> access.state
                    kind.name !in since -> "off"
                    access.allowed.isEmpty() -> "taken_back"
                    computer != null && !connections.knows(computer, kind.name) -> "old_computer"
                    else -> "connected"
                }
                JSONObject().put("kind", kind.name).put("state", state).put("allowed", JSONArray(access.allowed)).put("background", access.background)
                    .apply { if (access.onlyOpen) put("only_open", true) }
            }),
        )
    }

    /** The person tapped Connect (or Allow again): the system's sheet, then connected for the current computer. */
    suspend fun connect(activity: ComponentActivity, name: String): JSONObject {
        val kind = kind(name)
        ownScreen(activity)
        val computer = synchronized(lock) { target?.daemonId } ?: throw Refused(Refused.FAILED, "Choose a computer first")
        synchronized(lock) {
            if (givingBack) throw Refused(Refused.FAILED, "Android is still taking back the permission from before. Leave Mewla for ten seconds, then connect again.")
        }
        if (kind.access(app).state == Access.ASSISTANT) throw Refused(Refused.FAILED, "Choose Mewla as the default assistant first")
        // Allowed already (another computer has it): the sheet would show nothing, so the tap itself connects.
        holding { if (kind.access(app).allowed.isEmpty()) kind.ask(activity) }
        if (kind.access(app).allowed.isNotEmpty()) {
            ownScreen(activity)
            connections.connect(computer, name, System.currentTimeMillis())
            Log.i(TAG, "$name connected")
            keepOnlyWhatIsInUse()
            news()
        }
        return status()
    }

    /** While [work] has another app's page in front of Mewla, Mewla is not left. */
    internal suspend fun <T> holding(work: suspend () -> T): T {
        synchronized(lock) { sheets++ }
        try {
            return work()
        } finally {
            synchronized(lock) { sheets-- }
        }
    }

    /** An agent that uses the phone does so on a screen of its own: Mewla opened there connects nothing. */
    private fun ownScreen(activity: ComponentActivity) {
        if (!onOwnScreen(activity)) throw Refused(Refused.FAILED, "Only a tap on the phone's own screen connects this.")
    }

    /** The person tapped Disconnect here: the computer deletes its copy, and with the last computer the system's permission goes back once Mewla is left ([tidy]). */
    fun disconnect(name: String): JSONObject {
        val computer = synchronized(lock) { target?.daemonId } ?: return status()
        drop(computer, listOf(name))
        return status()
    }

    /** Whether something is kept here for [name]: a computer has it and is not turned off. */
    fun inUse(name: String): Boolean = synchronized(lock) { ::connections.isInitialized && connections.inUse(name) }

    internal fun later(ms: Long, work: () -> Unit) {
        timer.schedule({ runCatching(work) }, ms, TimeUnit.MILLISECONDS)
    }

    fun look(name: String): JSONObject = runBlocking { withTimeout(ANSWER_MS) { kind(name).look(app) } }

    fun open(activity: ComponentActivity, name: String, page: String, of: String?) = kind(name).open(activity, page, of)

    /**
     * The computer asks while Mewla is closed (its push): the link comes up, answers what is asked and goes. Blocks up
     * to [ASK_MS]: on [AskService]'s thread, never the push service's own, which has the calendar's alerts to bring.
     */
    fun answerAsk() {
        dropWithoutAssistant()
        synchronized(lock) {
            if (!wanted()) return
            asks++
            answeredAt = 0
        }
        try {
            settle()
            synchronized(lock) { link }?.retryNow()
            val end = SystemClock.elapsedRealtime() + ASK_MS
            synchronized(lock) {
                while (true) {
                    val now = SystemClock.elapsedRealtime()
                    val until = if (answeredAt > 0 && working == 0) minOf(end, answeredAt + NEXT_MS) else end
                    if (now >= until || link == null) break
                    lock.wait(until - now)
                }
            }
        } finally {
            synchronized(lock) {
                asks--
                // The computer may have turned the last kind off just now.
                if (!foreground && asks == 0) tidying = timer.schedule({ tidy() }, TIDY_MS, TimeUnit.MILLISECONDS)
            }
            settle()
        }
    }

    /** While [service] handles a push, Mewla is not ended ([end]): a calendar alert may be in it. */
    fun handling(service: Service, push: () -> Unit) = pushes.handling(service.javaClass.name, push)

    // ---- the link ------------------------------------------------------------------------------

    /** Something is connected to the current computer, or it has yet to hear that nothing is. */
    private fun wanted(): Boolean = target?.daemonId?.let { connections.of(it).isNotEmpty() || connections.owesNews(it) } == true

    /** Brings the link up or down as it is needed now. */
    private fun settle() {
        val next = synchronized(lock) {
            if (!::app.isInitialized) return
            val needed = wanted() && (foreground || asks > 0 || working > 0)
            if (!needed) return stopLink()
            if (link != null) return
            PhoneLink(target ?: return, host).also { link = it }
        }
        next.start()
    }

    private fun stopLink() {
        link?.stop()
        link = null
        lock.notifyAll()
    }

    private fun news() {
        settle()
        val up = synchronized(lock) { link }
        if (up != null) timer.execute { runCatching { up.relayStatus(connected()) } }
        onChange?.invoke()
    }

    /** What is connected to the current computer, as the link says it. */
    private fun states(): List<KindState> {
        val since = synchronized(lock) { target?.daemonId }?.let(connections::of).orEmpty()
        return kinds.filter { it.name in since }.map { kind ->
            val access = access(kind)
            KindState(kind.name, since.getValue(kind.name), access.allowed, access.background)
        }
    }

    private fun connected(): JSONObject = DataFrames.kinds(states())

    private val host = object : PhoneLink.Host {
        override val purpose get() = DataFrames.PURPOSE
        override fun identity(): DeviceIdentity? = keys?.identity()
        override fun hello(): JSONObject = DataFrames.hello(deviceName(), Build.VERSION.SDK_INT, version(), ZoneId.systemDefault().id, states())
        override fun status(): JSONObject = connected()
        override fun stateKey(status: JSONObject): String = status.toString()
        override fun stateFrame(status: JSONObject): JSONObject {
            // Said on an open link: the computer knows now, also when it is nothing.
            synchronized(lock) { target?.daemonId }?.let(connections::told)
            return status
        }

        override fun onFrame(frame: JSONObject) {
            val computer = synchronized(lock) { target?.daemonId } ?: return
            if (frame.optString("type") == "computer") return heard(computer, frame)
            if (frame.optString("type") != "disconnect") return
            val names = frame.optJSONArray("kinds") ?: return
            drop(computer, (0 until names.length()).map(names::getString))
        }

        override fun execute(request: JSONObject): JSONObject {
            val id = request.optString("id")
            val name = request.optString("kind")
            synchronized(lock) { working++ }
            try {
                val data = runBlocking { answer(name, request.optJSONObject("args") ?: JSONObject()) }
                Log.i(TAG, "$name answered")
                return DataFrames.answer(id, data)
            } catch (e: Refused) {
                Log.i(TAG, "$name not answered: ${e.code}")
                return DataFrames.refusal(id, e.code, if (e.code == Refused.FAILED) e.message.orEmpty() else "")
            } catch (e: TimeoutCancellationException) {
                return DataFrames.refusal(id, Refused.FAILED, "The phone took too long to read this")
            } catch (e: Exception) {
                Log.w(TAG, "$name not answered: ${e.javaClass.simpleName}")
                return DataFrames.refusal(id, Refused.FAILED, "The phone could not read this")
            } finally {
                synchronized(lock) {
                    working--
                    answeredAt = SystemClock.elapsedRealtime()
                    lock.notifyAll()
                    // Once the answer is on its way out: settle() may close the link.
                    if (!foreground && asks == 0) timer.schedule({ settle() }, NEXT_MS, TimeUnit.MILLISECONDS)
                }
            }
        }

        override fun onState(state: String) {
            Log.i(TAG, "link $state")
            // Said with the link's own lock held, so nothing here may wait for this one's; the line went before that.
            if (state == "connecting") return
            if (state == "online") {
                val computer = synchronized(lock) { target?.daemonId } ?: return
                val since = synchronized(lock) { line }
                // A computer from before this frame says nothing, and knows no more than the kinds of its time.
                timer.schedule({ if (synchronized(lock) { line == since && link != null }) heard(computer, null) }, SAYS_MS, TimeUnit.MILLISECONDS)
                return
            }
            synchronized(lock) { line++ }
            Questions.recheck()
        }
    }

    private suspend fun answer(name: String, args: JSONObject): JSONObject {
        val kind = kinds.find { it.name == name } ?: throw Refused(Refused.UNSUPPORTED)
        val computer = synchronized(lock) { target?.daemonId } ?: throw Refused(Refused.NOT_CONNECTED)
        if (name !in connections.of(computer)) throw Refused(Refused.NOT_CONNECTED)
        val access = kind.access(app)
        if (access.state == Access.ASSISTANT) {
            dropWithoutAssistant()
            throw Refused(Refused.NOT_CONNECTED)
        }
        if (access.state != "ready") throw Refused(Refused.UNSUPPORTED)
        if (access.allowed.isEmpty()) throw Refused(Refused.TAKEN_BACK)
        if (!access.background && !synchronized(lock) { foreground }) throw Refused(Refused.OPEN_APP)
        val since = synchronized(lock) { line }
        val asked = Asked { synchronized(lock) { line == since && link != null && target?.daemonId == computer } && name in connections.of(computer) }
        // Only the phone's own screen asks the person: on another one an agent would answer.
        return withContext(asked) { withTimeout(kind.limitMs(args)) { kind.answer(app, args, synchronized(lock) { screen }?.takeIf(::onOwnScreen)) } }
    }

    /** What the computer says of itself; null: nothing, it is from before it did. */
    private fun heard(computer: String, frame: JSONObject?) {
        if (frame == null && connections.said(computer)) return
        val kinds = frame?.optJSONArray("kinds")?.let { list -> (0 until list.length()).map(list::getString) } ?: listOf("health", "photos")
        val news = connections.known(computer, kinds, frame != null)
        // An older computer does not say that it is off: nothing changes then.
        if (frame?.has("off") == true && connections.turned(computer, frame.optBoolean("off"))) keepOnlyWhatIsInUse()
        if (news) onChange?.invoke()
    }

    private fun drop(computer: String, names: List<String>) {
        val gone = names.filter { connections.disconnect(computer, it) }
        if (gone.isNotEmpty()) dropped(gone)
    }

    private fun dropped(names: List<String>) {
        Questions.recheck()
        keepOnlyWhatIsInUse()
        Log.i(TAG, "${names.joinToString()} disconnected")
        news()
    }

    /** Mewla became the default assistant, or another app did. */
    private fun assistantChanged() {
        dropWithoutAssistant()
        onChange?.invoke()
    }

    /** Mewla is not the default assistant any more: what hung on it is disconnected from every computer, and stays so when it is chosen again. */
    private fun dropWithoutAssistant() {
        val gone = kinds.filter { connections.anywhere(it.name) && access(it).state == Access.ASSISTANT }.map { it.name }.filter(connections::disconnectEverywhere)
        if (gone.isNotEmpty()) dropped(gone)
    }

    /** What the phone itself keeps for a kind goes when no computer uses it any more, and so does the work of keeping it. */
    private fun keepOnlyWhatIsInUse() {
        if (!inUse("notifications")) NotificationStore.of(app).forget()
        NotificationListener.settle(app)
        Made.keepOnly(Made.folder(app), ::inUse)
    }

    /**
     * Gives back the system's permission for every kind no computer has any more, once Mewla is idle behind other apps.
     * Android only notes it and takes the permission when the process ends, however much later that is and whatever was
     * connected again meanwhile; so the process ends right away ([end]), and the next Connect shows the system's sheet.
     */
    private fun tidy() {
        if (busy()) return
        val free = kinds.filter { it.returnable && !connections.anywhere(it.name) && access(it).allowed.isNotEmpty() }
        if (free.isEmpty()) return
        synchronized(lock) {
            if (foreground) return
            givingBack = true
        }
        for (kind in free) {
            Log.i(TAG, "${kind.name} permission given back")
            runCatching { runBlocking { withTimeout(ANSWER_MS) { kind.giveBack(app) } } }
                .onFailure { Log.w(TAG, "${kind.name} permission not given back: ${it.javaClass.simpleName}") }
        }
        // Before Android 13 it is gone at once, or stays: nothing waits for the process then.
        if (Build.VERSION.SDK_INT < 33 || free.all { access(it).allowed.isEmpty() }) synchronized(lock) { givingBack = false }
        else timer.schedule({ end() }, NOTED_MS, TimeUnit.MILLISECONDS)
    }

    private fun end() {
        if (busy()) return // the next time Mewla is left
        if (inUse("notifications")) NotificationStore.of(app).write()
        Log.i(TAG, "ending, so that Android takes the permission back now")
        Process.killProcess(Process.myPid())
    }

    /** Something is under way here, of the phone's data or of the rest of Mewla (Phone use, a live notification, a push). */
    private fun busy(): Boolean {
        if (synchronized(lock) { foreground || asks > 0 || working > 0 || sheets > 0 }) return true
        val system = app.getSystemService(ActivityManager::class.java)
        @Suppress("DEPRECATION") // for an app's own services it still answers
        val ours = system.getRunningServices(Int.MAX_VALUE).filter { it.service.packageName == app.packageName && it.service != NotificationListener.name(app) }
        if (pushes.atWork(ours.map { Running(it.service.className, it.foreground, it.started, it.clientCount) })) return true
        // A bound notification listener counts as work in front for as long as the person allows it, whatever goes on here.
        if (NotificationListener.current != null) return false
        val state = ActivityManager.RunningAppProcessInfo().also(ActivityManager::getMyMemoryState)
        return state.importance < ActivityManager.RunningAppProcessInfo.IMPORTANCE_CACHED
    }

    private fun access(kind: DataKind): Access =
        runCatching { runBlocking { withTimeout(5_000) { kind.access(app) } } }.getOrElse { Access("unsupported") }

    private fun kind(name: String): DataKind = kinds.find { it.name == name } ?: throw Refused(Refused.UNSUPPORTED, "This Mewla has no $name")

    /** What the person calls the phone, as the computer's list of devices has it. */
    private fun deviceName(): String =
        Settings.Global.getString(app.contentResolver, Settings.Global.DEVICE_NAME)?.takeIf { it.isNotBlank() } ?: Build.MODEL.orEmpty()

    private fun version(): String = runCatching { app.packageManager.getPackageInfo(app.packageName, 0).versionName }.getOrNull().orEmpty()

    // ---- the computer, kept for a push that starts the app -------------------------------------

    private fun writeTarget(t: LinkTarget?) {
        val edit = prefs.edit()
        if (t == null) edit.remove("target")
        else edit.putString("target", JSONObject().put("server", t.serverId).put("url", t.url).put("daemon", t.daemonId).put("pin", t.pin ?: JSONObject.NULL).put("endpoints", JSONArray(t.endpoints)).toString())
        edit.apply()
    }

    private fun readTarget(): LinkTarget? = runCatching {
        val t = JSONObject(prefs.getString("target", null) ?: return null)
        val endpoints = t.getJSONArray("endpoints").let { list -> (0 until list.length()).map { list.getString(it) } }
        LinkTarget(t.getString("server"), t.getString("url"), t.getString("daemon"), t.optString("pin").takeIf { !t.isNull("pin") && it.isNotEmpty() }, endpoints)
    }.getOrNull()
}
