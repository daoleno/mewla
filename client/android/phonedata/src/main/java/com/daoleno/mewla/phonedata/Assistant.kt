package com.daoleno.mewla.phonedata

import android.app.Activity
import android.app.role.RoleManager
import android.content.ActivityNotFoundException
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.database.ContentObserver
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import androidx.activity.ComponentActivity
import org.json.JSONObject

/**
 * Mewla as the phone's default assistant. Its activity for ACTION_ASSIST is all the role asks of an app
 * (app/src/main/AndroidManifest.xml). Android has no sheet for this role, only its own settings page, for taking it
 * and for giving it back.
 */
object Assistant {
    /** The setting Android keeps the holder in; the role's own listener is the system's alone. */
    private const val HOLDER = "assistant"

    private fun roles(context: Context): RoleManager? =
        if (Build.VERSION.SDK_INT < 29) null else context.getSystemService(RoleManager::class.java)?.takeIf { it.isRoleAvailable(RoleManager.ROLE_ASSISTANT) }

    fun held(context: Context): Boolean = Build.VERSION.SDK_INT >= 29 && roles(context)?.isRoleHeld(RoleManager.ROLE_ASSISTANT) == true

    /** `{held, holder}` for the page; [holder] is the app whose place Mewla would take. Null on a phone without the role. */
    fun status(context: Context): JSONObject? {
        if (roles(context) == null) return null
        val held = held(context)
        return JSONObject().put("held", held).apply { if (!held) holder(context)?.let { put("holder", it) } }
    }

    private fun holder(context: Context): String? {
        val component = runCatching { Settings.Secure.getString(context.contentResolver, HOLDER) }.getOrElse { return UNNAMED }
        if (component.isNullOrEmpty()) return null
        val app = ComponentName.unflattenFromString(component)?.packageName ?: return UNNAMED
        return runCatching { context.packageManager.run { getApplicationLabel(getApplicationInfo(app, 0)).toString() } }.getOrDefault(UNNAMED)
    }

    /** The system's page for it, or on a phone that has it elsewhere the list of default apps. */
    fun open(activity: Activity) {
        for (page in listOf(Settings.ACTION_VOICE_INPUT_SETTINGS, Settings.ACTION_MANAGE_DEFAULT_APPS_SETTINGS)) {
            try {
                return activity.startActivity(Intent(page))
            } catch (_: ActivityNotFoundException) {
            }
        }
        appSettings(activity)
    }

    fun watch(context: Context, changed: () -> Unit) = runCatching {
        context.contentResolver.registerContentObserver(Settings.Secure.getUriFor(HOLDER), false, object : ContentObserver(Handler(Looper.getMainLooper())) {
            override fun onChange(selfChange: Boolean) = changed()
        })
    }

    private const val UNNAMED = "your assistant now"
}

/**
 * A kind Google Play lets an app read only while it is the default assistant (SMS, call log). Android takes back only
 * what the role itself had allowed, not what the person allowed in a question of its own, so the role is looked at each time.
 */
class WhileAssistant(private val kind: DataKind, private val held: (Context) -> Boolean = Assistant::held) : DataKind by kind {
    override suspend fun access(context: Context): Access {
        val access = kind.access(context)
        return if (access.state == "unsupported" || held(context)) access else access.copy(state = Access.ASSISTANT)
    }

    override suspend fun ask(activity: ComponentActivity) {
        if (held(activity)) kind.ask(activity)
    }

    override suspend fun answer(context: Context, args: JSONObject, screen: ComponentActivity?): JSONObject {
        if (!held(context)) throw Refused(Refused.NOT_CONNECTED)
        return kind.answer(context, args, screen)
    }
}
