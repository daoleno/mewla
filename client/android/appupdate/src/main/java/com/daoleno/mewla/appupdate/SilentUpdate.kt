package com.daoleno.mewla.appupdate

import android.app.ActivityManager
import android.app.PendingIntent
import android.app.job.JobInfo
import android.app.job.JobParameters
import android.app.job.JobScheduler
import android.app.job.JobService
import android.content.BroadcastReceiver
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInfo
import android.content.pm.PackageInstaller
import android.content.pm.PackageManager
import android.os.Build
import android.util.Log
import org.json.JSONObject
import java.io.File
import java.security.MessageDigest
import java.util.concurrent.Callable

/**
 * The GitHub APK installing a newer release by itself (Android 12+, once the person allowed "install unknown apps"
 * in the app's own Update): the app checks the signed release manifest and hands the release it vouches for here
 * ([want]); a job downloads it on an unmetered network, checks its size and SHA-256 (as the one-tap path does), checks
 * that it is this app, newer and signed by the same key, writes it into a PackageInstaller session asking for no user
 * action, and commits that session at a quiet moment by the phone's own measure: Mewla not in front or visible (its
 * picture-in-picture float counts as visible), no agent using the phone ([QUIET_META]). Android then replaces the app
 * and stops its process; the new version settles the outcome when it starts ([settle]).
 *
 * Where Android will not do it silently (below 12, the grant withdrawn, [PackageInstaller.STATUS_PENDING_USER_ACTION])
 * the release waits for one tap ([Status.needsTap]); an install Android refuses is remembered with its reason
 * ([Status.failed]) and not tried silently again when it can never succeed (another signer, an invalid APK).
 * Everything lasts across processes in [UpdateStore].
 */
object SilentUpdate {
  const val TAG = "MewlaUpdate"
  private const val JOB_ID = 0x6d657731
  /** A class the app names (a `Callable<String?>` taking a Context): what else keeps the phone busy, or null. */
  const val QUIET_META = "com.daoleno.mewla.appupdate.QUIET"
  /** "true" on a proof build of a test channel (`-Pmewla.updateChannel`): its loopback HTTP server is allowed. */
  const val LOOPBACK_META = "com.daoleno.mewla.appupdate.LOOPBACK_HTTP"
  /** How long after the person leaves the app the install is first tried. */
  const val LEAVE_DELAY_MS = 30_000L
  /** How soon a busy phone is asked again. */
  const val BUSY_RETRY_MS = 5 * 60_000L
  /** A committed install the new version never reported is failed after this long. */
  const val COMMIT_TIMEOUT_MS = 15 * 60_000L

  /** Whether Android may install this app's updates with no tap now. */
  fun capable(context: Context): Boolean =
    Build.VERSION.SDK_INT >= Build.VERSION_CODES.S && context.packageManager.canRequestPackageInstalls()

  /** The release the app's check found and verified: kept, and the job is started for it. */
  fun want(context: Context, version: String, request: UpdateRequest) {
    val store = UpdateStore(context)
    // Offered again (each return to the app) while its job waits or runs: scheduling anew would stop a download in
    // progress, so it is left alone.
    val jobs = context.getSystemService(JobScheduler::class.java)
    if (store.wanted == Wanted(version, request) && jobs?.getPendingJob(JOB_ID) != null) return
    store.wanted = Wanted(version, request)
    schedule(context, 0)
  }

  /** A job run is under way in this process: scheduling now would stop it (and its download). */
  @Volatile internal var jobRunning = false

  /**
   * The person left the app (or a job found it busy): try again after [delayMs] when a release waits. While a run is
   * under way it is left alone ([fromJob] is that run asking for its own next turn): it checks the phone is quiet
   * before it installs, and asks again when it is not.
   */
  fun schedule(context: Context, delayMs: Long, fromJob: Boolean = false) {
    if (jobRunning && !fromJob) return
    val store = UpdateStore(context)
    val wanted = store.wanted ?: return
    val downloaded = AppUpdater.downloader(context).verified(wanted.request) != null
    val job = JobInfo.Builder(JOB_ID, ComponentName(context, UpdateJob::class.java))
      .setMinimumLatency(delayMs)
      // A release APK is tens of MB: fetched on Wi-Fi only; once here, installing needs no network.
      .setRequiredNetworkType(if (downloaded) JobInfo.NETWORK_TYPE_NONE else JobInfo.NETWORK_TYPE_UNMETERED)
      .setPersisted(true)
      .build()
    context.getSystemService(JobScheduler::class.java)?.schedule(job)
  }

  /** What Settings and Brain's Chat show for the silent path. */
  fun status(context: Context): Status {
    settle(context)
    val store = UpdateStore(context)
    return Status(capable(context), store.wanted?.version, store.staged?.version, store.needsTap, store.failed, store.updated)
  }

  /**
   * Settles a committed install once this process knows what it runs: the version it committed is the one running
   * (success: remembered and logged), or it is not after [COMMIT_TIMEOUT_MS] (failed).
   */
  fun settle(context: Context) {
    val store = UpdateStore(context)
    val committing = store.committing ?: return
    val running = runningVersion(context)
    if (running == committing.to) {
      store.committing = null
      store.staged = null
      store.wanted = null
      store.needsTap = null
      if (store.failed?.version == committing.to) store.failed = null
      store.updated = Updated(committing.from, committing.to, System.currentTimeMillis())
      AppUpdater.downloader(context).clear()
      Log.i(TAG, "updated from ${committing.from} to ${committing.to} with no tap")
    } else if (System.currentTimeMillis() - committing.at > COMMIT_TIMEOUT_MS) {
      store.committing = null
      store.staged = null
      store.failed = Failure(committing.to, "Android did not finish installing it", false, System.currentTimeMillis())
      Log.w(TAG, "the install of ${committing.to} did not finish; still ${running}")
    }
  }

  /** What, if anything, keeps the phone from being quiet now. */
  fun busy(context: Context): String? {
    val process = ActivityManager.RunningAppProcessInfo().also { ActivityManager.getMyMemoryState(it) }
    when (process.importance) {
      ActivityManager.RunningAppProcessInfo.IMPORTANCE_FOREGROUND -> return "Mewla is open"
      ActivityManager.RunningAppProcessInfo.IMPORTANCE_VISIBLE -> return "Mewla is on screen"
    }
    return runCatching {
      val info = context.packageManager.getApplicationInfo(context.packageName, PackageManager.GET_META_DATA)
      val name = info.metaData?.getString(QUIET_META) ?: return null
      @Suppress("UNCHECKED_CAST")
      (Class.forName(name).getConstructor(Context::class.java).newInstance(context.applicationContext) as Callable<String?>).call()
    }.getOrElse { Log.w(TAG, "quiet probe failed", it); null }
  }

  // One run at a time: scheduling again while a run goes on (the app offering the release twice) starts a second job
  // run, which must not abandon the session the first is writing.
  private val running = Any()

  /** One run of the job: download, check, stage, and install when quiet. Returns the delay to run again after, or null. */
  internal fun run(context: Context): Long? = synchronized(running) { runLocked(context) }

  private fun runLocked(context: Context): Long? {
    settle(context)
    val store = UpdateStore(context)
    val wanted = store.wanted ?: return null
    if (store.committing != null) return null
    if (!isNewer(wanted.version, runningVersion(context))) {
      store.wanted = null
      return null
    }
    val failed = store.failed
    if (failed != null && failed.version == wanted.version && failed.permanent) return null
    if (!capable(context)) return null
    val file = try {
      AppUpdater.downloader(context).download(wanted.request) { _, _ -> }
    } catch (error: Exception) {
      Log.w(TAG, "download of ${wanted.version} failed", error)
      return BUSY_RETRY_MS
    }
    val staged = store.staged?.takeIf { it.version == wanted.version && sessionAlive(context, it.session) }
      ?: stage(context, wanted, file) ?: return null
    busy(context)?.let {
      Log.i(TAG, "${wanted.version} is ready; waiting: $it")
      return BUSY_RETRY_MS
    }
    commit(context, store, staged)
    return null
  }

  private fun stage(context: Context, wanted: Wanted, file: File): Staged? {
    val store = UpdateStore(context)
    checkPackage(context, file)?.let { reason ->
      Log.w(TAG, "${wanted.version} refused: $reason")
      store.failed = Failure(wanted.version, reason, true, System.currentTimeMillis())
      store.wanted = null
      return null
    }
    val installer = context.packageManager.packageInstaller
    // A session of ours from before (an older release, an expired try) goes.
    installer.mySessions.forEach { runCatching { installer.abandonSession(it.sessionId) } }
    val params = PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL).apply {
      setAppPackageName(context.packageName)
      setSize(file.length())
      setInstallReason(PackageManager.INSTALL_REASON_USER)
      if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) setRequireUserAction(PackageInstaller.SessionParams.USER_ACTION_NOT_REQUIRED)
      if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) setPackageSource(PackageInstaller.PACKAGE_SOURCE_DOWNLOADED_FILE)
    }
    val id = installer.createSession(params)
    try {
      installer.openSession(id).use { session ->
        session.openWrite("base.apk", 0, file.length()).use { out ->
          file.inputStream().use { it.copyTo(out, UpdateDownloader.BUFFER_BYTES) }
          session.fsync(out)
        }
      }
    } catch (error: Exception) {
      runCatching { installer.abandonSession(id) }
      Log.w(TAG, "staging ${wanted.version} failed", error)
      return null
    }
    return Staged(wanted.version, id).also {
      store.staged = it
      Log.i(TAG, "${wanted.version} staged (session $id)")
    }
  }

  private fun commit(context: Context, store: UpdateStore, staged: Staged) {
    val intent = Intent(context, InstallResultReceiver::class.java)
      .putExtra(EXTRA_VERSION, staged.version)
      .putExtra(EXTRA_SESSION, staged.session)
    val flags = PendingIntent.FLAG_UPDATE_CURRENT or (if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) PendingIntent.FLAG_MUTABLE else 0)
    val sender = PendingIntent.getBroadcast(context, staged.session, intent, flags).intentSender
    store.committing = Committing(runningVersion(context), staged.version, System.currentTimeMillis())
    Log.i(TAG, "installing ${staged.version} over ${runningVersion(context)} with no tap")
    try {
      context.packageManager.packageInstaller.openSession(staged.session).use { it.commit(sender) }
    } catch (error: Exception) {
      store.committing = null
      store.staged = null
      Log.w(TAG, "commit of ${staged.version} failed", error)
    }
  }

  /** Android's answer to a commit, when the process lives to hear it: a failure, or that it wants a tap. */
  internal fun result(context: Context, intent: Intent) {
    val store = UpdateStore(context)
    val version = intent.getStringExtra(EXTRA_VERSION) ?: return
    val session = intent.getIntExtra(EXTRA_SESSION, -1)
    val status = intent.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE)
    val message = intent.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE)
    if (status == PackageInstaller.STATUS_SUCCESS) {
      settle(context)
      return
    }
    store.committing = null
    store.staged = null
    if (session >= 0) runCatching { context.packageManager.packageInstaller.abandonSession(session) }
    if (status == PackageInstaller.STATUS_PENDING_USER_ACTION) {
      // Android wants the person to confirm: the downloaded file waits for the Install button.
      store.needsTap = version
      Log.i(TAG, "$version needs a tap: Android asked to confirm")
      return
    }
    val permanent = status == PackageInstaller.STATUS_FAILURE_INCOMPATIBLE ||
      status == PackageInstaller.STATUS_FAILURE_INVALID ||
      status == PackageInstaller.STATUS_FAILURE_CONFLICT
    store.failed = Failure(version, message ?: "Android refused it (status $status)", permanent, System.currentTimeMillis())
    store.wanted = null
    Log.w(TAG, "$version did not install: status $status ${message ?: ""}")
  }

  /** Why [file] cannot replace this app, or null: another app, not newer, another signer. */
  fun checkPackage(context: Context, file: File): String? {
    val pm = context.packageManager
    val archive = archiveInfo(pm, file) ?: return "it is not an Android app"
    if (archive.packageName != context.packageName) return "it is another app (${archive.packageName})"
    val installed = pm.getPackageInfo(context.packageName, PackageManager.GET_SIGNING_CERTIFICATES)
    if (archive.longVersionCode <= installed.longVersionCode) return "it is not newer than this app"
    val theirs = signers(archive)
    val ours = signers(installed)
    // Android refuses another signer anyway; where it reads none here (some 12L builds) the install says so.
    if (theirs != null && ours != null && theirs != ours) return "it is signed by another key"
    return null
  }

  @Suppress("DEPRECATION")
  private fun archiveInfo(pm: PackageManager, file: File): PackageInfo? =
    if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
      pm.getPackageArchiveInfo(file.path, PackageManager.PackageInfoFlags.of(PackageManager.GET_SIGNING_CERTIFICATES.toLong()))
    } else {
      pm.getPackageArchiveInfo(file.path, PackageManager.GET_SIGNING_CERTIFICATES)
    }

  private fun signers(info: PackageInfo): Set<String>? {
    val signing = info.signingInfo ?: return null
    val certs = if (signing.hasMultipleSigners()) signing.apkContentsSigners else signing.signingCertificateHistory
    if (certs.isNullOrEmpty()) return null
    // The current signer (the last of a rotation's history) and any others the APK carries.
    val current = if (signing.hasMultipleSigners()) certs.toList() else listOf(certs.last())
    return current.map { UpdateDownloader.hex(MessageDigest.getInstance("SHA-256").digest(it.toByteArray())) }.toSet()
  }

  /** A staged session lasts until committed or abandoned, or until Android expires it (days). */
  private fun sessionAlive(context: Context, id: Int): Boolean =
    context.packageManager.packageInstaller.getSessionInfo(id) != null

  @Suppress("DEPRECATION")
  fun runningVersion(context: Context): String =
    context.packageManager.getPackageInfo(context.packageName, 0).versionName ?: ""

  /** X.Y.Z[-beta.N] newer than the running one (the manifest's version was checked already). */
  fun isNewer(candidate: String, running: String): Boolean {
    fun parts(v: String) = v.substringBefore('-').split('.').map { it.toIntOrNull() ?: 0 }
    val a = parts(candidate)
    val b = parts(running)
    for (i in 0 until maxOf(a.size, b.size)) {
      val x = a.getOrElse(i) { 0 }
      val y = b.getOrElse(i) { 0 }
      if (x != y) return x > y
    }
    // Same X.Y.Z: a release is newer than its beta.
    return !candidate.contains('-') && running.contains('-')
  }

  private const val EXTRA_VERSION = "com.daoleno.mewla.appupdate.VERSION"
  private const val EXTRA_SESSION = "com.daoleno.mewla.appupdate.SESSION"

  data class Wanted(val version: String, val request: UpdateRequest)
  data class Staged(val version: String, val session: Int)
  data class Committing(val from: String, val to: String, val at: Long)
  data class Failure(val version: String, val reason: String, val permanent: Boolean, val at: Long)
  data class Updated(val from: String, val to: String, val at: Long)

  /** The silent path's state for `update.silent`. */
  data class Status(
    val capable: Boolean,
    val wanted: String?,
    val staged: String?,
    val needsTap: String?,
    val failed: Failure?,
    val updated: Updated?,
  )
}

/** The silent path's state, kept across processes. */
class UpdateStore(context: Context) {
  private val prefs = context.getSharedPreferences("mewla_app_update", Context.MODE_PRIVATE)

  var wanted: SilentUpdate.Wanted?
    get() = read("wanted") { SilentUpdate.Wanted(it.getString("version"), UpdateRequest(it.getString("url"), it.getString("fileName"), it.getString("sha256"), it.getLong("size"))) }
    set(value) = write("wanted", value?.let { JSONObject().put("version", it.version).put("url", it.request.url).put("fileName", it.request.fileName).put("sha256", it.request.sha256).put("size", it.request.size) })
  var staged: SilentUpdate.Staged?
    get() = read("staged") { SilentUpdate.Staged(it.getString("version"), it.getInt("session")) }
    set(value) = write("staged", value?.let { JSONObject().put("version", it.version).put("session", it.session) })
  var committing: SilentUpdate.Committing?
    get() = read("committing") { SilentUpdate.Committing(it.getString("from"), it.getString("to"), it.getLong("at")) }
    set(value) = write("committing", value?.let { JSONObject().put("from", it.from).put("to", it.to).put("at", it.at) })
  var needsTap: String?
    get() = prefs.getString("needsTap", null)
    set(value) { prefs.edit().apply { if (value == null) remove("needsTap") else putString("needsTap", value) }.commit() }
  var failed: SilentUpdate.Failure?
    get() = read("failed") { SilentUpdate.Failure(it.getString("version"), it.getString("reason"), it.getBoolean("permanent"), it.getLong("at")) }
    set(value) = write("failed", value?.let { JSONObject().put("version", it.version).put("reason", it.reason).put("permanent", it.permanent).put("at", it.at) })
  var updated: SilentUpdate.Updated?
    get() = read("updated") { SilentUpdate.Updated(it.getString("from"), it.getString("to"), it.getLong("at")) }
    set(value) = write("updated", value?.let { JSONObject().put("from", it.from).put("to", it.to).put("at", it.at) })

  private fun <T> read(key: String, parse: (JSONObject) -> T): T? =
    prefs.getString(key, null)?.let { runCatching { parse(JSONObject(it)) }.getOrNull() }

  // commit, not apply: the process may be stopped by the install right after.
  private fun write(key: String, value: JSONObject?) {
    prefs.edit().apply { if (value == null) remove(key) else putString(key, value.toString()) }.commit()
  }
}

/** Runs [SilentUpdate.run] off the main thread, and again later when it asks. */
class UpdateJob : JobService() {
  @Volatile private var thread: Thread? = null

  override fun onStartJob(params: JobParameters): Boolean {
    SilentUpdate.jobRunning = true
    thread = Thread({
      try {
        val again = runCatching { SilentUpdate.run(applicationContext) }.getOrElse { Log.w(SilentUpdate.TAG, "update job failed", it); SilentUpdate.BUSY_RETRY_MS }
        if (again != null) SilentUpdate.schedule(applicationContext, again, fromJob = true)
      } finally {
        SilentUpdate.jobRunning = false
        jobFinished(params, false)
      }
    }, "mewla-app-update-job").also { it.start() }
    return true
  }

  override fun onStopJob(params: JobParameters): Boolean {
    // Stopped by the system (the network went): it runs again when the constraints hold.
    AppUpdater.downloader(applicationContext).cancel()
    return true
  }
}

/** Android's answer to a commit ([SilentUpdate.result]). */
class InstallResultReceiver : BroadcastReceiver() {
  override fun onReceive(context: Context, intent: Intent) = SilentUpdate.result(context, intent)
}

/** The new version's first word after an update: it settles the outcome (and logs it) at once, app opened or not. */
class PackageReplacedReceiver : BroadcastReceiver() {
  override fun onReceive(context: Context, intent: Intent) {
    if (intent.action == Intent.ACTION_MY_PACKAGE_REPLACED) SilentUpdate.settle(context)
  }
}
