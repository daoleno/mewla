package com.daoleno.mewla.band

import android.app.AlarmManager
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.job.JobInfo
import android.app.job.JobParameters
import android.app.job.JobScheduler
import android.app.job.JobService
import android.content.BroadcastReceiver
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.SharedPreferences
import android.os.Build
import android.os.Handler
import android.os.HandlerThread
import android.os.PowerManager
import android.util.Log
import com.daoleno.mewla.live.SharedCounts
import org.json.JSONObject
import java.util.Calendar

/** What the switch shows: whether it is there, on, and why the last send failed ("" when it did not). */
internal data class BandState(val shown: Boolean, val on: Boolean, val problem: String)

/**
 * The two counts to the app on the band, step by step, one attempt at a time, on a thread of its own: a notice is posted before this starts
 * and never waits for it. What keeps the process alive meanwhile is a job ([BandJob]), not a broadcast: Android hands a process its
 * broadcasts one by one, so the next push would wait for the band.
 */
internal class BandSender private constructor(private val app: Context) {
  private val worker = Handler(HandlerThread("mewla-band").apply { start() }.looper)
  private val prefs: SharedPreferences = prefs(app)
  private val awake = app.getSystemService(PowerManager::class.java).newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "mewla:band").apply { setReferenceCounted(false) }
  private val link = BandLink(app) { worker.post { listening = null } } // Xiaomi's app restarted: it knows no listener any more

  // All of these on `worker`.
  private val waiting = ArrayList<() -> Unit>()
  private var run = 0 // the current attempt; answers for an older one are dropped
  private var busy = false
  private var again = false
  private var sent = false
  private var needsYou = 0
  private var inProgress = 0
  private var id = 0L
  private var node = ""
  private var listening: String? = null

  /** The counts may have changed: looks whether it is time, and sends. */
  fun look() = worker.post { if (busy) again = true else lookNow({}, held = false) }

  /** For the job: `done` runs once the attempt it was asked for is over. That one died with its process? Then it is made now. */
  fun held(done: () -> Unit) = worker.post { if (busy) waiting.add(done) else lookNow(done, held = true) }

  private fun lookNow(done: () -> Unit, held: Boolean) {
    val counts = SharedCounts.current(app)
    if (!on(app) || counts == null) return done()
    val now = System.currentTimeMillis()
    val last = BandRules.Sent(prefs.getInt("sent_needs", 0), prefs.getInt("sent_running", 0), prefs.getLong("sent_at", 0L))
    val time = BandRules.decide(now, counts.needsYou, counts.inProgress, counts.asOf, last, prefs.getLong("tried_at", 0L))
    Log.i(TAG, "look ${counts.needsYou}/${counts.inProgress} heard ${(now - counts.asOf) / 1000}s ago -> $time")
    if (time > 0) later(time)
    if (time != BandRules.SEND) return done()
    waiting.add(done)
    needsYou = counts.needsYou
    inProgress = counts.inProgress
    id = now
    prefs.edit().putLong("tried_at", now).apply()
    if (!held) hold(app) // scheduled anew, Android would stop the one that runs
    begin(LONGEST)
    band { allowed(ask = false) { hasApp { quiet(::listen) } } }
  }

  /** The switch turned on: Xiaomi's app asks the person, then the band must have the app. Answers with what stands in the way, or "". */
  fun turnOn(answer: (String) -> Unit) = worker.post {
    again = false
    if (busy) finish("")
    begin(ASKING + LONGEST)
    var said = false
    waiting.add { if (!said) answer(prefs.getString("problem", "").orEmpty().ifEmpty { "silent" }) }
    band {
      allowed(ask = true) {
        hasApp {
          said = true
          prefs.edit().putBoolean("on", true).remove("sent_at").apply()
          finish("")
          answer("")
          changed(app) // the first counts at once
        }
      }
    }
  }

  fun turnOff(done: () -> Unit) = worker.post {
    prefs.edit().putBoolean("on", false).remove("problem").apply()
    again = false
    if (busy) finish("")
    alarm(app)?.let(app.getSystemService(AlarmManager::class.java)::cancel)
    letGo()
    done()
  }

  /**
   * The switch is there once `mewla://settings/band` was opened here, and then while Xiaomi's app is on the phone and the band has our app. Until
   * the person has allowed it Xiaomi's app does not say whether it has (README), so till then it shows.
   */
  fun state(answer: (BandState) -> Unit) = worker.post {
    val problem = { prefs.getString("problem", "").orEmpty() }
    if (!installed() || !prefs.getBoolean("shown", false)) return@post answer(BandState(false, on(app), ""))
    if (on(app) || busy) return@post answer(BandState(true, on(app), problem()))
    begin(20_000)
    var has: Boolean? = null
    waiting.add { answer(BandState(has != false, false, if (has == null) problem() else "")) }
    val end = { there: Boolean -> has = there; finish("") }
    band {
      step(10, "fitness", { ok, fail -> link.hasApp(node, ok, fail) }, end) { code ->
        when (code) {
          BandProblem.PERMISSION -> end(true)
          BandProblem.NO_APP, BandProblem.NOT_THERE -> end(false)
          else -> return@step false
        }
        true
      }
    }
  }

  // --- the steps

  private fun begin(limit: Long) {
    busy = true
    sent = false
    again = false
    val mine = ++run
    awake.acquire(limit + 5_000)
    worker.postDelayed({ if (mine == run && busy) finish("silent") }, limit)
  }

  private fun band(next: () -> Unit) {
    if (!installed()) return finish("fitness")
    step(10, "fitness", link::nodes, { found: List<String> ->
      if (found.isEmpty()) finish("away")
      else {
        node = found[0]
        next()
      }
    })
  }

  private fun allowed(ask: Boolean, next: () -> Unit) = step(10, "fitness", { ok, fail -> link.allowed(node, ok, fail) }, { yes: Boolean ->
    if (yes) next()
    else if (!ask) finish("permission") // nobody is there to answer
    else step(ASKING / 1000, "permission", { ok, fail -> link.ask(node, ok, fail) }, { given: Boolean -> if (given) next() else finish("permission") })
  })

  private fun hasApp(next: () -> Unit) = step(10, "fitness", { ok, fail -> link.hasApp(node, ok, fail) }, { there: Boolean -> if (there) next() else finish("app") })

  /** Asleep, not on the wrist, or the phone on Do Not Disturb: the band stays dark, and the counts go with the next that are heard. */
  private fun quiet(next: () -> Unit) = ask(BandLink.ASLEEP) { asleep ->
    ask(BandLink.WORN) { worn ->
      if (asleep) prefs.edit().putBoolean("ever_asleep", true).apply()
      if (worn) prefs.edit().putBoolean("ever_worn", true).apply()
      val filter = app.getSystemService(NotificationManager::class.java).currentInterruptionFilter
      val mayDisturb = filter == NotificationManager.INTERRUPTION_FILTER_ALL || filter == NotificationManager.INTERRUPTION_FILTER_UNKNOWN
      val why = BandRules.quiet(mayDisturb, asleep, worn, prefs.getBoolean("ever_asleep", false), prefs.getBoolean("ever_worn", false), Calendar.getInstance().get(Calendar.HOUR_OF_DAY))
      if (why == null) next()
      else {
        Log.i(TAG, "quiet: $why")
        finish(null)
      }
    }
  }

  /** One yes or no from the band; no answer is no. */
  private fun ask(item: Int, next: (Boolean) -> Unit) = step(3, "", { ok, fail -> link.state(node, item, ok, fail) }, next) { next(false); true }

  private fun listen() {
    if (node == listening) return launch()
    step(10, "fitness", { ok, fail -> link.listen(node, { bytes -> worker.post { heard(bytes) } }, { ok(Unit) }, fail) }, { _: Unit ->
      listening = node
      launch()
    })
  }

  private fun launch() {
    val mine = run
    // The band's app says "ready"; if that is not heard, the counts go out anyway.
    step(10, null, { ok, fail -> link.launch(node, "/pages/index", { ok(Unit) }, fail) }, { _: Unit ->
      worker.postDelayed({ if (mine == run && busy && !sent) sendCounts() }, 3_000)
    }) { sendCounts(); true }
    worker.postDelayed({
      if (mine != run || !busy) return@postDelayed
      listening = null // Xiaomi's app may have restarted: listen anew next time
      finish("silent")
    }, 20_000)
  }

  private fun sendCounts() {
    sent = true
    val message = """{"t":"num","n":$needsYou,"r":$inProgress,"id":$id}""".toByteArray()
    step(10, null, { ok, fail -> link.send(node, message, { ok(Unit) }, fail) }, { _: Unit -> }) { code -> problem(code) == "fitness" }
  }

  private fun heard(bytes: ByteArray) {
    val message = try { JSONObject(String(bytes)) } catch (_: Exception) { return }
    Log.i(TAG, "band says $message")
    if (!busy) return
    when (message.optString("t")) {
      "ready" -> if (id > 0) sendCounts() // the same id again does no harm: the band writes the same counts
      "ack" -> if (message.optLong("id") == id) {
        if (message.optInt("ok") != 1) return finish("file")
        prefs.edit().putInt("sent_needs", needsYou).putInt("sent_running", inProgress).putLong("sent_at", System.currentTimeMillis()).apply()
        finish("")
      }
    }
  }

  /** One call to Xiaomi's app. `late`: the problem when it never answers (null: none, "": as a failure). `handled`: true when it dealt with the status. */
  private fun <T> step(seconds: Long, late: String?, call: ((T) -> Unit, (Exception) -> Unit) -> Unit, next: (T) -> Unit, handled: (Int) -> Boolean = { false }) {
    val mine = run
    var over = false
    fun once(work: () -> Unit) = worker.post {
      if (over || mine != run || !busy) return@post
      over = true
      work()
    }
    val failed = { e: Exception ->
      once {
        Log.w(TAG, "step failed: $e")
        val code = (e as? BandProblem)?.code ?: 0
        if (!handled(code)) finish(problem(code))
      }
      Unit
    }
    if (late != null) worker.postDelayed({ if (late.isEmpty()) failed(Exception("no answer")) else once { finish(late) } }, seconds * 1000)
    try {
      call({ value -> once { next(value) } }, failed)
    } catch (e: RuntimeException) {
      failed(e)
    }
  }

  private fun problem(code: Int) = when (code) {
    BandProblem.AWAY -> "away"
    BandProblem.NO_APP, BandProblem.NOT_THERE -> "app"
    BandProblem.PERMISSION -> "permission"
    BandProblem.SIGNATURE -> "signature"
    else -> "fitness"
  }

  /** The end of an attempt; `problem` null leaves what the switch says as it is. */
  private fun finish(problem: String?) {
    if (!busy) return
    busy = false
    if (problem != null) prefs.edit().putString("problem", problem).apply()
    Log.i(TAG, "done ${needsYou}/${inProgress} ${problem ?: "-"}")
    id = 0
    val all = waiting.toList()
    waiting.clear()
    all.forEach { it() }
    if (again) {
      again = false
      lookNow({}, held = false) // they changed meanwhile: that waits its minute
    }
    if (busy) return
    if (!on(app)) letGo()
    awake.release()
  }

  private fun letGo() {
    listening = null
    link.close()
  }

  private fun installed() = BandLink.APPS.any { try { app.packageManager.getPackageInfo(it, 0); true } catch (_: Exception) { false } }

  /** The send that waits its minute. An alarm: jobs are held back while a phone lies still. */
  private fun later(ms: Long) {
    val alarm = alarm(app, PendingIntent.FLAG_UPDATE_CURRENT) ?: return
    app.getSystemService(AlarmManager::class.java).setAndAllowWhileIdle(AlarmManager.RTC_WAKEUP, System.currentTimeMillis() + ms, alarm)
  }

  companion object {
    const val TAG = "MewlaBand"
    private const val LONGEST = 55_000L
    private const val ASKING = 60_000L
    private const val JOB = 0x6d77

    // The application's context, which lives as long as the process.
    @android.annotation.SuppressLint("StaticFieldLeak")
    private var only: BandSender? = null

    @Synchronized fun of(context: Context) = only ?: BandSender(context.applicationContext).also { only = it }

    private fun prefs(context: Context) = context.getSharedPreferences("mewla_band", Context.MODE_PRIVATE)
    fun on(context: Context) = prefs(context).getBoolean("on", false)
    fun show(context: Context) = prefs(context).edit().putBoolean("shown", true).apply()

    /** The counts were heard, after everything they are for on the phone is done. Returns at once and never throws. */
    fun changed(context: Context) {
      try {
        if (on(context)) of(context).look()
      } catch (e: Exception) {
        Log.w(TAG, "changed", e)
      }
    }

    /** Asks Android to let this process run until the attempt is over; without it the attempt goes on as long as the process may. */
    private fun hold(app: Context) {
      val job = JobInfo.Builder(JOB, ComponentName(app, BandJob::class.java))
      if (Build.VERSION.SDK_INT >= 31) job.setExpedited(true) else job.setOverrideDeadline(0)
      try {
        app.getSystemService(JobScheduler::class.java).schedule(job.build())
      } catch (e: Exception) {
        Log.w(TAG, "no job", e)
      }
    }

    private fun alarm(app: Context, flag: Int = PendingIntent.FLAG_NO_CREATE): PendingIntent? =
      PendingIntent.getBroadcast(app, 0, Intent(app, BandWake::class.java), flag or PendingIntent.FLAG_IMMUTABLE)
  }
}

/** Keeps the process running while the counts are on their way to the band. */
class BandJob : JobService() {
  override fun onStartJob(params: JobParameters): Boolean {
    if (!BandSender.on(this)) return false
    BandSender.of(this).held { jobFinished(params, false) }
    return true
  }

  override fun onStopJob(params: JobParameters) = false
}

/** The minute is over. */
class BandWake : BroadcastReceiver() {
  override fun onReceive(context: Context, intent: Intent) = BandSender.changed(context)
}
