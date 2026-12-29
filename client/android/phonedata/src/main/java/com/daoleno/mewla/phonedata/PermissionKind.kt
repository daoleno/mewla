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
import org.json.JSONObject

/**
 * A kind that is one of Android's ordinary questions: allowed or not, also with Mewla closed. [reading] is the
 * permission that counts, [doing] the ones of the same question for what the person says yes to each time.
 */
abstract class PermissionKind(final override val name: String, private val part: String, private val reading: String, private vararg val doing: String) : ToolKind() {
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

    override fun open(activity: ComponentActivity, page: String, app: String?) = appSettings(activity)

    /** Android gives a question's other permissions without asking once one of them is allowed; an older yes may lack them. */
    protected suspend fun mayAct(screen: ComponentActivity) {
        if (doing.all { has(screen, it) }) return
        screen.resultOf(ActivityResultContracts.RequestMultiplePermissions(), arrayOf(*doing))
        if (!doing.all { has(screen, it) }) throw Refused(Refused.TAKEN_BACK)
    }

}

/** Whether this build names [permission] in its manifest: one it does not name, Android neither asks for nor offers in its settings. */
internal fun declares(context: Context, permission: String): Boolean =
    context.packageManager.getPackageInfo(context.packageName, PackageManager.GET_PERMISSIONS).requestedPermissions.orEmpty().contains(permission)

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
