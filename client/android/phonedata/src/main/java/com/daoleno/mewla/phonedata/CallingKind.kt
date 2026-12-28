package com.daoleno.mewla.phonedata

import android.Manifest
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import androidx.activity.ComponentActivity
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import org.json.JSONObject

/** Calling a number, each time after a yes. Mirrors daemon/phonedata/senses.go callingTools. */
class CallingKind(private val contacts: () -> Boolean) : PermissionKind("calling", "calls", Manifest.permission.CALL_PHONE) {
    override fun offered(context: Context): Boolean = context.packageManager.hasSystemFeature(PackageManager.FEATURE_TELEPHONY)

    override suspend fun answer(context: Context, op: String, args: JSONObject, screen: ComponentActivity?): JSONObject {
        if (op != "call") unknown()
        val to = args.getString("to")
        // A code such as *21# is no call: it changes the line itself, call forwarding first of all.
        if (to.any { it == '*' || it == '#' || it == ',' || it == ';' }) throw Refused(Refused.FAILED, "Only a plain number can be called")
        val name = Names(context, contacts()).of(to)
        if (!agreed(screen, "Call this number?", listOf("Number" to listOfNotNull(name, to).joinToString("\n")), "Call")) return notDone()
        withContext(Dispatchers.Main) {
            try {
                screen!!.startActivity(Intent(Intent.ACTION_CALL, Uri.fromParts("tel", to, null)))
            } catch (e: ActivityNotFoundException) {
                throw Refused(Refused.FAILED, "This phone has no app that calls")
            }
        }
        return JSONObject().put("done", true)
    }
}
