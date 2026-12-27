package com.daoleno.mewla.live

import android.content.ContentProvider
import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.content.SharedPreferences
import android.content.pm.PackageManager
import android.database.Cursor
import android.database.MatrixCursor
import android.net.Uri

/** What another app may know of Mewla: how many things wait for the person, how many are in progress, and when that was last true. */
data class Counts(val needsYou: Int, val inProgress: Int, val asOf: Long) {
  companion object {
    /** The app's own numbers (LiveView.headerWords). */
    fun of(state: LiveState, now: Long) = Counts(state.needsCount.coerceAtLeast(0), state.running.coerceAtLeast(0), now)
  }
}

/**
 * The counts for other apps on this phone (docs/notifications.md, "Share the counts with another app"):
 * `content://<package>.counts/current`, one row of needs_you, in_progress, as_of (unix ms), or none while nothing
 * is known. The switch is Android's: `<package>.permission.READ_COUNTS` is a runtime permission, so the system asks
 * the person once for each app and its settings take it back. Nothing else of Mewla is behind it.
 */
class CountsProvider : ContentProvider() {
  override fun onCreate() = true

  override fun query(uri: Uri, projection: Array<out String>?, selection: String?, selectionArgs: Array<out String>?, sortOrder: String?): Cursor {
    val context = requireNotNull(context)
    val cursor = MatrixCursor(COLUMNS)
    SharedCounts.current(context)?.let { cursor.addRow(arrayOf<Any>(it.needsYou, it.inProgress, it.asOf)) }
    cursor.setNotificationUri(context.contentResolver, SharedCounts.uri(context))
    return cursor
  }

  override fun getType(uri: Uri) = "vnd.android.cursor.item/vnd.mewla.counts"
  override fun insert(uri: Uri, values: ContentValues?): Uri? = null
  override fun update(uri: Uri, values: ContentValues?, selection: String?, selectionArgs: Array<out String>?) = 0
  override fun delete(uri: Uri, selection: String?, selectionArgs: Array<out String>?) = 0

  private companion object {
    val COLUMNS = arrayOf("needs_you", "in_progress", "as_of")
  }
}

internal object SharedCounts {
  /** Wakes an app that holds the permission: read the provider. The numbers are not in it. */
  private const val ACTION = "ai.mewla.action.COUNTS_CHANGED"

  private fun prefs(context: Context): SharedPreferences = context.getSharedPreferences("mewla_counts", Context.MODE_PRIVATE)
  private fun permission(context: Context) = "${context.packageName}.permission.READ_COUNTS"
  fun uri(context: Context): Uri = Uri.parse("content://${context.packageName}.counts/current")

  fun current(context: Context): Counts? {
    val prefs = prefs(context)
    if (!prefs.contains("as_of")) return null
    return Counts(prefs.getInt("needs_you", 0), prefs.getInt("in_progress", 0), prefs.getLong("as_of", 0L))
  }

  /** The current computer said this now, new or again. */
  fun keep(context: Context, state: LiveState) {
    val counts = Counts.of(state, System.currentTimeMillis())
    prefs(context).edit().putInt("needs_you", counts.needsYou).putInt("in_progress", counts.inProgress).putLong("as_of", counts.asOf).apply()
    announce(context)
  }

  /** Another computer is current, or none: the old one's numbers are gone. */
  fun clear(context: Context) {
    prefs(context).edit().clear().apply()
    announce(context)
  }

  /** Whether an app on this phone reads the counts: only then does the computer repeat an unchanged state. */
  fun read(context: Context): Boolean = readers(context).isNotEmpty()

  private fun readers(context: Context) = context.packageManager.queryBroadcastReceivers(Intent(ACTION), 0)
    .map { it.activityInfo }
    .filter { context.packageManager.checkPermission(permission(context), it.packageName) == PackageManager.PERMISSION_GRANTED }

  private fun announce(context: Context) {
    context.contentResolver.notifyChange(uri(context), null)
    // By name: Android delivers no broadcast without one to an app that is not running.
    for (reader in readers(context)) {
      context.sendBroadcast(Intent(ACTION).setClassName(reader.packageName, reader.name), permission(context))
    }
  }
}
