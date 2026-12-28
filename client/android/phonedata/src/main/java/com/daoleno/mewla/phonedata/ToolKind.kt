package com.daoleno.mewla.phonedata

import android.content.Context
import androidx.activity.ComponentActivity
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import org.json.JSONObject

/** A kind that answers by `op`, the name of one of the computer's tools for it. What a person has to answer has its own time. */
abstract class ToolKind : DataKind {
    final override suspend fun answer(context: Context, args: JSONObject, screen: ComponentActivity?): JSONObject = withContext(Dispatchers.IO) {
        try {
            answer(context, args.optString("op"), args, screen)
        } catch (e: SecurityException) {
            throw Refused(Refused.TAKEN_BACK)
        }
    }

    protected abstract suspend fun answer(context: Context, op: String, args: JSONObject, screen: ComponentActivity?): JSONObject

    override suspend fun look(context: Context): JSONObject = JSONObject()

    override fun limitMs(args: JSONObject): Long = if (args.optString("op") in ACTS) ACT_MS else super.limitMs(args)

    protected fun unknown(): Nothing = throw Refused(Refused.FAILED, "This Mewla app cannot do that yet; update it")

    private companion object {
        val ACTS = setOf("save", "delete", "send", "answer", "dismiss", "call", "take", "record", "press", "set")
        /** The question ([agreed]), and what follows a yes. The camera says itself how it goes on. */
        const val ACT_MS = 165_000L
    }
}
