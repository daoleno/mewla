package com.daoleno.mewla.live

import com.daoleno.mewla.R

import android.appwidget.AppWidgetManager
import android.content.ComponentName
import android.content.Context
import android.os.Build
import android.text.format.DateFormat
import android.util.SizeF
import android.view.View
import android.widget.RemoteViews

/**
 * Small (2x2) and medium (4x2) home-screen widgets, drawn from the cached live state (option A): the
 * small one is the summary over the one thing that matters now, the medium one the summary over the tray. Both
 * resize: narrow, the one thing; from TRAY_MIN_WIDTH_DP wide, the tray with as many rows as its height fits.
 * Each row opens its Session or Work. With nothing to show (all quiet, not set up, refused, or nothing
 * heard for 12 hours) the cat naps.
 */
internal object WidgetRender {
  private val ROWS = intArrayOf(R.id.row0, R.id.row1, R.id.row2, R.id.row3, R.id.row4)
  private val ROW_MARK = intArrayOf(R.id.row0_mark, R.id.row1_mark, R.id.row2_mark, R.id.row3_mark, R.id.row4_mark)
  private val ROW_TITLE = intArrayOf(R.id.row0_title, R.id.row1_title, R.id.row2_title, R.id.row3_title, R.id.row4_title)
  private val ROW_LINE = intArrayOf(R.id.row0_line, R.id.row1_line, R.id.row2_line, R.id.row3_line, R.id.row4_line)
  private val ROW_TAG = intArrayOf(R.id.row0_tag, R.id.row1_tag, R.id.row2_tag, R.id.row3_tag, R.id.row4_tag)

  /** From this width a widget is the tray (rows), below it the one thing; either provider can be resized past it. */
  const val TRAY_MIN_WIDTH_DP = 200f
  private const val SMALL_DP = 110f

  /**
   * The tray's height (inside the launcher's padding) for [rows] rows: padding 12 + 8, the summary 22 + 4, and 44 dp
   * per row: a 36 dp row (its title and line 2 dp apart) and at least 8 dp to the next, so the gap between rows always
   * reads wider than the one inside a row.
   */
  fun trayHeightFor(rows: Int): Float = 46f + 44f * rows

  /** How many rows a tray [heightDp] tall fits: at least one, at most five (the daemon sends five). */
  fun rowsFor(heightDp: Float): Int = ((heightDp - 46f) / 44f).toInt().coerceIn(1, ROWS.size)

  fun renderAll(context: Context) {
    val manager = AppWidgetManager.getInstance(context)
    val prefs = LivePrefs(context)
    val fresh = LiveRules.widgetFresh(prefs.widgetFetchedAt, System.currentTimeMillis())
    val state = if (prefs.widgetRevoked || !fresh) null else LiveState.parse(prefs.widgetCache)
    for (cls in listOf(expo.modules.mewlalive.SmallWidgetProvider::class.java, expo.modules.mewlalive.MediumWidgetProvider::class.java)) {
      val medium = cls == expo.modules.mewlalive.MediumWidgetProvider::class.java
      for (id in manager.getAppWidgetIds(ComponentName(context, cls))) {
        manager.updateAppWidget(id, sized(context, manager, id, medium, state, prefs.currentServerRef))
      }
    }
  }

  /**
   * The widget at the size it has. Android 12+ takes one layout per size and picks the one that fits (it follows a
   * resize, and portrait and landscape, by itself); before 12 the size the launcher reported for this widget is used.
   */
  private fun sized(context: Context, manager: AppWidgetManager, id: Int, medium: Boolean, state: LiveState?, server: String): RemoteViews {
    if (Build.VERSION.SDK_INT >= 31) {
      val sizes = LinkedHashMap<SizeF, RemoteViews>()
      sizes[SizeF(SMALL_DP, SMALL_DP)] = views(context, SMALL_DP, SMALL_DP, state, server)
      for (rows in 1..ROWS.size) {
        val height = trayHeightFor(rows)
        sizes[SizeF(TRAY_MIN_WIDTH_DP, height)] = views(context, TRAY_MIN_WIDTH_DP, height, state, server)
      }
      return RemoteViews(sizes)
    }
    val options = manager.getAppWidgetOptions(id)
    val width = options.getInt(AppWidgetManager.OPTION_APPWIDGET_MIN_WIDTH).takeIf { it > 0 }?.toFloat() ?: if (medium) 250f else SMALL_DP
    val height = options.getInt(AppWidgetManager.OPTION_APPWIDGET_MAX_HEIGHT).takeIf { it > 0 }?.toFloat() ?: SMALL_DP
    return views(context, width, height, state, server)
  }

  /** The widget [widthDp] by [heightDp] for [state]; null is "knows nothing" (not set up, refused, stale). */
  fun views(context: Context, widthDp: Float, heightDp: Float, state: LiveState?, server: String): RemoteViews {
    val tray = widthDp >= TRAY_MIN_WIDTH_DP
    val rv = RemoteViews(context.packageName, if (tray) R.layout.mewla_widget_medium else R.layout.mewla_widget_small)
    val items = state?.let { LiveView.items(it) }.orEmpty()
    if (state == null || items.isEmpty()) {
      // Nothing to show: the cat naps; it is greyed when the widget knows nothing (not set up, refused, stale).
      rv.setViewVisibility(R.id.focus, View.GONE)
      rv.setViewVisibility(R.id.quiet, View.VISIBLE)
      rv.setImageViewResource(R.id.quiet_cat, if (state == null) R.drawable.mewla_pet_offline else R.drawable.mewla_pet_idle)
      val words = state?.let { LiveView.headerWords(it) }.orEmpty()
      rv.setTextViewText(R.id.quiet_words, words)
      rv.setViewVisibility(R.id.quiet_words, if (words.isEmpty()) View.GONE else View.VISIBLE)
      rv.setOnClickPendingIntent(R.id.root, LiveNotifier.link(context, LiveView.link(null, server), 30))
      return rv
    }
    rv.setViewVisibility(R.id.quiet, View.GONE)
    rv.setViewVisibility(R.id.focus, View.VISIBLE)
    val hour24 = DateFormat.is24HourFormat(context)
    val focus = items.first()
    rv.setImageViewResource(R.id.header_cat, if (focus.asks) R.drawable.mewla_pet_attention else R.drawable.mewla_pet_working)
    rv.setTextViewText(R.id.header_words, LiveView.headerWords(state))
    if (tray) {
      // The summary opens the tray.
      rv.setOnClickPendingIntent(R.id.header, LiveNotifier.link(context, "mewla://sessions", 31))
      rv.setOnClickPendingIntent(R.id.root, LiveNotifier.link(context, LiveView.link(focus, server), 32))
      val slots = rowsFor(heightDp)
      ROWS.forEachIndexed { i, row ->
        val item = items.getOrNull(i)
        when {
          i >= slots -> rv.setViewVisibility(row, View.GONE)
          // An empty slot keeps its height, so the rows above keep their pitch.
          item == null -> rv.setViewVisibility(row, View.INVISIBLE)
          else -> {
            rv.setViewVisibility(row, View.VISIBLE)
            rv.setImageViewBitmap(ROW_MARK[i], LiveArt.mark(context, item, 14f))
            rv.setTextViewText(ROW_TITLE[i], item.title)
            bindLine(context, rv, ROW_LINE[i], item, hour24)
            bindTag(rv, ROW_TAG[i], item)
            rv.setOnClickPendingIntent(row, LiveNotifier.link(context, LiveView.link(item, server), 40 + i))
          }
        }
      }
    } else {
      rv.setTextViewText(R.id.title, focus.title)
      bindLine(context, rv, R.id.line, focus, hour24)
      bindTag(rv, R.id.tag, focus)
      rv.setOnClickPendingIntent(R.id.root, LiveNotifier.link(context, LiveView.link(focus, server), 33))
    }
    return rv
  }

  /** What it asks or does; a stalled one, since when it has been quiet, in the warning colour. */
  private fun bindLine(context: Context, rv: RemoteViews, id: Int, item: LiveItem, hour24: Boolean) {
    val line = LiveView.line(item, hour24 = hour24)
    rv.setTextViewText(id, line)
    val colour = if (LiveView.stalled(item)) R.color.mewla_warn else R.color.mewla_soft
    // The launcher resolves the colour in its own light or dark; before 12 the app's is the best there is.
    if (Build.VERSION.SDK_INT >= 31) rv.setColorStateList(id, "setTextColor", colour) else rv.setTextColor(id, context.getColor(colour))
    rv.setViewVisibility(id, if (line.isBlank()) View.GONE else View.VISIBLE)
  }

  /** The red tag a request carries; a running row has no end. */
  private fun bindTag(rv: RemoteViews, tag: Int, item: LiveItem) {
    rv.setViewVisibility(tag, if (item.asks) View.VISIBLE else View.GONE)
    if (item.asks) rv.setTextViewText(tag, LiveView.tag(item))
  }
}

/** Shared update path: paint the cache now, then fetch and repaint. */
abstract class BaseWidgetProvider : android.appwidget.AppWidgetProvider() {
  override fun onUpdate(context: Context, manager: AppWidgetManager, ids: IntArray) {
    WidgetRender.renderAll(context)
    val pending = goAsync()
    WidgetSync.refreshAsync(context) { pending.finish() }
  }

  /** Resized (before Android 12, where one layout serves every size): drawn again for its new size. */
  override fun onAppWidgetOptionsChanged(context: Context, manager: AppWidgetManager, id: Int, options: android.os.Bundle) {
    WidgetRender.renderAll(context)
  }
}

