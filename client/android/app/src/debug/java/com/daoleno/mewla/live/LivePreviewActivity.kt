package com.daoleno.mewla.live

import android.app.Activity
import android.graphics.Color
import android.os.Bundle
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView

/**
 * Debug builds only: the live surfaces drawn from sample states, to check their native rendering without
 * a daemon or a launcher. The widgets are the real RemoteViews applied at their true size; `--es post
 * running|needs` also posts the real live update.
 *   adb shell am start -n <pkg>/com.daoleno.mewla.live.LivePreviewActivity --es post needs
 */
class LivePreviewActivity : Activity() {
  override fun onCreate(savedInstanceState: Bundle?) {
    super.onCreate(savedInstanceState)
    val density = resources.displayMetrics.density
    val column = LinearLayout(this).apply {
      orientation = LinearLayout.VERTICAL
      setPadding((16 * density).toInt(), (24 * density).toInt(), (16 * density).toInt(), (16 * density).toInt())
      setBackgroundColor(getColor(com.daoleno.mewla.R.color.mewla_canvas))
    }
    fun label(text: String) = column.addView(TextView(this).apply { this.text = text; setTextColor(Color.GRAY); textSize = 11f })
    fun widget(state: LiveState?, widthDp: Float, heightDp: Float, line: LinearLayout = column) {
      val host = FrameLayout(this)
      val width = (widthDp * density).toInt()
      val height = (heightDp * density).toInt()
      host.addView(WidgetRender.views(this, widthDp, heightDp, state, "").apply(this, host), FrameLayout.LayoutParams(width, height))
      line.addView(host, LinearLayout.LayoutParams(width, height).apply { rightMargin = (10 * density).toInt(); bottomMargin = (10 * density).toInt() })
    }
    // `--es state64 <base64 of a live_state>`: a real state (scripts/shots of the owner's Work) instead of the samples.
    val given = intent.getStringExtra("state64")?.let { LiveState.parse(String(android.util.Base64.decode(it, android.util.Base64.DEFAULT))) }
    val running = given ?: LiveState.parse(RUNNING)
    val needs = given ?: LiveState.parse(NEEDS)
    val quiet = LiveState.parse(QUIET)
    val pair = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
    label("small: the one thing · quiet")
    column.addView(pair)
    widget(needs, 158f, 158f, pair)
    widget(quiet, 158f, 158f, pair)
    for (rows in listOf(2, 3, 4)) {
      label("medium: $rows rows (${WidgetRender.trayHeightFor(rows).toInt()} dp)")
      widget(needs, 338f, WidgetRender.trayHeightFor(rows))
    }
    if (given == null) {
      label("medium: running, 3 rows")
      widget(running, 338f, WidgetRender.trayHeightFor(3))
    }
    // `--ez host true`: the real medium widget through an AppWidgetHost (as a launcher hosts it), told three sizes in
    // turn; on Android 12+ it picks its layout from WidgetRender's size map. Needs `adb shell appwidget grantbind
    // --package <pkg>` once. The widget draws the cached state, so `given` is cached first.
    if (intent.getBooleanExtra("host", false) && android.os.Build.VERSION.SDK_INT >= 31) {
      given?.let { LivePrefs(this).cacheWidgetState(String(android.util.Base64.decode(intent.getStringExtra("state64"), android.util.Base64.DEFAULT)), it) }
      val manager = android.appwidget.AppWidgetManager.getInstance(this)
      val provider = android.content.ComponentName(this, expo.modules.mewlalive.MediumWidgetProvider::class.java)
      val widgetHost = android.appwidget.AppWidgetHost(this, 7)
      widgetHost.startListening()
      for (rows in listOf(2, 3, 4)) {
        val id = widgetHost.allocateAppWidgetId()
        if (!manager.bindAppWidgetIdIfAllowed(id, provider)) { label("host: bind refused (appwidget grantbind)"); break }
        val heightDp = WidgetRender.trayHeightFor(rows)
        val view = widgetHost.createView(this, id, manager.getAppWidgetInfo(id))
        view.updateAppWidgetSize(Bundle(), listOf(android.util.SizeF(338f, heightDp)))
        label("hosted medium widget, $rows rows: ${heightDp.toInt()} dp inside the host's padding")
        // The host pads the widget as a launcher does: the box is the widget's size plus that padding.
        val box = LinearLayout.LayoutParams((338 * density).toInt() + view.paddingLeft + view.paddingRight, (heightDp * density).toInt() + view.paddingTop + view.paddingBottom)
        column.addView(view, box.apply { bottomMargin = (10 * density).toInt() })
      }
      WidgetRender.renderAll(this)
    }
    setContentView(ScrollView(this).apply { addView(column) })

    when (intent.getStringExtra("post")) {
      "running" -> running?.let { LiveNotifier.post(this, it) }
      "needs" -> needs?.let { LiveNotifier.post(this, it) }
    }
  }

  private companion object {
    val NOW = System.currentTimeMillis()
    // Shaped like the owner's evening of 2026-12-03 (six Workers running, Brain asking one thing, one Worker quiet
    // for 26 minutes); the titles and lines are what the Work cards say.
    val RUNNING = """{"kind":"running","epoch":1,"seq":1,"run_key":"run:a","running":6,"items":[
      {"key":"work:a","open":"session","id":"s1","title":"Mewla 小组件与实时状态条","line":"根因已找到，正在改卡片显示。","agent":"claude","ring":{"stage":"moving","percent":40},"started_at":${NOW - 20 * 60_000}},
      {"key":"work:b","open":"session","id":"s2","title":"0G Pay 结算服务","line":"账本索引报价发放已合并；补充资金PR等CI通过后合并。","agent":"claude","ring":{"stage":"moving","percent":65},"started_at":${NOW - 95 * 60_000}},
      {"key":"work:c","open":"session","id":"s3","title":"精简测试套件","line":"已合入两批，其余包验证中","agent":"claude","ring":{"stage":"back","percent":30},"started_at":${NOW - 150 * 60_000},"quiet_since":${NOW - 26 * 60_000}}]}"""
    val NEEDS = """{"kind":"needs_you","epoch":1,"seq":2,"run_key":"ask:q","needs_count":1,"running":6,
      "question":{"id":"q","kind":"work","work_id":"w-pay","text":"#38 CI 已通过，现在合并吗？","choices":["合并","先等等"]},"items":[
      {"key":"work:w-pay","open":"work","id":"w-pay","title":"0G Pay 结算设施","line":"#38 CI 已通过，现在合并吗？","agent":"claude","needs":"answer"},
      {"key":"work:a","open":"session","id":"s1","title":"Mewla 小组件与实时状态条","line":"根因已找到，正在改卡片显示。","agent":"claude","ring":{"stage":"moving","percent":40},"started_at":${NOW - 20 * 60_000}},
      {"key":"work:c","open":"session","id":"s3","title":"精简测试套件","line":"已合入两批，其余包验证中","agent":"claude","ring":{"stage":"back","percent":30},"started_at":${NOW - 150 * 60_000},"quiet_since":${NOW - 26 * 60_000}}]}"""
    val QUIET = """{"kind":"idle","epoch":1,"seq":3,"queued":1,"items":[]}"""
  }
}
