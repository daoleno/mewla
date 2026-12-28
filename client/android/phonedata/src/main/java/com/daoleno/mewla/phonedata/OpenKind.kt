package com.daoleno.mewla.phonedata

import android.content.Context
import androidx.activity.ComponentActivity
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import org.json.JSONObject

/** A kind Android lets any app have without asking: the person's Connect is the whole yes, and Disconnect the whole no. */
abstract class OpenKind(final override val name: String, private val part: String) : DataKind {
    final override val returnable get() = false

    override suspend fun access(context: Context): Access = Access("ready", listOf(part), background = true)

    final override suspend fun ask(activity: ComponentActivity) = Unit

    final override suspend fun giveBack(context: Context) = Unit

    final override suspend fun look(context: Context): JSONObject = JSONObject()

    override fun open(activity: ComponentActivity, page: String, app: String?) = appSettings(activity)

    override fun limitMs(args: JSONObject): Long = if (args.optString("op") in ACTS) ACT_MS else super.limitMs(args)

    final override suspend fun answer(context: Context, args: JSONObject, screen: ComponentActivity?): JSONObject = withContext(Dispatchers.IO) { answer(context, args.optString("op"), args, screen) }

    protected abstract suspend fun answer(context: Context, op: String, args: JSONObject, screen: ComponentActivity?): JSONObject
}

internal fun tooNew(): Nothing = throw Refused(Refused.FAILED, "This Mewla app cannot do that yet; update it")
