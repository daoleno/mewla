package com.daoleno.mewla.phonedata

import android.content.Context
import androidx.activity.ComponentActivity
import androidx.activity.result.ActivityResultLauncher
import androidx.activity.result.contract.ActivityResultContract
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import org.json.JSONObject
import java.util.UUID
import kotlin.coroutines.resume

/**
 * One kind of data on this phone (health, photos, …): the system's own permission for it, and reading what the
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

    /** Whether the app can give the system's permission back by itself. */
    val returnable: Boolean get() = true

    /** Gives the system's permission back: no computer has this kind connected any more. */
    suspend fun giveBack(context: Context)

    /** One question from the computer; [Refused] says why there is no answer. [screen]: Mewla, while it is in front. */
    suspend fun answer(context: Context, args: JSONObject, screen: ComponentActivity?): JSONObject

    /** How long that question may take; a person may have to answer it. */
    fun limitMs(args: JSONObject): Long = 22_000L

    /** What the page shows while it is connected: who shares, how new it is, and what still has to be allowed. */
    suspend fun look(context: Context): JSONObject

    /** Opens a system or another app's page the state on Mewla's page leads to. */
    fun open(activity: ComponentActivity, page: String, app: String?)
}

/**
 * [state]: ready, update (the system's part has to be updated first), [ASSISTANT] (Mewla has to be the default assistant) or unsupported. [allowed]: the parts of the kind
 * the system lets Mewla read. [background]: also with Mewla closed. [onlyOpen]: this build cannot be allowed that.
 */
data class Access(val state: String, val allowed: List<String> = emptyList(), val background: Boolean = false, val onlyOpen: Boolean = false) {
    companion object {
        const val ASSISTANT = "assistant"
    }
}

/** Shows a system page over Mewla and waits for its answer. */
internal suspend fun <I, O> ComponentActivity.resultOf(contract: ActivityResultContract<I, O>, input: I): O = withContext(Dispatchers.Main) {
    suspendCancellableCoroutine { done ->
        lateinit var page: ActivityResultLauncher<I>
        // registry.register with no lifecycle: this is called long after the activity started.
        // A new key each time: when Android ends Mewla with a page open, the registry keeps that key's answer and gives
        // it to the next page of that name, inside register().
        page = activityResultRegistry.register("mewla-data-${UUID.randomUUID()}", contract) {
            page.unregister()
            if (done.isActive) done.resume(it)
        }
        done.invokeOnCancellation { runOnUiThread { page.unregister() } }
        page.launch(input)
    }
}
