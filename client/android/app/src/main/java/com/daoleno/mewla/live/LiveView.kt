package com.daoleno.mewla.live

import java.net.URLEncoder
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale

/**
 * What the live surfaces show of a live state (the owner's pick 2026-11-13, option A of
 * worklog/mewla-live-widgets-1113): the live update shows the one thing that matters now, the widgets
 * show the tray. Pure, so it is tested without a device.
 */
internal object LiveView {
  /**
   * The rows to draw: the daemon's items, or, from a daemon that predates them, what its older fields
   * say (the question, else the running Work).
   */
  fun items(state: LiveState): List<LiveItem> {
    if (state.items.isNotEmpty()) return state.items
    val question = state.question
    if (state.needsYou && question != null) {
      return listOf(LiveItem("work:${question.workId}", "work", question.workId, state.title.ifBlank { "Brain" }, question.text, "brain", "answer", null, 0))
    }
    if (state.kind == LiveState.KIND_RUNNING) {
      return listOf(LiveItem("legacy", "brain", "", state.title.ifBlank { "Brain" }, state.phase, "brain", "", null, state.startedAt))
    }
    return emptyList()
  }

  /** The one item a live update shows: what needs you (newest), else what started last. */
  fun focus(state: LiveState): LiveItem? = items(state).firstOrNull()

  /**
   * The summary the widget header and the live update's pill say, what waits for you first (so a cut pill
   * still says it): "1 needs you · 6 running", "6 running", "1 queued, 1 waiting", "All quiet".
   */
  fun headerWords(state: LiveState): String {
    val needs = if (state.needsYou) state.needsCount.coerceAtLeast(1) else state.needsCount
    val running = runningCount(state)
    val busy = listOfNotNull(
      needs.takeIf { it > 0 }?.let { if (it == 1) "1 needs you" else "$it need you" },
      running.takeIf { it > 0 }?.let { "$it running" },
    )
    if (busy.isNotEmpty()) return busy.joinToString(" · ")
    val quiet = listOfNotNull(
      state.queued.takeIf { it > 0 }?.let { "$it queued" },
      state.waiting.takeIf { it > 0 }?.let { "$it waiting" },
    )
    return quiet.joinToString(", ").ifEmpty { "All quiet" }
  }

  fun runningCount(state: LiveState): Int =
    if (state.items.isNotEmpty() || state.running > 0) state.running else if (state.kind == LiveState.KIND_RUNNING) 1 else 0

  /** The row tag a request carries, as the tray's: "Approve" or "Answer". */
  fun tag(item: LiveItem): String = if (item.needs == "approve") "Approve" else "Answer"

  /** The choices that answer from the surface: only the Work question the daemon can take an answer for. */
  fun choices(state: LiveState, item: LiveItem): List<String> {
    val question = state.question ?: return emptyList()
    if (!item.asks || item.key != "work:${question.workId}") return emptyList()
    return LiveRules.actionChoices(state)
  }

  /** A running row whose Worker has not reported for a while (the daemon's StallAfter): the one time a row shows. */
  fun stalled(item: LiveItem): Boolean = !item.asks && item.quietSince > 0

  /** A row's second line: what it asks, since when it has been quiet when stalled, else what it does. */
  fun line(item: LiveItem, zone: ZoneId = ZoneId.systemDefault(), hour24: Boolean = true): String =
    if (stalled(item)) "No progress since ${clock(item.quietSince, zone, hour24)}" else item.line

  /** A wall-clock time in the phone's style: "21:30" or "9:30 PM". */
  fun clock(ms: Long, zone: ZoneId, hour24: Boolean): String =
    DateTimeFormatter.ofPattern(if (hour24) "H:mm" else "h:mm a", Locale.US).format(Instant.ofEpochMilli(ms).atZone(zone))

  /** Where a tap goes: a question to its Needs you row, open to answer; else the item's Session or Work, Brain, else home. Names the computer so another one's link switches first. */
  fun link(item: LiveItem?, serverRef: String): String {
    val base = when {
      item == null -> "mewla://brain"
      item.asks && item.key.isNotEmpty() -> "mewla://sessions?ask=${enc(item.key)}"
      item.open == "session" && item.id.isNotEmpty() -> "mewla://sessions/${enc(item.id)}"
      item.open == "work" && item.id.isNotEmpty() -> "mewla://brain/work/${enc(item.id)}"
      else -> "mewla://brain"
    }
    return if (serverRef.isEmpty()) base else "$base${if ('?' in base) '&' else '?'}serverId=${enc(serverRef)}"
  }

  private fun enc(value: String): String = URLEncoder.encode(value, "UTF-8").replace("+", "%20")
}
