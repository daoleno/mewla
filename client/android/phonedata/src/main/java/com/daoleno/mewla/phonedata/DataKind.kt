package com.daoleno.mewla.phonedata

import android.content.Context
import androidx.activity.ComponentActivity
import org.json.JSONObject

/**
 * One kind of data on this phone (health, later photos, …): the system's own permission for it, and reading what the
 * computer asks. Everything else (which computer it is connected to, the link, the page's rows, taking it back) is
 * the same for all, in [PhoneData].
 */
interface DataKind {
    /** The kind's name on the wire (daemon/phonedata). */
    val name: String

    /** What the system lets Mewla read of it now. */
    suspend fun access(context: Context): Access

    /** The system's own sheet, for the person who tapped Connect. Returns when it closed. */
    suspend fun ask(activity: ComponentActivity)

    /** Gives the system's permission back: no computer has this kind connected any more. */
    suspend fun giveBack(context: Context)

    /** One question from the computer; [Refused] says why there is no answer. */
    suspend fun answer(context: Context, args: JSONObject): JSONObject

    /** What the page shows while it is connected: who shares, how new it is, and what still has to be allowed. */
    suspend fun look(context: Context): JSONObject

    /** Opens a system or another app's page the state on Mewla's page leads to. */
    fun open(activity: ComponentActivity, page: String, app: String?)
}

/**
 * [state]: ready, update (the system's part has to be updated first) or unsupported. [allowed]: the parts of the kind
 * the system lets Mewla read. [background]: also with Mewla closed.
 */
data class Access(val state: String, val allowed: List<String> = emptyList(), val background: Boolean = false)
