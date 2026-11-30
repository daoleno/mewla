package com.daoleno.mewla.phone

import android.content.Context
import java.util.concurrent.Callable

/**
 * What Phone use says to the app's own update (appupdate's SilentUpdate, by the manifest's
 * `com.daoleno.mewla.appupdate.QUIET`): an agent using the phone now holds it. A plain Callable, so
 * neither module depends on the other.
 */
@Suppress("UNUSED_PARAMETER")
class PhoneQuietProbe(context: Context) : Callable<String?> {
    override fun call(): String? = PhoneController.activeWorker?.let { "$it is using the phone" }
}
