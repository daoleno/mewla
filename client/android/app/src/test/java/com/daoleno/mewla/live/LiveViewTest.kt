package com.daoleno.mewla.live

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.ZoneId

class LiveViewTest {
  private val wire = """{"kind":"needs_you","epoch":3,"seq":9,"run_key":"ask:q1","title":"Pricing page","needs_count":2,
    "question":{"id":"q1","kind":"work","work_id":"w-price","text":"14-day or 7-day trial?","choices":["14-day","7-day"]},
    "running":2,"waiting":1,
    "items":[
      {"key":"work:w-price","open":"work","id":"w-price","title":"Pricing page","line":"14-day or 7-day trial?","agent":"claude","needs":"answer"},
      {"key":"session:s9","open":"session","id":"s9","title":"infra","line":"Run git push origin main","agent":"codex","needs":"approve"},
      {"key":"work:w1","open":"session","id":"s1","title":"Quickstart rewrite","line":"Editing docs","agent":"claude","ring":{"stage":"moving","percent":45},"started_at":1700000000000}
    ]}"""

  @Test fun parsesItemsRingsAndCounts() {
    val state = LiveState.parse(wire)!!
    assertEquals(3, state.items.size)
    assertEquals(2, state.running)
    assertEquals(1, state.waiting)
    val ring = state.items[2].ring
    assertNotNull(ring)
    assertEquals(0.45f, ring!!.fraction, 0.001f)
    assertTrue(state.items[0].asks)
    assertNull(state.items[0].ring)
  }

  @Test fun anUnknownRingStageDrawsNoRing() {
    val state = LiveState.parse("""{"kind":"running","items":[{"key":"k","open":"work","title":"t","ring":{"stage":"unmeasured"}}]}""")!!
    assertNull(state.items[0].ring)
  }

  @Test fun focusIsTheNewestRequestAndTheHeaderSaysTheCount() {
    val state = LiveState.parse(wire)!!
    assertEquals("work:w-price", LiveView.focus(state)!!.key)
    assertEquals("2 need you · 2 running", LiveView.headerWords(state))
    assertEquals("Answer", LiveView.tag(state.items[0]))
    assertEquals("Approve", LiveView.tag(state.items[1]))
  }

  @Test fun choicesAnswerOnlyTheWorkQuestion() {
    val state = LiveState.parse(wire)!!
    assertEquals(listOf("14-day", "7-day"), LiveView.choices(state, state.items[0]))
    assertEquals(emptyList<String>(), LiveView.choices(state, state.items[1]))
    assertEquals(emptyList<String>(), LiveView.choices(state, state.items[2]))
  }

  @Test fun linksOpenTheItemOnItsComputer() {
    val state = LiveState.parse(wire)!!
    // A question opens in Needs you, to answer there; what only runs opens its page.
    assertEquals("mewla://sessions?ask=${java.net.URLEncoder.encode(state.items[0].key, "UTF-8")}&serverId=srv%201", LiveView.link(state.items[0], "srv 1"))
    assertEquals("mewla://brain/work/w-price?serverId=srv%201", LiveView.link(state.items[0].copy(needs = ""), "srv 1"))
    assertEquals("mewla://sessions?ask=ask%3Aa1", LiveView.link(LiveItem("ask:a1", "brain", "", "Brain", "Post it?", "brain", "answer", null, 0), ""))
    assertEquals("mewla://sessions/s1", LiveView.link(state.items[2], ""))
    assertEquals("mewla://brain", LiveView.link(null, ""))
  }

  @Test fun runningAndQuietWords() {
    val running = LiveState.parse("""{"kind":"running","running":3,"items":[{"key":"a","open":"session","id":"a","title":"A"}]}""")!!
    assertEquals("3 running", LiveView.headerWords(running))
    val quiet = LiveState.parse("""{"kind":"idle","queued":1,"waiting":2,"items":[]}""")!!
    assertEquals("1 queued, 2 waiting", LiveView.headerWords(quiet))
    assertEquals("All quiet", LiveView.headerWords(LiveState.parse("""{"kind":"idle"}""")!!))
  }

  @Test fun anOlderDaemonStillShowsItsQuestionOrItsRun() {
    val asking = LiveState.parse("""{"kind":"needs_you","needs_count":1,"title":"Ship","question":{"id":"q","work_id":"w","text":"Ship it?","choices":["Ship"]}}""")!!
    val item = LiveView.focus(asking)!!
    assertEquals("Ship", item.title)
    assertEquals("Ship it?", item.line)
    assertEquals(listOf("Ship"), LiveView.choices(asking, item))
    val running = LiveState.parse("""{"kind":"running","title":"perpetuo","phase":"releasing","started_at":5}""")!!
    assertEquals("perpetuo", LiveView.focus(running)!!.title)
    assertEquals("1 running", LiveView.headerWords(running))
    assertNull(LiveView.focus(LiveState.parse("""{"kind":"idle"}""")!!))
  }

  // 12-03: the pill said one cut name ("review-p421-r4"), the header "7 running" over three rows. The pill and
  // the header now say the same summary, what waits for you first so a cut pill still says it.
  @Test fun theSummaryPutsWhatNeedsYouFirst() {
    val state = LiveState.parse("""{"kind":"needs_you","needs_count":1,"running":6,"items":[
      {"key":"brain","open":"brain","title":"Brain","line":"Ship it?","agent":"brain","needs":"answer"}]}""")!!
    assertEquals("1 needs you · 6 running", LiveView.headerWords(state))
    assertEquals("brain", LiveView.focus(state)!!.key)
  }

  // Time shows only when something is stalled: a moving row's line is its card's, a stalled one says since when.
  @Test fun onlyAStalledRowShowsATime() {
    val quiet = java.time.ZonedDateTime.of(2026, 12, 3, 21, 30, 0, 0, ZoneId.of("Asia/Shanghai")).toInstant().toEpochMilli()
    val state = LiveState.parse("""{"kind":"running","running":2,"items":[
      {"key":"work:a","open":"session","id":"a","title":"0G Pay 签名工具与SDK","line":"Squads、批量、Permit2已合并","agent":"claude","started_at":1},
      {"key":"work:b","open":"session","id":"b","title":"精简测试套件","line":"其余包验证中","agent":"claude","started_at":1,"quiet_since":$quiet}]}""")!!
    val (moving, stalled) = state.items
    val zone = ZoneId.of("Asia/Shanghai")
    assertEquals("Squads、批量、Permit2已合并", LiveView.line(moving, zone))
    assertEquals(false, LiveView.stalled(moving))
    assertEquals("No progress since 21:30", LiveView.line(stalled, zone))
    assertEquals("No progress since 9:30 PM", LiveView.line(stalled, zone, hour24 = false))
    val asking = LiveItem("k", "work", "w", "t", "Ship it?", "brain", "answer", null, 0, quietSince = quiet)
    assertEquals("Ship it?", LiveView.line(asking, zone))
  }
}
