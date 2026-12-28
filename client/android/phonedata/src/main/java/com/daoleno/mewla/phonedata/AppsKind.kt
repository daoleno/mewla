package com.daoleno.mewla.phonedata

import android.content.Context
import android.content.Intent
import android.content.pm.ApplicationInfo
import android.content.pm.PackageInfo
import android.content.pm.PackageManager
import android.os.Build
import androidx.activity.ComponentActivity
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import org.json.JSONObject
import java.time.Instant
import java.time.ZoneId

/**
 * The apps on the phone. Android itself asks nothing for this, so the person's Connect is the whole yes; Xiaomi's phones
 * have a question of their own. Mirrors daemon/phonedata/phone.go appsTools.
 */
class AppsKind : DataKind {
    override val name = "apps"
    override val returnable get() = false

    override suspend fun access(context: Context): Access = Access("ready", if (asksItself(context) && !has(context, MAKERS_OWN)) emptyList() else listOf("apps"), background = true)

    private fun asksItself(context: Context): Boolean = runCatching { context.packageManager.getPermissionInfo(MAKERS_OWN, 0) }.isSuccess

    override suspend fun ask(activity: ComponentActivity) = activity.askFor(arrayOf(MAKERS_OWN)) { access(activity).allowed.isNotEmpty() }

    override suspend fun giveBack(context: Context) = Unit

    override suspend fun look(context: Context): JSONObject = JSONObject()

    override fun open(activity: ComponentActivity, page: String, app: String?) = appSettings(activity)

    override suspend fun answer(context: Context, args: JSONObject, screen: ComponentActivity?): JSONObject = withContext(Dispatchers.IO) {
        if (args.optString("op") != "find") throw Refused(Refused.FAILED, "This Mewla app cannot do that yet; update it")
        val packages = context.packageManager
        val icons = packages.queryIntentActivities(Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER), 0).map { it.activityInfo.packageName }.toSet()
        class App(val info: PackageInfo, val name: String)
        val apps = packages.getInstalledPackages(0).filter { args.optBoolean("system") || it.packageName in icons }
            .map { info -> App(info, info.applicationInfo?.let { packages.getApplicationLabel(it).toString() } ?: info.packageName) }
            .filter { app -> args.text("query")?.let { saysAll(it, app.name, app.info.packageName) } ?: true }
        val sorted = when (args.optString("sort")) {
            "installed" -> apps.sortedByDescending { it.info.firstInstallTime }
            "updated" -> apps.sortedByDescending { it.info.lastUpdateTime }
            else -> apps.sortedBy { it.name.lowercase() }
        }
        val zone = ZoneId.systemDefault()
        fun day(at: Long) = Instant.ofEpochMilli(at).atZone(zone).toLocalDate().toString()
        paged("apps", sorted, args, 50) { app ->
            JSONObject().put("app", app.name).put("package", app.info.packageName).put("version", app.info.versionName.orEmpty()).apply {
                if ((app.info.applicationInfo?.flags ?: 0) and ApplicationInfo.FLAG_SYSTEM != 0) {
                    put("came_with_phone", true)
                } else {
                    put("installed", day(app.info.firstInstallTime)).put("from", source(packages, app.info.packageName))
                }
                put("updated", day(app.info.lastUpdateTime))
            }
        }
    }

    @Suppress("DEPRECATION")
    private fun source(packages: PackageManager, app: String): String {
        val by = runCatching { if (Build.VERSION.SDK_INT >= 30) packages.getInstallSourceInfo(app).installingPackageName else packages.getInstallerPackageName(app) }.getOrNull() ?: return "a file or a computer"
        if (by == "com.android.vending") return "Google Play"
        return runCatching { packages.getApplicationLabel(packages.getApplicationInfo(by, 0)).toString() }.getOrDefault(by)
    }

    private companion object {
        const val MAKERS_OWN = "com.android.permission.GET_INSTALLED_APPS"
    }
}
