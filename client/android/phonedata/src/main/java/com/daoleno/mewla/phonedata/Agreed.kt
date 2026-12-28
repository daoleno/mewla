package com.daoleno.mewla.phonedata

import android.app.AlertDialog
import android.content.res.Configuration
import android.graphics.Typeface
import android.os.Build
import android.text.SpannableStringBuilder
import android.text.Spanned
import android.text.style.StyleSpan
import android.view.Display
import androidx.activity.ComponentActivity
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import org.json.JSONObject
import kotlin.coroutines.resume

/** How long a question for the person stays; what follows a yes still fits the computer's wait (daemon/phonedata actWait). */
private const val QUESTION_MS = 130_000L

/**
 * Asks the person, over Mewla on this phone, whether an agent may do one thing, shown whole in [lines]. Only a tap on
 * the phone's own screen is a yes: an agent using the phone works on another display, and Mewla there answers no.
 */
internal suspend fun agreed(screen: ComponentActivity?, question: String, lines: List<Pair<String, String>>, yes: String, withinMs: Long = QUESTION_MS): Boolean {
    if (screen == null || !onOwnScreen(screen)) throw Refused(Refused.OPEN_APP)
    return withTimeoutOrNull(withinMs) { withContext(Dispatchers.Main) { shown(screen, question, lines, yes) } } == true
}

/** What a line says when [after] takes the place of [before]: both, so that nothing is lost unseen. */
internal fun replaced(before: String?, after: String?): String = if (after == null) "" else if (before.isNullOrBlank() || before == after) after else "$after\n(was $before)"

/** What a kind answers when the person said no. */
internal fun notDone(): JSONObject = JSONObject().put("done", false)

private suspend fun shown(screen: ComponentActivity, question: String, lines: List<Pair<String, String>>, yes: String): Boolean = suspendCancellableCoroutine { done ->
    val whole = SpannableStringBuilder()
    for ((label, value) in lines.filter { it.second.isNotBlank() }) {
        if (whole.isNotEmpty()) whole.append("\n\n")
        val from = whole.length
        whole.append(label).setSpan(StyleSpan(Typeface.BOLD), from, whole.length, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
        whole.append("\n").append(value)
    }
    fun answer(value: Boolean) {
        if (done.isActive) done.resume(value)
    }
    val dialog = AlertDialog.Builder(screen, dialogTheme(screen))
        .setTitle(question)
        .setMessage(whole)
        .setPositiveButton(yes) { _, _ -> answer(onOwnScreen(screen)) }
        .setNegativeButton("Don't") { _, _ -> answer(false) }
        .setOnDismissListener { answer(false) }
        .create()
    // Another app's window over the button takes the tap away.
    dialog.setOnShowListener { dialog.getButton(AlertDialog.BUTTON_POSITIVE).filterTouchesWhenObscured = true }
    dialog.show()
    done.invokeOnCancellation { screen.runOnUiThread { if (dialog.isShowing) dialog.dismiss() } }
}

internal fun dialogTheme(screen: ComponentActivity): Int =
    if (screen.resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK == Configuration.UI_MODE_NIGHT_YES) android.R.style.Theme_DeviceDefault_Dialog_Alert
    else android.R.style.Theme_DeviceDefault_Light_Dialog_Alert

@Suppress("DEPRECATION")
private fun onOwnScreen(screen: ComponentActivity): Boolean =
    (if (Build.VERSION.SDK_INT >= 30) screen.display else screen.windowManager.defaultDisplay)?.displayId == Display.DEFAULT_DISPLAY
