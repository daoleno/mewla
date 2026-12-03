package com.daoleno.mewla.live

import com.daoleno.mewla.R

import android.appwidget.AppWidgetManager
import android.content.ComponentName
import android.content.Context
import android.os.Build
import android.text.format.DateFormat
import android.view.View
import android.widget.RemoteViews

/**
 * Small (2x2) and medium (4x2) home-screen widgets, drawn from the cached live state (option A): the
 * small one is the summary over the one thing that matters now, the medium one the summary over the tray.
 * Each row opens its Session or Work. With nothing to show (all quiet, not set up, refused, or nothing
 * heard for 12 hours) the cat naps.
 */
internal object WidgetRender {
  private val ROWS = intArrayOf(R.id.row0, R.id.row1, R.id.row2)
  private val ROW_MARK = intArrayOf(R.id.row0_mark, R.id.row1_mark, R.id.row2_mark)
  private val ROW_TITLE = intArrayOf(R.id.row0_title, R.id.row1_title, R.id.row2_title)
  private val ROW_LINE = intArrayOf(R.id.row0_line, R.id.row1_line, R.id.row2_line)
  private val ROW_TAG = intArrayOf(R.id.row0_tag, R.id.row1_tag, R.id.row2_tag)

  fun renderAll(context: Context) {
    val manager = AppWidgetManager.getInstance(context)
    for (cls in listOf(expo.modules.mewlalive.SmallWidgetProvider::class.java, expo.modules.mewlalive.MediumWidgetProvider::class.java)) {
      val ids = manager.getAppWidgetIds(ComponentName(context, cls))
      if (ids.isEmpty()) continue
      val views = views(context, cls == expo.modules.mewlalive.MediumWidgetProvider::class.java)
      for (id in ids) manager.updateAppWidget(id, views)
    }
  }

  private fun views(context: Context, medium: Boolean): RemoteViews {
    val prefs = LivePrefs(context)
    val fresh = LiveRules.widgetFresh(prefs.widgetFetchedAt, System.currentTimeMillis())
    val state = if (prefs.widgetRevoked || !fresh) null else LiveState.parse(prefs.widgetCache)
    return views(context, medium, state, prefs.currentServerRef)
  }

  /** The widget for [state]; null is "knows nothing" (not set up, refused, stale). */
  fun views(context: Context, medium: Boolean, state: LiveState?, server: String): RemoteViews {
    val rv = RemoteViews(context.packageName, if (medium) R.layout.mewla_widget_medium else R.layout.mewla_widget_small)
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
    if (medium) {
      // The header opens the tray.
      rv.setOnClickPendingIntent(R.id.header, LiveNotifier.link(context, "mewla://sessions", 31))
      rv.setOnClickPendingIntent(R.id.root, LiveNotifier.link(context, LiveView.link(focus, server), 32))
      ROWS.forEachIndexed { i, row ->
        val item = items.getOrNull(i)
        if (item == null) {
          rv.setViewVisibility(row, View.GONE)
          return@forEachIndexed
        }
        rv.setViewVisibility(row, View.VISIBLE)
        rv.setImageViewBitmap(ROW_MARK[i], LiveArt.mark(context, item, 14f))
        rv.setTextViewText(ROW_TITLE[i], item.title)
        bindLine(context, rv, ROW_LINE[i], item, hour24)
        bindTag(rv, ROW_TAG[i], item)
        rv.setOnClickPendingIntent(row, LiveNotifier.link(context, LiveView.link(item, server), 40 + i))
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
}

