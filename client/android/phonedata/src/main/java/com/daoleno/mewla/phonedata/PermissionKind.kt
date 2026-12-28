package com.daoleno.mewla.phonedata

import android.app.Activity
import android.app.AppOpsManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Process
import android.os.SystemClock
import android.provider.Settings
import androidx.activity.ComponentActivity
import androidx.activity.result.contract.ActivityResultContracts
import androidx.core.content.ContextCompat
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import org.json.JSONObject

/**
 * A kind that is one of Android's ordinary questions: allowed or not, also with Mewla closed. [reading] is the
 * permission that counts, [doing] the ones of the same question for what the person says yes to each time.
 */
abstract class PermissionKind(final override val name: String, private val part: String, private val reading: String, private vararg val doing: String) : DataKind {
    protected open fun offered(context: Context): Boolean = true

    /** Android keeps this one from an app of no store, from that version on. */
    protected open val lockedSince: Int? = null

    override suspend fun access(context: Context): Access = when {
        !offered(context) -> Access("unsupported")
        has(context, reading) -> Access("ready", listOf(part), background = true)
        lockedSince?.let { Build.VERSION.SDK_INT >= it && lockedByAndroid(context) } == true -> Access("locked")
        else -> Access("ready", background = true)
    }

    override suspend fun ask(activity: ComponentActivity) = activity.askFor(arrayOf(reading, *doing)) { has(activity, reading) }

    override suspend fun giveBack(context: Context) = returnPermissions(context, listOf(reading, *doing))

    override suspend fun look(context: Context): JSONObject = JSONObject()

    override fun open(activity: ComponentActivity, page: String, app: String?) = appSettings(activity)

    /** Android gives a question's other permissions without asking once one of them is allowed; an older yes may lack them. */
    protected suspend fun mayAct(screen: ComponentActivity) {
        if (doing.all { has(screen, it) }) return
        screen.resultOf(ActivityResultContracts.RequestMultiplePermissions(), arrayOf(*doing))
        if (!doing.all { has(screen, it) }) throw Refused(Refused.TAKEN_BACK)
    }

    final override suspend fun answer(context: Context, args: JSONObject, screen: ComponentActivity?): JSONObject = withContext(Dispatchers.IO) {
        try {
            answer(context, args.optString("op"), args, screen)
        } catch (e: SecurityException) {
            throw Refused(Refused.TAKEN_BACK)
        }
    }

    protected abstract suspend fun answer(context: Context, op: String, args: JSONObject, screen: ComponentActivity?): JSONObject

    override fun limitMs(args: JSONObject): Long = if (args.optString("op") in ACTS) ACT_MS else super.limitMs(args)

    protected fun unknown(): Nothing = throw Refused(Refused.FAILED, "This Mewla app cannot do that yet; update it")
}

/** What a person answers on the phone, each time, and how long that may take. */
internal val ACTS = setOf("save", "delete", "send", "answer", "dismiss")
internal const val ACT_MS = 165_000L

internal fun has(context: Context, permission: String): Boolean = ContextCompat.checkSelfPermission(context, permission) == PackageManager.PERMISSION_GRANTED

/**
 * Android's "restricted setting": the person tried, Android said that this app may not have it, and now its settings have
 * the way out (⋮, Allow restricted settings). Before they tried there is no such entry, so then it is not locked yet.
 */
@Suppress("DEPRECATION")
internal fun lockedByAndroid(context: Context): Boolean {
    if (Build.VERSION.SDK_INT < 33) return false
    val mode = runCatching {
        context.getSystemService(AppOpsManager::class.java).unsafeCheckOpRawNoThrow("android:access_restricted_settings", Process.myUid(), context.packageName)
    }.getOrNull()
    return mode == AppOpsManager.MODE_IGNORED
}

private const val NO_SHEET_MS = 700L

/** Android's question. Refused twice, the system answers without showing it: its settings page is the way left. */
internal suspend fun ComponentActivity.askFor(permissions: Array<String>, allowed: suspend () -> Boolean) {
    val asked = SystemClock.elapsedRealtime()
    resultOf(ActivityResultContracts.RequestMultiplePermissions(), permissions)
    if (!allowed() && SystemClock.elapsedRealtime() - asked < NO_SHEET_MS) appSettings(this)
}

internal fun appSettings(activity: Activity) =
    activity.startActivity(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.fromParts("package", activity.packageName, null)))

internal fun returnPermissions(context: Context, permissions: List<String>) {
    if (Build.VERSION.SDK_INT >= 33) context.revokeSelfPermissionsOnKill(permissions)
}
