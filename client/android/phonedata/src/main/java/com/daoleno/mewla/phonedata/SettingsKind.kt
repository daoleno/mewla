package com.daoleno.mewla.phonedata

import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import androidx.activity.ComponentActivity
import androidx.activity.result.contract.ActivityResultContracts

/**
 * A kind Android gives on a page of its settings, not with a question: the person switches Mewla on there. An app cannot
 * give such an access back, so after Disconnect Mewla does not use it, and the page says that Android still has it on.
 */
abstract class SettingsKind(final override val name: String, private val part: String, private val lockedSince: Int? = null) : ToolKind() {
    final override val returnable get() = false

    protected open fun offered(context: Context): Boolean = true

    protected abstract fun allowed(context: Context): Boolean

    /** The settings pages that lead there, the closest first. */
    protected abstract fun pages(context: Context): List<Intent>

    final override suspend fun access(context: Context): Access = when {
        !offered(context) -> Access("unsupported")
        allowed(context) -> Access("ready", listOf(part), background = true)
        lockedSince?.let { Build.VERSION.SDK_INT >= it && lockedByAndroid(context) } == true -> Access("locked")
        else -> Access("ready", background = true)
    }

    override suspend fun ask(activity: ComponentActivity) {
        for (page in pages(activity)) {
            try {
                activity.resultOf(ActivityResultContracts.StartActivityForResult(), page)
                return
            } catch (_: ActivityNotFoundException) {
            } catch (_: SecurityException) {
            }
        }
        appSettings(activity)
    }

    final override suspend fun giveBack(context: Context) = Unit

    /** While it is locked its own page would only say so again: the way out is in the app's settings. */
    final override fun open(activity: ComponentActivity, page: String, app: String?) {
        if (!allowed(activity)) return appSettings(activity)
        for (way in pages(activity)) {
            try {
                return activity.startActivity(way)
            } catch (_: ActivityNotFoundException) {
            } catch (_: SecurityException) {
            }
        }
        appSettings(activity)
    }

    protected fun ofThisApp(context: Context): Uri = Uri.fromParts("package", context.packageName, null)
}
