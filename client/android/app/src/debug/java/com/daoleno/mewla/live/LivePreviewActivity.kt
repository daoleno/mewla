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
      setPadding((16 * density).toInt(), (40 * density).toInt(), (16 * density).toInt(), (16 * density).toInt())
      setBackgroundColor(getColor(com.daoleno.mewla.R.color.mewla_canvas))
    }
    fun label(text: String) = column.addView(TextView(this).apply { this.text = text; setTextColor(Color.GRAY); textSize = 11f })
    fun widget(state: LiveState?, medium: Boolean) {
      val host = FrameLayout(this)
      val width = ((if (medium) 338 else 158) * density).toInt()
      val height = (158 * density).toInt()
      host.addView(WidgetRender.views(this, medium, state, "").apply(this, host), FrameLayout.LayoutParams(width, height))
      column.addView(host, LinearLayout.LayoutParams(width, height).apply { bottomMargin = (10 * density).toInt() })
    }
    val running = LiveState.parse(RUNNING)
    val needs = LiveState.parse(NEEDS)
    val quiet = LiveState.parse(QUIET)
    val row = { a: LiveState?, b: LiveState? ->
      val line = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
      column.addView(line)
      for (state in listOf(a, b)) {
        val host = FrameLayout(this)
        val size = (158 * density).toInt()
        host.addView(WidgetRender.views(this, false, state, "").apply(this, host), FrameLayout.LayoutParams(size, size))
        line.addView(host, LinearLayout.LayoutParams(size, size).apply { rightMargin = (10 * density).toInt(); bottomMargin = (10 * density).toInt() })
      }
    }
    label("small: running · needs you")
    row(running, needs)
    label("small: quiet · knows nothing")
    row(quiet, null)
    label("medium: running")
    widget(running, true)
    label("medium: needs you")
    widget(needs, true)
    label("medium: quiet")
    widget(quiet, true)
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
