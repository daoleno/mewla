package com.daoleno.mewla.phonedata

import android.content.Context
import androidx.activity.ComponentActivity

/** A kind Android lets any app have without asking: the person's Connect is the whole yes, and Disconnect the whole no. */
abstract class OpenKind(final override val name: String, private val part: String) : ToolKind() {
    final override val returnable get() = false

    override suspend fun access(context: Context): Access = Access("ready", listOf(part), background = true)

    final override suspend fun ask(activity: ComponentActivity) = Unit

    final override suspend fun giveBack(context: Context) = Unit

    override fun open(activity: ComponentActivity, page: String, app: String?) = appSettings(activity)
}
