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

/** How long the yes takes no tap: one that was already on its way when the question came up was meant for something else. */
private const val YES_AFTER_MS = 1_000L

/**
 * Asks the person, over Mewla on this phone, whether an agent may do one thing, shown whole in [lines]. Only a tap on
 * the phone's own screen is a yes: an agent using the phone works on another display, and Mewla there answers no.
 */
internal suspend fun agreed(screen: ComponentActivity?, question: String, lines: List<Pair<String, String>>, yes: String, withinMs: Long = QUESTION_MS): Boolean =
    agreed(screen, question, lines, yes, withinMs) { true } ?: false

/** The same, and [then] after a yes with nothing in between: no other question comes up until it is over, and it ends when what was asked for no longer stands. Null after a no. */
internal suspend fun <T> agreed(screen: ComponentActivity?, question: String, lines: List<Pair<String, String>>, yes: String, withinMs: Long, then: suspend (ComponentActivity) -> T): T? {
    if (screen == null || !onOwnScreen(screen)) throw Refused(Refused.OPEN_APP)
    return Questions.ask {
        val said = withTimeoutOrNull(withinMs) { withContext(Dispatchers.Main) { shown(screen, question, lines, yes) } } == true
        if (said) then(screen) else null
    }
}

/** What a line says when [after] takes the place of [before]: both, so that nothing is lost unseen. */
internal fun replaced(before: String?, after: String?): String = if (after == null) "" else if (before.isNullOrBlank() || before == after) after else "$after\n(was $before)"

/** Every kind of empty character, also those no font draws. */
private const val BLANK = "[\\s\\p{Z}\\p{Cf}\\u115F\\u1160\\u2800\\u3164\\uFFA0]"
private val EMPTY_LINES = Regex("\\n$BLANK*\\n$BLANK*\\n$BLANK*")
private val LONG_GAP = Regex("$BLANK{12,}")

/** [text] with its long empty stretches named: they would push the end of it out of sight. */
internal fun visible(text: String): String =
    text.replace("\r\n", "\n").replace(EMPTY_LINES) { "\n[${it.value.count { c -> c == '\n' } - 1} empty lines]\n" }.replace(LONG_GAP) { "[${it.value.length} spaces]" }

/** What a kind answers when the person said no. */
internal fun notDone(): JSONObject = JSONObject().put("done", false)

private suspend fun shown(screen: ComponentActivity, question: String, lines: List<Pair<String, String>>, yes: String): Boolean = suspendCancellableCoroutine { done ->
    val whole = SpannableStringBuilder()
    for ((label, value) in lines.filter { it.second.isNotBlank() }) {
        if (whole.isNotEmpty()) whole.append("\n\n")
        val from = whole.length
        whole.append(label).setSpan(StyleSpan(Typeface.BOLD), from, whole.length, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
        whole.append("\n").append(visible(value))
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
    dialog.setCanceledOnTouchOutside(false)
    dialog.setOnShowListener {
        dialog.getButton(AlertDialog.BUTTON_POSITIVE).run {
            // Another app's window over the button takes the tap away.
            filterTouchesWhenObscured = true
            isEnabled = false
            postDelayed({ isEnabled = true }, YES_AFTER_MS)
        }
    }
    dialog.show()
    done.invokeOnCancellation { screen.runOnUiThread { if (dialog.isShowing) dialog.dismiss() } }
}

internal fun dialogTheme(screen: ComponentActivity): Int =
    if (screen.resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK == Configuration.UI_MODE_NIGHT_YES) android.R.style.Theme_DeviceDefault_Dialog_Alert
    else android.R.style.Theme_DeviceDefault_Light_Dialog_Alert

@Suppress("DEPRECATION")
internal fun onOwnScreen(screen: ComponentActivity): Boolean =
    (if (Build.VERSION.SDK_INT >= 30) screen.display else screen.windowManager.defaultDisplay)?.displayId == Display.DEFAULT_DISPLAY
